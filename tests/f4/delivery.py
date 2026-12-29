"""Inspect a local Fons candidate with a separately trusted SHA-256. Never execute its contents."""

import argparse
from datetime import datetime, timezone
import hashlib
import io
import json
from pathlib import Path
import re
import stat
import zipfile

SCHEMA = "fons.local-go-candidate/v1"
MAX_BYTES = 64 << 20
PROXY = "proxy/fons.dev/fons/@v/"
MANIFEST = "manifest.json"
TARGETS = {"linux/amd64": ("", "f4-guide"), "windows/amd64": (".exe", "f4-windows-guide")}
PROGRAMS = {p + suffix for suffix, _ in TARGETS.values() for p in ("bin/fons", "bin/notebook")}


def check(condition, message):
    if not condition:
        raise ValueError(message)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def encode(obj):
    return (json.dumps(obj, sort_keys=True, indent=2, allow_nan=False) + "\n").encode()


def mode(name):
    return 0o755 if name in PROGRAMS else 0o644


def build(meta, payload):
    """Pin timestamps, ordering, permissions and compression across rebuilds."""
    buf = io.BytesIO()
    manifest = dict(meta, files={k: sha(v) for k, v in payload.items()})
    check(MANIFEST not in payload, "reserved manifest name")
    with zipfile.ZipFile(buf, "w", allowZip64=False) as z:
        for name, data in sorted({MANIFEST: encode(manifest), **payload}.items()):
            info = zipfile.ZipInfo(name)
            info.create_system = 3
            info.external_attr = (stat.S_IFREG | mode(name)) << 16
            z.writestr(info, data)
    return buf.getvalue()


def inventory(m, payload):
    check(set(m) == {"schema", "platform", "go", "protocol", "public_release", "commit", "sdk", "builds",
                     "api_sha256", "locks", "notices", "inventory_sha256", "evidence", "files"}, "manifest fields")
    check(m["schema"] == SCHEMA and m["platform"] in TARGETS and m["go"] == "go1.26.0"
          and m["public_release"] is False and m["protocol"] == "go/preview.2", "wrong candidate")
    sdk = m["sdk"]
    check(set(sdk) == {"version", "commit", "zip_sha256"} and set(m["locks"]) == {"go.mod", "go.sum"}
          and set(m["builds"]) == {"default", "headless", "web"}, "release fields")
    version = sdk["version"]
    check(re.fullmatch(r"[0-9a-f]{40}", m["commit"]) and sdk["commit"] == m["commit"] and
          re.fullmatch(r"v0\.0\.0-[0-9]{14}-" + m["commit"][:12], version), "wrong SDK version")
    proxy = PROXY + version
    suffix, guide = TARGETS[m["platform"]]
    default, consumer = "bin/fons" + suffix, "bin/notebook" + suffix
    required = {default, consumer, "api.json", "notices/index.json", "template/go.mod", "template/go.sum",
                "template/main.go", "template/journal.go", "template/browser.go", "template/local.go",
                "template/load_test.go", "template/notebook_test.go", guide + ".md", guide + ".zh-CN.md"}
    required.update(proxy + ext for ext in (".zip", ".mod", ".info"))
    required.update("notices/" + h + ".txt" for h in m["notices"])
    check(m["notices"] and sorted(set(m["notices"])) == m["notices"] and
          all(re.fullmatch(r"[0-9a-f]{64}", h) for h in m["notices"]), "notice inventory")
    check(set(payload) == required and m["files"] == {k: sha(v) for k, v in payload.items()}, "file inventory")
    hashes = m["files"]
    index = json.loads(payload["notices/index.json"])
    # The manifest and members could agree while silently omitting a notice.
    # Also join them to the independently reviewed dependency inventory.
    needed = {h for key in ("go", "npm") for component in index[key]["components"].values()
              for h in component.get("files", {}).values()}
    check(index["schema"] == "fons.dependency-evidence/v1" and needed == set(m["notices"])
          and all(hashes["notices/" + h + ".txt"] == h for h in needed), "notice inventory or text")
    check(hashes[proxy + ".mod"] == index["locks"]["go.mod"], "SDK module lock")
    when = datetime.strptime(version.split("-")[1], "%Y%m%d%H%M%S").replace(tzinfo=timezone.utc)
    info = json.dumps({"Version": version, "Time": when.isoformat()}).encode()
    check(hashes[proxy + ".zip"] == sdk["zip_sha256"] and payload[proxy + ".info"] == info and
          hashes["api.json"] == m["api_sha256"] and hashes["notices/index.json"] == m["inventory_sha256"]
          and hashes[consumer] == m["builds"]["headless"] and hashes[default] == m["builds"]["default"]
          and all(hashes["template/" + k] == m["locks"][k] for k in ("go.mod", "go.sum")), "manifest pins")
    check(set(m["evidence"]) == {"index", "application", "linux", "windows"} and
          all(re.fullmatch("[0-9a-f]{64}", h) for h in (*m["evidence"].values(), m["builds"]["web"])),
          "evidence pins")


def inspect(raw, expected, output=None, *, target=None):
    check(len(raw) <= MAX_BYTES and sha(raw) == expected, "candidate digest")
    files = {}
    with zipfile.ZipFile(io.BytesIO(raw)) as z:
        check(0 < len(z.infolist()) <= 256 and sum(v.file_size for v in z.infolist()) <= MAX_BYTES, "archive size")
        for info in z.infolist():
            name = info.filename
            # Accept only regular files. The exact inventory is checked before
            # creating anything, including the extraction directory itself.
            check(name == info.orig_filename and name not in files and info.compress_type == zipfile.ZIP_STORED and
                  info.external_attr >> 16 == stat.S_IFREG | mode(name), "unexpected ZIP member")
            files[name] = z.read(info)
    check(MANIFEST in files, "missing manifest")
    data = files.pop(MANIFEST)
    manifest = json.loads(data)
    check(data == encode(manifest), "non-canonical manifest")
    inventory(manifest, files)
    check(target is None or manifest["platform"] == target, "wrong platform")
    # Reject alternate local headers, prepended bytes, comments and trailing
    # records which other ZIP implementations might interpret differently.
    check(build(manifest, files) == raw, "non-canonical ZIP")
    if output is not None:
        output.mkdir(mode=0o700, exist_ok=False)
        for name, body in {MANIFEST: data, **files}.items():
            path = output / name
            path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
            with path.open("xb") as f:
                f.write(body)
            path.chmod(mode(name))
    return manifest


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path)
    parser.add_argument("--sha256", required=True)
    parser.add_argument("--target", choices=TARGETS, help="require this OS and architecture")
    parser.add_argument("--extract", type=Path, help="optional new directory in a trusted private location")
    args = parser.parse_args()
    with args.archive.open("rb") as source:
        meta = inspect(source.read(MAX_BYTES + 1), args.sha256, args.extract, target=args.target)
    print("Verified private", meta["platform"], meta["protocol"], "candidate", meta["commit"])


if __name__ == "__main__":
    try:
        main()
    except (KeyError, ValueError, TypeError, AttributeError, OSError, RuntimeError, zipfile.BadZipFile) as error:
        raise SystemExit(f"Cannot verify candidate ({error})") from error
