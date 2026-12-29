"""Boot the exact private Linux programs twice on the F3 virtual machine. Diagnostic only."""

import argparse
import io
import json
import lzma
import os
from pathlib import Path
import re
import secrets
import subprocess
import tempfile
import zipfile

import libc
import delivery
import review
from notebook_build import ROOT, digest, require


FIXTURE = ROOT / "docs/evidence/f3/amd64-recovery-20261226/diagnostics/e40f2b5-linux-media.json"
FIXTURE_SHA = "5a3c4fa0a1e7d6506e2b16dcddd991304c6e08fc0c907ef51cfae8f3cdc6e55e"
TOOLS = ("qemu", "bios", "kernel", "module", "busybox", "mke2fs")
INIT = r"""#!/bin/busybox sh
set -eu
bb=/bin/busybox
$bb mount -t devtmpfs none /dev
exec </dev/console >/dev/console 2>&1
$bb mount -t proc none /proc
$bb mount -t sysfs none /sys
$bb insmod /blk.ko
$bb mount -t ext4 -o noatime /dev/vda /mnt
$bb grep -q '^/dev/vda /mnt ext4 rw,' /proc/mounts
$bb ln -s busybox /bin/sh
$bb chmod 1777 /tmp
export PATH=/bin LD_LIBRARY_PATH=/lib64 GOMAXPROCS=1
echo "KERNEL $($bb uname -rm)"
/lib64/libc.so.6 | $bb head -n1
case "$($bb cat /proc/cmdline)" in
  *fons.seed=1*) $bb mkdir -m 700 /mnt/slot; $bb chown 65534:65534 /mnt/slot; export MODE=seed ;;
  *fons.seed=0*) export MODE=reopen ;;
  *) exit 1 ;;
esac
. /fixture
$bb su -p -s /bin/sh worker -c 'exec /bin/sh -eu /run-app'
$bb umount /mnt
echo "CLEAN $MODE"
$bb poweroff -f
"""
APP = r"""
umask 077
cd /mnt/slot
test "$(busybox id -u)" = 65534
/bin/fons --help > usage
busybox grep -q 'Usage: fons' usage
echo "APP $MODE"
data='{"record_id":"one","text":"trial","expected_revision":"0"}'
if test "$MODE" = seed; then
    response=$(printf '{"action":"new","name":"example.transform.put","token":"%s","data":%s}\n' \
        "$NOTEBOOK_EDITOR" "$data" | /bin/notebook -create -db "$PWD/book.db")
    printf '%s\n' "$response"
    op=${response##*\"value\":\"}
    printf '%s\n' "${op%%\"*}" > operation
fi
op=$(busybox cat operation)
printf '{"action":"invoke","name":"example.transform.put","token":"%s","operation_id":"%s","data":%s}\n' \
    "$NOTEBOOK_EDITOR" "$op" "$data" | /bin/notebook -db "$PWD/book.db"
printf '{"action":"query","name":"example.workspace.get","token":"%s","data":{"record_id":"one"}}\n' \
    "$NOTEBOOK_READER" | /bin/notebook -db "$PWD/book.db"
"""


def initrd(args, archive, work):
    folder = work / "guest"
    folder.mkdir()
    for name in ("bin", "etc", "lib64", "dev", "sys", "proc", "tmp", "mnt"):
        (folder / name).mkdir()
        (folder / name).chmod(0o755)
    fixture = "".join("export NOTEBOOK_" + k + "=" + secrets.token_hex(32) + "\n" for k in ("EDITOR", "READER"))
    contents = {
        "bin/busybox": args.busybox.read_bytes(), "bin/fons": archive.read("bin/fons"),
        "bin/notebook": archive.read("bin/notebook"), "init": INIT.encode(), "run-app": APP.encode(),
        "lib64/ld-linux-x86-64.so.2": args.loader.read_bytes(), "lib64/libc.so.6": args.libc.read_bytes(),
        "blk.ko": lzma.decompress(args.module.read_bytes()), "fixture": fixture.encode(),
        "etc/passwd": b"root:!:0:0::/:/bin/sh\nworker:!:65534:65534::/mnt/slot:/bin/sh\n",
        "etc/group": b"root:x:0:\nworker:x:65534:\n",
    }
    for name, data in contents.items():
        dest = folder / name
        dest.write_bytes(data)
        dest.chmod(0o400 if name == "fixture" else 0o555)
    names = sorted(str(p.relative_to(folder)) for p in folder.rglob("*"))
    with (work / "boot").open("xb") as out:
        subprocess.run([args.busybox, "cpio", "-o", "-H", "newc", "-R", "0:0"], cwd=folder,
                       input=("\n".join(names) + "\n").encode(), stdout=out, check=True, timeout=60)


