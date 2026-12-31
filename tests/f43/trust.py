"""Exercise-only release ledger. No production root, network client or publication path."""

from concurrent.futures import ThreadPoolExecutor
from contextlib import closing
import json
import multiprocessing
import os
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile
import threading
import time

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [str(ROOT / "tests" / name) for name in ("qualification", "f4", "f3")]
import delivery
import drill
from notebook_build import require

EMPTY = dict(sequence=0, last=None, phase="empty", witnessed=0, receipt=None)
LIMIT = 32
ROLES = drill.ROLES


def ssh(directory, *args, data=b""):
    env = dict(HOME=str(directory), PATH=os.environ["PATH"])
    if os.name == "nt":
        env["SystemRoot"] = os.environ["SystemRoot"]
    return subprocess.run(["ssh-keygen", *args], cwd=directory, input=data, capture_output=True,
                          env=env, check=True, timeout=20).stdout


def identities(folder):
    keys = {}
    for role in ROLES:
        ssh(folder, "-q", "-t", "ed25519", "-C", "exercise", "-N", "", "-f", role)
        keys[role] = (folder / (role + ".pub")).read_text("ascii")
    return keys


def subject(release, policy):
    return dict(release=release, policy=delivery.sha(delivery.encode(policy)))


def sign(folder, statement):
    signatures = {}
    for role in ROLES:
        signatures[role] = ssh(folder, "-Y", "sign", "-f", role, "-n", drill.NAMESPACE,
                               data=delivery.encode(statement)).decode("ascii")
    return dict(statement=statement, signatures=signatures)


def authenticate(data, policy, signatures):
    keys = policy["keys"]
    require(set(signatures) == set(keys) == set(ROLES), "role set")
    require(len({k.split()[1] for k in keys.values()}) == len(ROLES), "distinct role keys")
    with tempfile.TemporaryDirectory(prefix="verify-") as tmp:
        base = Path(tmp)
        (base / "revoked").write_text("".join(policy["revoked"]), encoding="ascii", newline="\n")
        for role in ROLES:
            allowed = role + ' namespaces="' + drill.NAMESPACE + '" ' + keys[role]
            (base / "allowed").write_text(allowed, encoding="ascii", newline="\n")
            (base / "signature").write_bytes(signatures[role].encode("ascii"))
            try:
                ssh(base, "-Y", "verify", "-I", role, "-n", drill.NAMESPACE, "-f", "allowed",
                    "-r", "revoked", "-s", "signature", data=data)
            except subprocess.CalledProcessError as e:
                raise ValueError("signature or revocation") from e


def evaluate(release, roots, prior, entry):
    # Trust inputs and witnessed time come from the test custodian, never
    # from a package. Historical verification uses the policy in force then.
    require(set(entry) == {"statement", "signatures", "witnessed"}, "unexpected receipt")
    now = entry["witnessed"]
    require(type(now) is int and now >= prior["witnessed"], "clock rollback")
    applicable = [p for p in roots if p["start"] <= now < p["end"]]
    require(len(applicable) == 1, "no unique current policy")
    policy = applicable[0]
    envelope = entry["statement"]
    require(envelope["issued"] >= policy["start"] and envelope["expires"] <= policy["end"],
            "outside policy lifetime")
    next_state = drill.advance(subject(release, policy), prior, envelope, now,
                               lambda b: authenticate(b, policy, entry["signatures"]))
    # Bind the signatures and the independent observation time, too.
    return dict(next_state, witnessed=now,
                receipt=delivery.sha(delivery.encode(dict(previous=prior["receipt"], entry=entry))))


def create(path):
    with path.open("xb"):
        pass
    with closing(sqlite3.connect(path)) as db:
        db.execute("PRAGMA synchronous=FULL")
        db.execute("CREATE TABLE receipts(sequence INTEGER PRIMARY KEY, body BLOB NOT NULL) STRICT")
        db.commit()


def history(db, release, roots, checkpoint):
    require(db.execute("PRAGMA integrity_check(1)").fetchall() == [("ok",)], "ledger integrity")
    state = EMPTY
    for seq, raw in db.execute("SELECT sequence, body FROM receipts ORDER BY sequence LIMIT ?", (LIMIT+1,)):
        require(seq == state["sequence"]+1 <= LIMIT and len(raw) <= 16384, "receipt sequence")
        entry = json.loads(raw)
        require(delivery.encode(entry) == raw, "noncanonical receipt")
        state = evaluate(release, roots, state, entry)
    require(delivery.encode(state) == delivery.encode(checkpoint), "independent checkpoint mismatch")
    return state


