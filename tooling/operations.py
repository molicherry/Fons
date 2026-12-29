"""Build and operate the release ledger through the same commands as a downstream project."""

from contextlib import closing
import hashlib
import json
import os
from pathlib import Path
import secrets
import shutil
import sqlite3

from exercises import EXE, OS, ROOT, command, developer, require, service, sha

PILOT = ROOT / "pilots/releasebook"
INPUTS = "observations.json"
INTAKE = "ledger.intake"
REVIEW = "ledger.review"
GET = "ledger.get"
AUDIT = "ledger.audit"


def revision(app, number):
    path = app / "fons.json"
    data = json.loads(path.read_bytes())
    data["revision"] = number
    path.write_bytes((json.dumps(data, indent=2) + "\n").encode())


def build_pair(kit, work, target=OS):
    app = work / "releasebook"
    app.mkdir()
    for name in ["go.mod", "go.sum", "fons.json", INPUTS] + sorted(p.name for p in PILOT.glob("*.go")):
        shutil.copyfile(PILOT / name, app / name)
    require(json.loads((app / "fons.json").read_bytes())["revision"] == 2, "pilot head")
    developer(kit, app, "doctor")
    packages = []
    for n in (1, 2):
        revision(app, n)
        developer(kit, app, "test")
        dest = work / f"releasebook-r{n}-{target}-amd64.zip"
        result = developer(kit, app, "package", "--target", target, "--out", dest)
        require(result["sha256"] == sha(dest), "pilot package")
        packages.append(dest)
    return packages


class Installation:
    def __init__(self, kit, root, env=None):
        self.bin = kit / "bin" / ("fons-install" + EXE)
        self.root = root
        self.env = dict(env or os.environ, PATH="", GOPROXY="off", GOTOOLCHAIN="local")
        self.args = ["--root", root]

    def call(self, verb, *extra, package=None, expect=None, fail=False, pin=None):
        args = [self.bin, verb, *self.args, *extra]
        if expect:
            args += ["--expect", expect]
        if package:
            args += ["--package", package, "--sha256", pin or sha(package)]
        raw = command(args, self.root.parent, fail=fail, env=self.env, timeout=150)
        if not fail:
            return json.loads(raw)

    def operator(self, *args, role="INTAKE", data=None, fail=False):
        env = dict(self.env, FONS_CALLER_TOKEN=self.env.get("FONS_" + role + "_TOKEN", ""))
        body = json.dumps(data).encode() if data is not None else b""
        raw = command([self.bin, "run", *self.args, "--", *args], self.root.parent,
                      env=env, input=body, fail=fail, secret=True)
        return [json.loads(line) for line in raw.splitlines()]

    def run(self):
        return service([self.bin, "run", *self.args], self.root.parent, self.env)

    def db(self, selected):
        return self.root / "slots" / selected["generation"] / "data/app.db"


def ledger_credentials():
    return dict(os.environ, FONS_INTAKE_TOKEN=secrets.token_hex(32), FONS_REVIEW_TOKEN=secrets.token_hex(32))


def record_hash(row):
    return hashlib.sha256(json.dumps(row, separators=(",", ":")).encode()).hexdigest()


def intake(pipe, env, rows, *, exercise=True):
    user, reviewer = env["FONS_INTAKE_TOKEN"], env["FONS_REVIEW_TOKEN"]
    if exercise:
        pipe.send("query", GET, dict(run_id=rows[0]["run_id"]), error="UNAUTHENTICATED")
        pipe.send("new", INTAKE, rows[0], reviewer, error="FORBIDDEN")
    receipts = {}
    for row in rows:
        receipt = pipe.write(row, user, INTAKE)
        v = receipt["value"]
        require(v["state"] == "pending" and v["revision"] == "1" and v["observation"] == row and
                v["evidence_sha256"] == record_hash(row), "normalized intake")
        receipts[row["run_id"]] = receipt
    require(len(receipts) == len(rows), "duplicate run")
    queue = pipe.send("query", GET, dict(state="pending"), reviewer)["rows"]
    require([r["run_id"] for r in queue] == sorted(receipts), "pending queue")
    page = pipe.send("query", GET, dict(state="pending", after=queue[2]["run_id"]), user)
    require(page["rows"] == queue[3:], "keyset cursor")
    return receipts