def boot(args, work, seed, kernel):
    mode = "seed" if seed else "reopen"
    flags = "console=ttyS0 quiet loglevel=0 panic=-1 fons.seed=" + str(int(seed))
    cmd = [args.qemu, "-accel", "tcg", "-cpu", "max", "-m", "512M", "-nodefaults", "-no-reboot",
           "-display", "none", "-nic", "none", "-serial", "stdio", "-monitor", "none",
           "-L", args.firmware, "-bios", args.bios, "-kernel", args.kernel, "-initrd", "boot",
           "-append", flags, "-drive", "file=scratch.ext4,format=raw,if=virtio"]
    result = subprocess.run(cmd, cwd=work, capture_output=True, timeout=180, stdin=subprocess.DEVNULL)
    lines = result.stdout.decode().splitlines()
    # Keep raw guest output, generated identities and the disk out of the report.
    require(result.returncode == 0 and "KERNEL " + kernel + " x86_64" in lines
            and any("release version 2.41." in s for s in lines) and "APP " + mode in lines
            and lines[-1] == "CLEAN " + mode, "guest boot or shutdown " + mode)
    values = [json.loads(row) for row in lines[lines.index("APP " + mode) + 1:-1]]
    require(len(values) == (6 if seed else 4) and all(r["ready"] is True and r["revision"] == 4
            and r["sdk"] == "go/preview.2" for r in values[::2]), "notebook startup")
    return values[1::2]


def check(args):
    require(os.name == "posix" and os.geteuid() != 0 and digest(FIXTURE) == FIXTURE_SHA,
            "use the F3 fixture and an unprivileged account")
    prior = json.loads(FIXTURE.read_bytes())
    tools = {n: digest(getattr(args, n)) for n in TOOLS}
    libs = {n: digest(path) for n, path in [("ld-linux-x86-64.so.2", args.loader), ("libc.so.6", args.libc)]}
    require(all(prior["sha256"][k] == v for k, v in tools.items())
            and all(prior["redis_runtime"][k] == v for k, v in libs.items()), "different guest inputs")
    require(args.linux.is_file() and not args.linux.is_symlink() and args.linux.stat().st_size == 18171829,
            "private package required")
    raw = args.linux.read_bytes()
    manifest = delivery.inspect(raw, libc.LINUX, target="linux/amd64")
    kernel = prior["kernel"].removeprefix("vmlinuz-")
    with tempfile.TemporaryDirectory(prefix="fons-reboot-", dir="/tmp") as root:
        work = Path(root)
        with zipfile.ZipFile(io.BytesIO(raw)) as z:
            initrd(args, z, work)
        image = work / "scratch.ext4"
        with image.open("xb") as f:
            f.truncate(64 << 20)
        subprocess.run([args.mke2fs, "-q", "-t", "ext4", "-F", "-m", "0", "-b", "4096", image],
                       check=True, timeout=60)
        new, write, query = boot(args, work, True, kernel)
        replay, reread = boot(args, work, False, kernel)
    require(re.fullmatch("[a-f0-9]{32}[.][0-9]{13}[.][a-f0-9]{32}", new["value"])
            and new["value"] == write["value"]["operation_id"] and write["value"]["outcome"] == "succeeded"
            and query["value"] == write["value"]["value"] == dict(record_id="one", text="TRIAL", revision="1")
            and write == replay and query == reread, "receipt or value changed between boots")
    return dict(schema="fons.guest-reboot/v1", probe_sha256=digest(Path(__file__)), fixture_sha256=FIXTURE_SHA,
                package_sha256=libc.LINUX, builds={k: manifest["builds"][k] for k in ("default", "headless")},
                target="linux/amd64", kernel=kernel, glibc="2.41", filesystem="ext4", accel="tcg", native=False,
                boots=2, clean_unmounts=2, application_uid=65534, replays=1, final_revision="1", verdict="passed")


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    for option in (*TOOLS, "loader", "libc", "firmware", "linux", "out"):
        cli.add_argument("--" + option, type=Path, required=True)
    args = cli.parse_args()
    review.new_output(args.out, args.linux.parent)
    for name in (*TOOLS, "firmware"):
        setattr(args, name, getattr(args, name).absolute())
    report = check(args)
    review.PRIVATE["write_new"](args.out, delivery.encode(report))
    print("Verified the private CLI, receipt replay and reread after a clean virtual guest reboot")
