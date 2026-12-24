"""Run the F3 offline recovery fault matrix on an isolated amd64 guest."""

import argparse
import hashlib
import lzma
import os
from pathlib import Path
import platform
import re
import secrets
import selectors
import stat
import subprocess
import tempfile
import time
import json

from media_disk import Disk


CUTS = ("snapshot/primary", "before-manifest", "manifest-published",
        "stage/primary", "rotated", "commit/primary", "before-bootstrap", "bootstrap-published")
CASES = [(point, "stop") for point in CUTS] + [
    (point, error) for point in ("snapshot/primary", "artifacts", "before-manifest", "before-bootstrap")
    for error in ("full", "eio")]
FACT_CUTS = ("redis-ack", "redis-staged", "redis-published")
CASES.extend((point, "stop") for point in FACT_CUTS)
CASES.append(("redis-commit", "eio"))

INIT = b"""#!/bin/busybox sh
set -eu
bb=/bin/busybox
$bb mount -t proc none /proc
$bb mount -t sysfs none /sys
$bb mount -t devtmpfs none /dev
$bb stty -echo
$bb insmod /virtio_blk.ko
$bb mount -t ext4 -o noatime,commit=600 /dev/vda /mnt
export PATH=/bin
export FONS_F3_HOST=/host GOMAXPROCS=1
export FONS_RECOVERY_KEY=$($bb cat /fixture)
echo F3_READY
read -r MEDIA_MODE MEDIA_POINT MEDIA_FAULT MEDIA_PIN MEDIA_SECOND
export MEDIA_MODE MEDIA_POINT MEDIA_FAULT MEDIA_PIN MEDIA_SECOND
/probe -test.run '^TestRecoveryMediaGuest$' -test.v -test.timeout=150s
echo F3_OK
$bb poweroff -f
"""


def check(ok, msg):
    if not ok:
        raise RuntimeError(msg)


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def initramfs(path, args):
    # Uncompressed newc. The private fixture key exists only for these boots.
    with path.open("xb") as out:
        def add(name, mode, data=b"", dev=(0, 0)):
            raw = name.encode() + b"\0"
            fields = (out.tell() + 1, mode, 0, 0, 1, 0, len(data), 0, 0, *dev, len(raw), 0)
            out.write(b"070701" + b"".join(b"%08x" % x for x in fields) + raw)
            out.write(bytes(-out.tell() % 4))
            out.write(data)
            out.write(bytes(-out.tell() % 4))

        for name in ("bin", "dev", "mnt", "proc", "sys", "tmp", "lib64"):
            add(name, stat.S_IFDIR | 0o755)
        add("dev/console", stat.S_IFCHR | 0o600, dev=(5, 1))
        add("dev/null", stat.S_IFCHR | 0o666, dev=(1, 3))
        for name, file in [("bin/busybox", args.busybox), ("host", args.host), ("probe", args.probe)]:
            add(name, stat.S_IFREG | 0o700, file.read_bytes())
        add("bin/redis-server", stat.S_IFREG | 0o700, args.redis.read_bytes())
        for lib in args.redis_lib:
            add("lib64/" + lib.name, stat.S_IFREG | 0o700, lib.read_bytes())
        module = args.module.read_bytes()
        if args.module.suffix == ".xz":
            module = lzma.decompress(module)
        add("virtio_blk.ko", stat.S_IFREG | 0o600, module)
        add("fixture", stat.S_IFREG | 0o600, secrets.token_hex(32).encode())
        add("init", stat.S_IFREG | 0o700, INIT)
        add("TRAILER!!!", 0)
        out.write(bytes(-out.tell() % 512))


def console(proc):
    pending = b""
    until = time.monotonic() + 180
    with selectors.DefaultSelector() as sel:
        sel.register(proc.stdout, selectors.EVENT_READ)
        while True:
            check(sel.select(max(0, until - time.monotonic())), "guest timed out")
            chunk = os.read(proc.stdout.fileno(), 4096)
            if not chunk:
                return
            pending += chunk
            while b"\n" in pending:
                line, pending = pending.split(b"\n", 1)
                yield line.decode(errors="replace").strip()
            check(len(pending) < 65536, "unexpected console output")


