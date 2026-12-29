"""Exercise the offline F4 reviewer with the two real candidate ZIPs and disposable signing keys."""

import argparse
from copy import deepcopy
import os
from pathlib import Path
import runpy
import subprocess
import tempfile
from unittest.mock import patch

review = runpy.run_path(str(Path(__file__).with_name("review-f4.py")))

import delivery
from notebook_build import require
import preview


def rejected(call, message):
    try:
        call()
    except (OSError, ValueError) as exc:
        require(message in str(exc), "wrong rejection: " + str(exc))
        return
    raise AssertionError("missing rejection: " + message)


def bad_reports(index, reports, app, win):
    for name, keys, value, message in (
        ("windows-cross.json", ["native"], {}, "reproduction"),
        ("windows.json", ["host"], "linux/amd64", "native Windows"),
        ("windows.json", ["attempt"], 0, "native Windows"),
        ("windows.json", ["manifest", "builds", "default"], "0" * 64, "unqualified package"),
        ("windows.json", ["native", "upgrade", "upgrades", 1, "resumed"], False, "upgrade"),
        ("windows.json", ["native", "upgrade", "rollbacks", 0, "replayed"], 0, "rollback"),
        ("windows.json", ["native", "guide_sha256"], "0" * 64, "native checks"),
        ("windows.json", ["native", "startup", "41"], "reopened", "native checks"),
        ("linux.json", ["handoff", "receipts"], 0, "Linux handoff"),
        ("linux.json", ["manifest", "public_release"], True, "unqualified package"),
        ("linux-sdk.json", ["public_go_freeze"], True, "SDK qualification"),
        ("windows-sdk.json", ["probes", "headless", "41"], "0" * 64, "SDK qualification"),
        ("windows-sdk.json", ["plugins", "web", "artifacts"], {}, "SDK qualification"),
    ):
        altered = deepcopy(reports)
        node = altered[name]
        for key in keys[:-1]:
            node = node[key]
        node[keys[-1]] = value
        rejected(lambda: review["check_reports"](index, altered, app, win), message)


def signatures(root, folder, release):
    # Never consult an SSH agent, a user's keys or a network service.
    def keygen(*args, data=b""):
        return subprocess.run(["ssh-keygen", *args], env={"PATH": os.environ["PATH"], "HOME": str(root)},
                              cwd=root, input=data, capture_output=True, check=True, timeout=20).stdout

    def sign(message, namespace):
        return keygen("-Y", "sign", "-n", namespace, "-f", "fixture", data=message)

    sig, allowed, revoked = (root / k for k in ("detached.sig", "allowed", "revoked"))
    keygen("-q", "-t", "ed25519", "-C", "fixture", "-N", "", "-f", "fixture")
    public = (root / "fixture.pub").read_text()
    data = (folder / "release.json").read_bytes()
    ns = review["NAMESPACE"]
    identity = review["IDENTITY"]
    revoked.write_bytes(b"")
    allowed.write_text(identity + " " + public)

    def verify():
        review["origin"](folder, release, sig, allowed, revoked)

    for message, namespace in ((data + b"\n", ns), (data, "unrelated")):
        sig.write_bytes(sign(message, namespace))
        rejected(verify, "signature")
    sig.write_bytes(sign(data, ns))
    allowed.write_text("other " + public)
    rejected(verify, "signature")
    allowed.write_text(identity + ' namespaces="' + ns + '" ' + public)
    verify()
    revoked.write_text(public)
    rejected(verify, "revocation")


def exercise(root, paths, reports, release):
    archives = review["read_packages"](paths, reports)
    swapped = dict(zip(paths, reversed(list(paths.values())), strict=True))
    rejected(lambda: review["read_packages"](swapped, reports), "length")
    target = root / "private release"

    def stage():
        review["stage"](target, archives, reports, release)

    def verify():
        review["verify"](target, reports, release)

    # Simulate an I/O failure immediately before the publication marker.
    real_write = review["write_new"]

    def interrupted(path, body):
        if path.name == "READY":
            raise OSError("injected before READY")
        real_write(path, body)

    with patch.dict(review["stage"].__globals__, write_new=interrupted):
        rejected(stage, "injected")
    rejected(verify, "incomplete")
    rejected(stage, "File exists")
    target = root / "second private release"
    stage()
    verify()
    signatures(root, target, release)
    rejected(stage, "File exists")
    for name, message in (("READY", "metadata"), ("release.json", "metadata"), ("SHA256SUMS", "metadata"),
                          (review["ARCHIVES"]["windows/amd64"], "candidate digest")):
        item = target / name
        good = item.read_bytes()
        item.write_bytes(good[:-1] + bytes([good[-1] ^ 1]))
        rejected(verify, message)
        item.write_bytes(good)
    archive = target / review["ARCHIVES"]["linux/amd64"]
    archive.unlink()
    rejected(verify, "incomplete")
    archive.symlink_to(paths["linux/amd64"])
    rejected(verify, "unexpected file")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--index-sha256", required=True)
    parser.add_argument("--linux", type=Path, required=True)
    parser.add_argument("--windows", type=Path, required=True)
    args = parser.parse_args()
    folder, pin = review["EVIDENCE"], args.index_sha256
    rejected(lambda: review["evidence"](folder, "0" * 64), "untrusted")
    index, reports = review["evidence"](folder, pin)
    app, win = preview.inputs()
    plugins = review["check_reports"](index, reports, app, win)
    bad_reports(index, reports, app, win)
    release = review["manifest"](index, reports, plugins, pin)
    with tempfile.TemporaryDirectory(prefix="f4-review-") as tmp:
        paths = {"linux/amd64": args.linux.resolve(), "windows/amd64": args.windows.resolve()}
        exercise(Path(tmp), paths, reports, release)
    print("F4 pair, interruption, evidence substitution, signature and revocation checks passed")


if __name__ == "__main__":
    main()
