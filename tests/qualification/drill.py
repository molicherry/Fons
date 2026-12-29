"""Offline exercise only. All identities and the release ledger die with the temporary directory."""

import os
from pathlib import Path
import subprocess
import tempfile
import time

import delivery
from notebook_build import require

ROLES = ("builder", "reviewer")
NAMESPACE = "fons-release-exercise-v1"


def advance(subject, state, envelope, moment, authenticate):
    """Verify before deriving the next in-memory state. Never write a deployment or a policy."""
    expected = {"channel", "action", "subject", "sequence", "previous", "issued", "expires"}
    require(set(envelope) == expected and envelope["channel"] == "exercise"
            and envelope["subject"] == subject, "unreviewed scope")
    seq, action, issued, expires = (envelope[k] for k in ("sequence", "action", "issued", "expires"))
    require(type(seq) is int and seq == state["sequence"] + 1 and envelope["previous"] == state["last"],
            "stale sequence or predecessor")
    require(type(issued) is int and type(expires) is int and issued <= moment < expires
            and 0 < expires - issued <= 86400, "expired or premature")
    transitions = {("empty", "select"): "selected", ("selected", "withdraw"): "withdrawn",
                   ("withdrawn", "restore"): "selected"}
    phase = transitions.get((state["phase"], action))
    require(phase is not None, "invalid transition")
    raw = delivery.encode(envelope)
    authenticate(raw)
    return dict(sequence=seq, last=delivery.sha(raw), phase=phase)


def exercise(report):
    require(report["packages_checked"] is True and report["public_release"] is False, "require verified private pair")
    subject = dict(manifest=report["private_manifest_sha256"], review=report["index_sha256"],
                   inventory=report["inventory_sha256"], module=report["sdk"]["candidate"]["sum"],
                   profiles=delivery.sha(delivery.encode(report["platforms"])))
    # Independent private test keys only. No agent, external signer, network or inherited user home.
    with tempfile.TemporaryDirectory(prefix="fons-exercise-") as directory:
        root = Path(directory).resolve()

        def ssh(*args, data=b""):
            return subprocess.run(["ssh-keygen", *args], cwd=root, input=data, capture_output=True, timeout=20,
                                  env={"PATH": os.environ["PATH"], "HOME": str(root)}, check=True).stdout

        keys = {}
        for role in ROLES:
            ssh("-q", "-t", "ed25519", "-C", "exercise", "-N", "", "-f", role)
            keys[role] = (root / (role + ".pub")).read_text("ascii")
        allowed, revoked = root / "allowed", root / "revoked"
        revoked.write_bytes(b"")

        def sign(statement, namespace=NAMESPACE):
            for role in ROLES:
                sig = ssh("-Y", "sign", "-f", role, "-n", namespace, data=delivery.encode(statement))
                (root / (role + ".sig")).write_bytes(sig)

        def authenticate(data):
            # The fixture uses raw OpenSSH public keys. Compare key material without its comment.
            require(len({key.split()[1] for key in keys.values()}) == 2, "same key for both roles")
            for role in ROLES:
                allowed.write_text(role + ' namespaces="' + NAMESPACE + '" ' + keys[role], encoding="ascii")
                try:
                    ssh("-Y", "verify", "-n", NAMESPACE, "-I", role, "-f", allowed, "-r", revoked,
                        "-s", role + ".sig", data=data)
                except subprocess.CalledProcessError as error:
                    raise ValueError("signature or revocation") from error

        now = int(time.time())
        initial = dict(sequence=0, phase="empty", last=None)
        first = dict(sequence=1, previous=None, action="select", subject=subject,
                     channel="exercise", issued=now, expires=now + 3600)
        refused = []

        def reject(label, reason, envelope=first, state=initial):
            try:
                advance(subject, state, envelope, now, authenticate)
            except ValueError as exc:
                require(str(exc) == reason, "unexpected refusal " + label)
                refused.append(label)
                return
            raise AssertionError("missing refusal " + label)

        sign(first)
        active = advance(subject, initial, first, now, authenticate)
        reject("replay", "stale sequence or predecessor", state=active)
        changed = dict(first, expires=now + 60)
        reject("signed-bytes", "signature or revocation", changed)
        sign(first, "fons-private-preview-v1")
        reject("preview-namespace", "signature or revocation")
        sign(first)
        revoked.write_text(keys["reviewer"], encoding="ascii")
        reject("revoked-reviewer", "signature or revocation")
        revoked.write_bytes(b"")
        (root / "reviewer.sig").write_bytes((root / "builder.sig").read_bytes())
        reject("missing-reviewer", "signature or revocation")
        saved = keys["reviewer"]
        keys["reviewer"] = keys["builder"]
        reject("shared-key", "same key for both roles")
        keys["reviewer"] = saved
        for label, mutation, reason in [
            ("public-channel", dict(channel="public"), "unreviewed scope"),
            ("other-release", dict(subject=dict(subject, manifest="0" * 64)), "unreviewed scope"),
            ("foreign-index", dict(subject=dict(subject, review="0" * 64)), "unreviewed scope"),
            ("time-limit", dict(expires=now+86401), "expired or premature"),
            ("expired", dict(issued=now-1, expires=now), "expired or premature"),
            ("future", dict(issued=now+1), "expired or premature"),
            ("skip", dict(sequence=2), "stale sequence or predecessor"),
            ("predecessor", dict(previous="a" * 64), "stale sequence or predecessor"),
            ("restore-without-withdrawal", dict(action="restore"), "invalid transition"),
        ]:
            wrong = dict(first, **mutation)
            sign(wrong)
            reject(label, reason, wrong)

        stop = dict(first, sequence=2, previous=active["last"], action="withdraw")
        sign(stop)
        withdrawn = advance(subject, active, stop, now, authenticate)
        resume = dict(first, sequence=3, previous=withdrawn["last"], action="restore")
        sign(resume)
        final = advance(subject, withdrawn, resume, now, authenticate)
        require(final["phase"] == "selected" and final["sequence"] == 3 and initial["sequence"] == 0,
                "unexpected exercise state")
    return dict(mode="exercise", actions=["select", "withdraw", "restore"], denied=refused)
