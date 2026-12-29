"""Exercise the measured ZIP in pinned Linux userspaces. No mounts, network or automatic pulls."""

import argparse
import io
import json
from pathlib import Path
import re
import secrets
import subprocess
import sys
import zipfile

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [str(ROOT / "tests/f3"), str(ROOT / "tests/f4")]

import delivery
from notebook_build import require

LINUX = "c2ad311c5fc1c03e21d41c9a660fb90ca14e2a3e81decd0286a544d98167d58e"
IMAGES = {
    "almalinux": ("9.9", "2.34", "4af44be4e5e2a369bec919a213a7c372207f5532f33fff29634ea272ec85b46e"),
    "ubuntu": ("22.04", "2.35", "f8094bc50f643efc04935a4bc01e4050c7e117cfaefc6653c8215aa876f7762f"),
    "debian": ("11", "2.31", "e5b6442dd2e9684cf5e87d8338b5968f3b348636fc0be6d7850a381e3731a2bd"),
}
DOCKER = ("docker run --rm --pull=never --network=none --user=65534:65534 --cap-drop=ALL "
          "--security-opt=no-new-privileges --read-only --tmpfs=/trial:rw,exec,nosuid,nodev,size=64m,mode=1777 "
          "--pids-limit=64 --memory=256m --platform=linux/amd64 -i").split()
SETUP = r"""
umask 077
cd /trial
mkdir private
cd private
. /etc/os-release
echo "$ID $VERSION_ID"
uname -rm
if test -x /lib64/libc.so.6; then /lib64/libc.so.6; else /lib/x86_64-linux-gnu/libc.so.6; fi | head -n1
read -r NOTEBOOK_EDITOR
read -r NOTEBOOK_READER
export NOTEBOOK_EDITOR NOTEBOOK_READER
cat > app
chmod 700 app
"""
BOOK = r"""
data='{"record_id":"one","text":"trial","expected_revision":"0"}'
response=$(printf '{"action":"new","name":"example.transform.put","token":"%s","data":%s}\n' \
    "$NOTEBOOK_EDITOR" "$data" | ./app -create -db "$PWD/book.db")
printf '%s\n' "$response"
op=${response##*\"value\":\"}
op=${op%%\"*}
printf '{"action":"invoke","name":"example.transform.put","token":"%s","operation_id":"%s","data":%s}\n' \
    "$NOTEBOOK_EDITOR" "$op" "$data" | ./app -db "$PWD/book.db"
printf '{"action":"query","name":"example.workspace.get","token":"%s","data":{"record_id":"one"}}\n' \
    "$NOTEBOOK_READER" | ./app -db "$PWD/book.db"
"""


def observe(name, binary, data):
    version, libc, pin = IMAGES[name]
    image = "docker.io/library/" + name + "@sha256:" + pin
    negative = name == "debian"
    cmd = SETUP + ("./app --help" if binary == "fons" or negative else BOOK)
    keys = (secrets.token_hex(32) + "\n" + secrets.token_hex(32) + "\n").encode()
    result = subprocess.run([*DOCKER, image, "sh", "-eu", "-c", cmd],
                            input=keys + data, capture_output=True, timeout=60)
    lines = result.stdout.decode().splitlines()
    require(len(lines) >= 3 and lines[0] == name + " " + version and lines[1].endswith(" x86_64")
            and "release version " + libc + "." in lines[2], "unexpected environment " + name)
    if negative:
        require(result.returncode == 1 and b"GLIBC_2.34" in result.stderr and b"not found" in result.stderr
                and len(lines) == 3, "expected loader refusal")
    else:
        require(result.returncode == 0 and not result.stderr, "program failure " + name + "/" + binary)
        if binary == "fons":
            require(b"Usage: fons" in result.stdout and b"--processors" not in result.stdout, "default CLI")
        else:
            ready, new, second, write, third, read = map(json.loads, lines[3:])
            require(all(info["ready"] and info["revision"] == 4 and info["sdk"] == "go/preview.2"
                        for info in (ready, second, third)) and
                    re.fullmatch("[a-f0-9]{32}[.][0-9]{13}[.][a-f0-9]{32}", new["value"]) and
                    write["value"]["operation_id"] == new["value"] and write["value"]["outcome"] == "succeeded"
                    and read["value"] == write["value"]["value"] == dict(record_id="one", text="TRIAL", revision="1"),
                    "unexpected application result")
    return dict(image=image, version=version, kernel=lines[1].split()[0], glibc=libc,
                outcome="loader-refused" if negative else "ran")


def check(path):
    require(not path.is_symlink() and path.is_file() and path.stat().st_size == 18171829, "Linux archive")
    raw = path.read_bytes()
    manifest = delivery.inspect(raw, LINUX, target="linux/amd64")
    systems = {}
    with zipfile.ZipFile(io.BytesIO(raw)) as z:
        for name in IMAGES:
            cli, app = (observe(name, exe, z.read("bin/" + exe)) for exe in ("fons", "notebook"))
            require(cli == app, "different userspaces")
            systems[name] = cli
    require(len({row["kernel"] for row in systems.values()}) == 1, "different kernels")
    return dict(schema="fons.libc-probe/v1", package_sha256=LINUX, builds={key: manifest["builds"][key]
                for key in ("default", "headless")}, systems=systems, verdict="passed")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--linux", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    require(not args.out.resolve().is_relative_to(ROOT) and not args.out.is_symlink()
            and not args.out.exists() and args.out.parent.is_dir(), "new external report required")
    facts = check(args.linux)
    with args.out.open("xb") as f:
        f.write(delivery.encode(facts))
    print("Verified both original executables in three Linux userspaces")