def classify(pipe, env, row, verdict, reason, *, exercise=True):
    user, reviewer = env["FONS_INTAKE_TOKEN"], env["FONS_REVIEW_TOKEN"]
    request = dict(run_id=row["run_id"], expected_revision="1", evidence_sha256=record_hash(row),
                   state=verdict, reason=reason)
    if exercise:
        pipe.send("new", REVIEW, request, user, error="FORBIDDEN")
        wrong = dict(request, evidence_sha256="0" * 64)
        op = pipe.send("new", REVIEW, wrong, reviewer)
        pipe.send("invoke", REVIEW, wrong, reviewer, op, error="CONFLICT")
    event = pipe.write(request, reviewer, REVIEW)
    require(event["value"]["state"] == verdict and event["value"]["revision"] == "2", "decision")
    if exercise:
        other = pipe.send("new", REVIEW, request, reviewer)
        pipe.send("invoke", REVIEW, request, reviewer, other, error="CONFLICT")
    return event


def check_ledger(pipe, env, rows, receipts, reviewed):
    user, reviewer = env["FONS_INTAKE_TOKEN"], env["FONS_REVIEW_TOKEN"]
    for row in rows:
        key = row["run_id"]
        selection = dict(run_id=key)
        original = receipts[key]
        require(pipe.send("result", INTAKE, selection, user, original["operation_id"]) == original, "old receipt")
        require(pipe.send("invoke", INTAKE, row, user, original["operation_id"]) == original, "old replay")
        projection = pipe.send("query", GET, selection, reviewer)
        require(projection == reviewed.get(key, original)["value"], "current decision")
        history = pipe.send("query", AUDIT, selection, reviewer)["events"]
        require(len(history) == 1 + (key in reviewed) and history[0]["operation_id"] == original["operation_id"]
                and history[0]["actor"] == "intake", "audit history")
        if key in reviewed:
            require(history[1]["operation_id"] == reviewed[key]["operation_id"] and
                    history[1]["actor"] == "reviewer", "review evidence")


def db_check(path, revision, count, reviewed):
    with closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True)) as db:
        def scalar(sql):
            return db.execute(sql).fetchone()[0]
        require(scalar("PRAGMA integrity_check") == "ok" and not db.execute("PRAGMA foreign_key_check").fetchall(),
                "SQLite integrity")
        require(scalar("SELECT count(*) FROM ledger_runs") == count and
                scalar("SELECT count(*) FROM ledger_events") == count + reviewed and
                scalar("SELECT count(*) FROM fons_command_receipts") == count + reviewed, "audit and receipt counts")
        require(scalar("SELECT count(*) FROM sqlite_master WHERE type='index' AND name='ledger_queue'") == revision - 1,
                "queue migration")
        if revision >= 2:
            plan = db.execute("EXPLAIN QUERY PLAN SELECT run_id,workflow,revision FROM ledger_runs "
                              "WHERE state='pending' AND run_id>'' ORDER BY run_id LIMIT 20").fetchall()
            require(any("ledger_queue" in row[-1] for row in plan), "query did not use the new index")


