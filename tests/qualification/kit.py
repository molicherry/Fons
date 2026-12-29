"""Build or byte-compare a private, source-only Go review kit on the measured Linux host."""

import argparse
import io
import os
from pathlib import Path
import tempfile
import zipfile

import review
import client
import delivery
import modules
from notebook_build import Template, digest, require
import preview


def contents(root, report, release):
    sdk = report["sdk"]
    pin = sdk["candidate"]
    proxy = modules.full(root, modules.packer(root), pin)
    app = modules.consumer(root / "external", preview.SOURCE, proxy, pin, root / "modules")
    require(app.locks() == sdk["independent_locks"], "external client lock changed")
    data = {"review.json": delivery.encode(report), "api.json": preview.LOCK.read_bytes()}
    for base, folder in (("proxy", proxy), ("template", app.cwd)):
        for path in folder.rglob("*"):
            if path.is_file():
                require(not path.is_symlink(), "unexpected source link")
                data[base + "/" + path.relative_to(folder).as_posix()] = path.read_bytes()
    require(len([k for k in data if k.startswith("proxy/")]) == 3, "expected one complete module")
    for suffix in (".md", ".zh-CN.md"):
        guide = (review.ROOT / "docs" / ("f4-sdk-kit" + suffix)).read_bytes()
        data["README" + suffix] = guide.replace(b"](f4-sdk-kit", b"](README")
    name = review.PRIVATE["ARCHIVES"]["linux/amd64"]
    raw = review.read(release / name, delivery.MAX_BYTES)
    expected = report["platforms"]["package-debian"]["package_sha256"]
    delivery.inspect(raw, expected, target="linux/amd64")
    with zipfile.ZipFile(io.BytesIO(raw)) as z:
        data.update({k: z.read(k) for k in z.namelist() if k.startswith("notices/")})
    data["SHA256SUMS"] = "".join(delivery.sha(data[k]) + "  " + k + "\n" for k in sorted(data)).encode()
    return data


def assemble(data):
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_STORED) as archive:
        for filename, body in sorted(data.items()):
            info = zipfile.ZipInfo(filename)
            info.create_system = 3
            info.external_attr = 0o100600 << 16
            archive.writestr(info, body)
    return buf.getvalue()


def exercise(root, raw, report):
    # Only unpack the bytes just constructed from the trusted checkout and pins.
    dest = root / "review kit"
    with zipfile.ZipFile(io.BytesIO(raw)) as archive:
        archive.extractall(dest)
    (dest / "template").rename(dest / "consumer")
    app = Template(dest, preview.SOURCE, dest / "proxy", report["sdk"]["candidate"])
    require(app.locks() == report["sdk"]["independent_locks"], "locked build changed template")
    manifest = preview.read(review.EVIDENCE / "debian.json")["checks"]["programs"]
    program = app.build("headless")
    require(digest(program) == manifest["candidate"] and digest(app.build("web")) == manifest["web"],
            "cannot reproduce the two measured Debian builds")
    client.restart(root / "fresh", program, 4)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--index-sha256", required=True)
    parser.add_argument("--private", type=Path, required=True, help="original private amd64 pair")
    dest = parser.add_mutually_exclusive_group(required=True)
    dest.add_argument("--out", type=Path, help="new review ZIP in a private external folder")
    dest.add_argument("--verify", type=Path, help="compare a received ZIP with a trusted rebuild")
    args = parser.parse_args()
    checkout = preview.checkout()
    if args.out:
        review.new_output(args.out, args.private)
    report = review.review(args.index_sha256, folder=args.private)
    os.environ.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="", GOPROXY="off", GOAMD64="v1",
                      GOOS="linux", GOARCH="amd64", GOEXPERIMENT="", CGO_ENABLED="1", GOMAXPROCS="4")
    require(preview.go("version") == "go version go1.26.0 linux/amd64", "use Go 1.26.0 on Linux amd64")
    with tempfile.TemporaryDirectory(prefix="kit-") as temp:
        root = Path(temp).resolve()
        require(not root.is_relative_to(review.ROOT), "external work directory required")
        raw = assemble(contents(root, report, args.private))
    if args.verify:
        require(review.read(args.verify, len(raw)) == raw, "received ZIP differs from the review kit")
    with tempfile.TemporaryDirectory(prefix="consume-") as temp:
        exercise(Path(temp).resolve(), raw, report)
    require(preview.checkout() == checkout, "checkout changed")
    if args.out:
        review.PRIVATE["write_new"](args.out, raw)
        require(digest(args.out) == delivery.sha(raw), "output changed")
    print("Verified private source kit", delivery.sha(raw))


if __name__ == "__main__":
    main()