def audit(path, release, roots, checkpoint):
    with closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True)) as db:
        db.execute("PRAGMA trusted_schema=OFF")
        db.execute("BEGIN")
        return history(db, release, roots, checkpoint)


def apply(path, release, roots, checkpoint, entry, cut=None):
    with closing(sqlite3.connect(path.as_uri() + "?mode=rw", uri=True, timeout=3)) as db:
        db.execute("PRAGMA trusted_schema=OFF")
        db.execute("PRAGMA synchronous=FULL")
        require(db.execute("PRAGMA synchronous").fetchone() == (2,), "sync setting")
        db.execute("BEGIN IMMEDIATE")
        prior = history(db, release, roots, checkpoint)
        row = evaluate(release, roots, prior, entry)
        raw = delivery.encode(entry)
        require(row["sequence"] <= LIMIT and len(raw) <= 16384, "receipt budget")
        db.execute("INSERT INTO receipts VALUES(?, ?)", (row["sequence"], raw))
        if cut == "before":
            os._exit(81)
        db.commit()
        if cut == "after":
            os._exit(82)
        return row


def interrupt(when, *args):
    child = multiprocessing.get_context("spawn").Process(target=apply, args=(*args, when))
    child.start()
    try:
        child.join(45)
        require(child.exitcode == {"before": 81, "after": 82}[when], "wrong process cut")
    finally:
        if child.is_alive():
            child.kill()
            child.join()
        child.close()


def competing_writers(path, release, policies, prior, entry):
    # Two publishers can lose the same response. Serialize the checkpoint
    # comparison with the insert, then re-read the winning receipt.
    barrier = threading.Barrier(2, timeout=15)

    def submit():
        barrier.wait()
        try:
            return apply(path, release, policies, prior, entry)
        except ValueError as e:
            require(str(e) == "independent checkpoint mismatch", "unexpected writer conflict")
            return None

    with ThreadPoolExecutor(max_workers=2) as pool:
        results = [pool.submit(submit) for _ in range(2)]
        outcomes = [f.result() for f in results]
    require(outcomes.count(None) == 1, "concurrent checkpoint violation")
    winner = next(row for row in outcomes if row is not None)
    return audit(path, release, policies, winner)


def selected(path, release, roots, checkpoint, receive):
    # Retrieval is outside the ledger transaction. Recheck after all bytes
    # arrive so even a withdrawal followed by restoration invalidates a read.
    state = audit(path, release, roots, checkpoint)
    require(state["phase"] == "selected", "no active selection")
    result = receive(release["artifacts"])
    audit(path, release, roots, state)
    return result