def observe(kit, work, pair, rows, *, matched=None):
    """Run in a new private root. A local match is never a production approval."""
    verified = matched is not None
    if verified:
        require(matched["observations_sha256"] == sha(PILOT / INPUTS) and rows == json.loads((PILOT / INPUTS).read_bytes())
                and matched["checks"] == [dict(id=r["run_id"], ok=True) for r in rows], "unmatched run IDs")
    app = Installation(kit, work / "ledger-live", ledger_credentials())
    first = app.call("install", package=pair[0])
    require(first["revision"] == 1, "initial revision")
    reviewed = {}
    with app.run() as pipe:
        receipts = intake(pipe, app.env, rows, exercise=not verified)
        if verified:
            row = rows[0]
            reviewed[row["run_id"]] = classify(pipe, app.env, row, "confirmed", "Matched public workflow metadata", exercise=False)
        check_ledger(pipe, app.env, rows, receipts, reviewed)
    db_check(app.db(first), 1, len(rows), len(reviewed))
    before = sha(app.db(first))
    second = app.call("upgrade", package=pair[1], expect=first["selection"])
    require(second["revision"] == 2 and second["rollback"] == first["generation"], "ledger upgrade")
    with app.run() as pipe:
        check_ledger(pipe, app.env, rows, receipts, reviewed)
        if verified:
            for row in rows[1:]:
                reviewed[row["run_id"]] = classify(pipe, app.env, row, "confirmed", "Matched public workflow metadata", exercise=False)
        else:
            row = rows[0]
            reviewed[row["run_id"]] = classify(pipe, app.env, row, "flagged", "Isolated acceptance exercise")
    with app.run() as pipe:
        check_ledger(pipe, app.env, rows, receipts, reviewed)
    require(sha(app.db(first)) == before, "upgrade wrote to the original database")
    db_check(app.db(second), 2, len(rows), len(reviewed))
    status = app.call("status")
    require(status["data_changed"] and status["revision"] == 2, "changed data guard")
    if not verified:
        app.call("rollback", expect=status["selection"], fail=True)
        require(app.call("status") == status, "rejected rollback mutated state")
    return dict(observations=len(rows), jobs=sum(len(r["jobs"]) for r in rows),
                artifacts=sum(len(r["artifacts"]) for r in rows), reviewed=len(reviewed),
                receipts=len(receipts) + len(reviewed), events=len(receipts) + len(reviewed),
                inputs_sha256=sha(PILOT / INPUTS), migration="1-to-2", preserved_original=True,
                index_used=True, replay_after_restart=True, changed_rollback_tested=not verified,
                source="live-metadata" if verified else "locked-observations", release_authority=False)


def operator_checks(kit, work, package, rows):
    app = Installation(kit, work / "operator", ledger_credentials())
    selected = app.call("install", package=package)
    row = rows[0]
    key = row["run_id"]
    app.operator("queue", "pending", role="NONE", fail=True)
    app.operator("--db", str(work / "oops.db"), "--create", fail=True)
    app.operator("--upgrade-from", "sha256:" + "0" * 64, fail=True)
    require(not (work / "oops.db").exists(), "application flags changed the data root")
    app.operator("import", data=[row, row], fail=True)
    app.operator("import", data=rows, role="REVIEW", fail=True)
    require(app.operator("queue", "pending")[0]["rows"] == [], "invalid batch changed records")
    output = app.operator("import", data=rows)
    require(len(output) == 2 * len(rows) and output[0]["operation_id"] == output[1]["operation_id"], "allocated ID")
    require(all(r["state"] == "unchanged" for r in app.operator("import", data=rows)), "repeat import")
    app.operator("import", data=[dict(row, workflow="changed")], fail=True)
    request = dict(run_id=key, expected_revision="1", evidence_sha256=record_hash(row),
                   state="flagged", reason="Operator test")
    app.operator("review", data=request, fail=True)
    result = app.operator("review", role="REVIEW", data=request)
    require(result[1]["value"]["state"] == "flagged", "operator review")
    require(app.operator("show", key)[0]["revision"] == "2", "operator query")
    require(len(app.operator("audit", key)[0]["events"]) == 2, "operator audit")
    require(app.operator("queue", "flagged")[0]["rows"][0]["run_id"] == key, "review queue")
    require(app.operator("import", data=[row])[0]["state"] == "unchanged", "review changed by import")
    db_check(app.db(selected), 2, len(rows), 1)
    return dict(imported=len(rows), duplicate_unchanged=True, scope_checked=True, separate_flags=True)