def boot(args, directory, stable, mode, point="-", fault="-", pin="-", second="-"):
    sock = directory / "disk"
    command = [
        args.qemu, "-accel", "tcg", "-cpu", "max", "-m", "768M", "-nodefaults", "-no-reboot",
        "-display", "none", "-nic", "none", "-serial", "stdio", "-monitor", "none",
        "-bios", args.bios, "-kernel", args.kernel, "-initrd", directory / "boot",
        "-append", "console=ttyS0 quiet loglevel=0 panic=-1 fons.media=1",
        "-blockdev", f"driver=nbd,node-name=disk,server.type=unix,server.path={sock},cache.no-flush=off",
        "-device", "virtio-blk-pci,drive=disk,write-cache=on",
    ]
    if args.firmware:
        command.extend(["-L", args.firmware])
    reported = "-"
    evidence = {}
    log = []
    with Disk(sock, stable) as disk:
        with subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                              stderr=subprocess.STDOUT, bufsize=0) as proc:
            try:
                for line in console(proc):
                    log.append(line)
                    if line == "F3_READY":
                        proc.stdin.write(f"{mode} {point} {fault} {pin} {second}\n".encode())
                    elif line == "F3_ARM":
                        check(mode == "interrupt" and fault == "eio", "unexpected fault request")
                        disk.fail.set()
                        proc.stdin.write(b"ack\n")
                    elif re.fullmatch(r"F3_PIN sha256:[0-9a-f]{64}", line):
                        reported = line.split()[1]
                    elif re.fullmatch(r"F3_FULL \d+", line):
                        evidence["allocated"] = int(line.split()[1])
                    elif line.startswith("F3_ERROR "):
                        evidence["result"] = line.split()[1]
                    elif line == "F3_AOF rejected":
                        check(point == "redis-published" and mode == "inspect", "unexpected AOF check")
                        evidence["damaged_rejected"] = True
                    elif line.startswith("F3_FACTS "):
                        published = point == "redis-published"
                        revision = 2 if point == "redis-ack" else 1
                        check(mode == "inspect" and point.startswith("redis-") and
                              line == f"F3_FACTS published={str(published).lower()} source={revision} "
                              "retry=1 replay=1 detached=true redis=8.0.2", "wrong fact recovery")
                        evidence.update(published=published, source=revision, retry=1, replay=1,
                                        detached=True, redis="8.0.2")
                    elif line.startswith("F3_CHECK "):
                        wanted = str(point in ("manifest-published", "bootstrap-published")).lower()
                        check(line == f"F3_CHECK published={wanted} source=1 retry=1 reuse=false",
                              "wrong post-crash outcome")
                        evidence.update(published=wanted == "true", source=1, retry=1, reuse=False)
                    elif line == ("F3_CUT" if mode == "interrupt" else "F3_OK"):
                        break
                else:
                    raise RuntimeError("guest exited early")
            except Exception:
                print("\n".join(log[-32:]), flush=True)
                raise
            finally:
                proc.kill()
                proc.wait(timeout=15)
    evidence.update(disk.counts())
    check(evidence["writes"] and evidence["flushes"], "missing device writes or barriers")
    if mode == "interrupt":
        check((evidence["refused"] > 0) == (fault == "eio"), "missing or unexpected EIO")
        if fault == "stop":
            check(evidence["volatile"], "missing volatile canary")
        else:
            expected = "COMMIT_UNKNOWN"
            if point in ("snapshot/primary", "artifacts"):
                expected = "RESOURCE_EXHAUSTED" if fault == "full" else "NOT_READY"
            check(evidence.get("result") == expected, "unexpected publication error")
        if fault == "full":
            check(32 << 20 <= evidence["allocated"] < 64 << 20, "missing filesystem exhaustion")
    elif mode == "inspect":
        check("published" in evidence, "missing recovery results")
        check(("redis" in evidence) == point.startswith("redis-") and
              ("damaged_rejected" in evidence) == (point == "redis-published"), "fact evidence")
    check((reported != "-") == (mode == "seed" or mode == "interrupt" and
          (point.startswith("redis-") or point in ("manifest-published", "before-manifest"))),
          "unexpected pin coverage")
    return reported, evidence

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    inputs = ("qemu", "mke2fs", "bios", "kernel", "module", "busybox", "host", "probe", "redis")
    for name in (*inputs, "out"):
        parser.add_argument("--" + name, type=Path, required=True)
    parser.add_argument("--redis-lib", type=Path, action="append", default=[])
    parser.add_argument("--firmware", type=Path)
    parser.add_argument("--case", choices=[p + ":" + f for p, f in CASES])
    args = parser.parse_args()
    check(platform.system() == "Linux" and platform.machine() == "x86_64", "Linux amd64 required")
    check(not args.out.exists(), "use a fresh report path")
    libs = {lib.name: digest(lib) for lib in args.redis_lib}
    check(len(libs) == len(args.redis_lib) and all(re.fullmatch(r"[a-zA-Z0-9_+.-]+", n) for n in libs),
          "use unique Redis runtime library names")
    result = dict(schema="fons.media/v1", redis_runtime=libs, disk_mib=64, filesystem="ext4",
                  kernel=args.kernel.name, accel="tcg",
                  qemu=subprocess.check_output([args.qemu, "--version"], text=True).splitlines()[0],
                  sha256={name: digest(getattr(args, name)) for name in inputs},
                  cases=[])
    with tempfile.TemporaryDirectory(prefix="fons-", dir="/tmp") as tmp:
        root = Path(tmp)
        image = root / "scratch.ext4"
        with image.open("xb") as out:
            out.truncate(64 << 20)
        subprocess.run([args.mke2fs, "-q", "-t", "ext4", "-F", "-m", "0", "-b", "4096",
                        "-E", "lazy_itable_init=0,lazy_journal_init=0", image], check=True)
        initial = bytearray(image.read_bytes())
        initramfs(root / "boot", args)
        pin, result["seed"] = boot(args, root, initial, "seed")
        print("Seed verified", flush=True)
        for point, fault in CASES:
            if args.case and args.case != point + ":" + fault:
                continue
            stable = initial.copy()
            second, before = boot(args, root, stable, "interrupt", point, fault, pin)
            _, after = boot(args, root, stable, "inspect", point, fault, pin, second)
            print(point, fault, "verified", flush=True)
            result["cases"].append(dict(point=point, fault=fault, interrupt=before, inspect=after))
    result["complete"] = len(result["cases"]) == len(CASES)
    with args.out.open("x") as out:
        json.dump(result, out, indent=2, sort_keys=True)
        out.write("\n")


if __name__ == "__main__":
    main()