def exercise(release, receive):
    require(release["channel"] == "private-amd64" and release["public_release"] is False, "review only")
    now = int(time.time())
    refused = []

    def deny(label, reason, fn, *args):
        try:
            fn(*args)
        except ValueError as e:
            require(str(e) == reason, "wrong rejection " + label)
            refused.append(label)
            return
        raise AssertionError("missing rejection " + label)

    def request(policy, previous, action, moment):
        return dict(channel="exercise", subject=subject(release, policy), action=action,
                    sequence=previous["sequence"] + 1, previous=previous["last"],
                    issued=moment, expires=moment + 600)

    with tempfile.TemporaryDirectory(prefix="ledger-") as tmp:
        root = Path(tmp)
        path = root / "history.db"
        create(path)
        with tempfile.TemporaryDirectory(prefix="test-issuer-") as keydir:
            first, second = (Path(keydir)/x for x in ("old", "new"))
            first.mkdir()
            second.mkdir()
            old = dict(keys=identities(first), start=now-10, end=now+900, revoked=[])
            new = dict(keys=identities(second), start=old["end"], end=now+3600,
                       revoked=list(old["keys"].values()))
            policies = (old, new)
            require(len({v.split()[1] for p in policies for v in p["keys"].values()}) == 4, "rotation")
            a = request(old, EMPTY, "select", now)
            select = dict(sign(first, a), witnessed=now)
            chosen = evaluate(release, policies, EMPTY, select)
            interrupt("before", path, release, policies, EMPTY, select)
            audit(path, release, policies, EMPTY)
            interrupt("after", path, release, policies, EMPTY, select)
            deny("lost-ack-old-checkpoint", "independent checkpoint mismatch",
                 audit, path, release, policies, EMPTY)
            audit(path, release, policies, chosen)
            deny("duplicate", "stale sequence or predecessor", apply, path, release, policies, chosen, select)
            b = request(new, chosen, "withdraw", now+1000)
            withdraw = dict(sign(second, b), witnessed=now+1000)
            retired = dict(sign(first, b), witnessed=now+1000)
            deny("retired-signers", "signature or revocation", apply, path, release, policies, chosen, retired)
            for label, keys, revoked, why in (
                ("revoked-builder", new["keys"], [new["keys"]["builder"]], "signature or revocation"),
                ("revoked-reviewer", new["keys"], [new["keys"]["reviewer"]], "signature or revocation"),
                ("role-reuse", dict.fromkeys(ROLES, new["keys"]["builder"]), [], "distinct role keys"),
            ):
                invalid = dict(new, keys=keys, revoked=revoked)
                msg = request(invalid, chosen, "withdraw", now+1000)
                deny(label, why, evaluate, release, [invalid], chosen, dict(sign(second, msg), witnessed=now+1000))
            for label, edits, why in (
                ("production", dict(channel="production"), "unreviewed scope"),
                ("new-subject", dict(subject=subject(dict(release, public_release=True), new)), "unreviewed scope"),
                ("skip-sequence", dict(sequence=3), "stale sequence or predecessor"),
                ("wrong-predecessor", dict(previous=None), "stale sequence or predecessor"),
                ("expiry", dict(expires=now+1000), "expired or premature"),
                ("future", dict(issued=now+1050), "expired or premature"),
                ("overlong-policy", dict(expires=new["end"]+1), "outside policy lifetime"),
            ):
                msg = dict(sign(second, dict(b, **edits)), witnessed=now+1000)
                deny(label, why, evaluate, release, policies, chosen, msg)
            deny("clock-rollback", "clock rollback", evaluate, release, policies, chosen,
                 dict(withdraw, witnessed=now-1))
            deny("overlap", "no unique current policy", evaluate, release, (*policies, new), chosen, withdraw)
            deny("stale-root", "no unique current policy", evaluate, release, (old,), chosen, withdraw)
            deny("missing-reviewer", "role set", evaluate, release, policies, chosen,
                 dict(withdraw, signatures={"builder": withdraw["signatures"]["builder"]}))
            withdrawn = evaluate(release, policies, chosen, withdraw)

            def interrupted_read(pin):
                result = receive(pin)
                require(competing_writers(path, release, policies, chosen, withdraw) == withdrawn,
                        "unexpected withdrawal")
                return result

            deny("withdrawal-during-retrieval", "independent checkpoint mismatch",
                 selected, path, release, policies, chosen, interrupted_read)
            deny("withdrawn", "no active selection", selected, path, release, policies, withdrawn, receive)
            stale = root / "stale.db"
            with closing(sqlite3.connect(path)) as db, closing(sqlite3.connect(stale)) as replica:
                db.backup(replica)
            c = request(new, withdrawn, "restore", now+1010)
            restore = dict(sign(second, c), witnessed=now+1010)
            confirmed = evaluate(release, policies, withdrawn, restore)

        # No private keys or signing service are available during recovery.
        require(not Path(keydir).exists(), "offline signing fixture retained")
        require(apply(path, release, policies, withdrawn, restore) == confirmed, "offline restoration")
        audit(path, release, policies, confirmed)
        deny("old-replica", "independent checkpoint mismatch",
             selected, stale, release, policies, confirmed, receive)
        # The custodian holds the independently witnessed prior checkpoint
        # and signed successor. An older replica alone is insufficient.
        require(apply(stale, release, policies, withdrawn, restore) == confirmed, "replica roll-forward")
        retrieved = selected(stale, release, policies, confirmed, receive)
        deny("missing-policy-history", "no unique current policy", audit, path, release, [new], confirmed)
        with closing(sqlite3.connect(stale)) as db:
            db.execute("UPDATE receipts SET body=? WHERE sequence=1",
                       (delivery.encode(dict(select, statement=dict(a, expires=now+599))),))
            db.commit()
        deny("changed-receipt", "signature or revocation", audit, stale, release, policies, confirmed)

    return dict(scope="exercise", namespace=drill.NAMESPACE, roles=list(ROLES), policies=2, key_pairs=4,
                release_sha256=delivery.sha(delivery.encode(release)), concurrent_winners=1, replica_replayed=True,
                process_cuts=["before-commit", "after-commit"], recovered_without_signer=True,
                phase=confirmed["phase"], sequence=confirmed["sequence"], refusals=refused, retrieved=retrieved,
                real_trust=False, public_release=False)
