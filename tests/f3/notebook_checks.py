"""App-owned facts missing from the built-in A01-A12 fixtures."""

import contextlib
import json
import os
import statistics
import time
from pathlib import Path
import shutil
import sqlite3
import subprocess

from notebook_build import ROOT, digest, require
from notebook_client import Book, COMMAND, PUT, entry, record, snapshot, state, target


def apply_sql(db, stmt):
    # Only disposable, stopped copies owned by this run.
    with contextlib.closing(sqlite3.connect(db)) as cx:
        cx.executescript(stmt)
        cx.commit()


def indexed_lookup(cx, rev):
    # Follow the owner's bounded lookup on the actual upgraded database.
    rows = cx.execute("SELECT name,origin FROM pragma_index_list('notebook_entries')").fetchall()
    indexes = {origin: name for name, origin in rows}
    require("pk" in indexes and len(indexes) == len(rows), "invalid owner indexes")
    name = indexes["pk"] if rev >= 3 else "notebook_latest"
    require(set(indexes.values()) == {indexes["pk"], name}, "unexpected extra index")
    columns = [row for row in cx.execute(
        "SELECT name,desc FROM pragma_index_xinfo(?) WHERE key=1 ORDER BY seqno", (name,))]
    expected = [("item", 0), ("revision", 0)] if rev >= 3 else [("item", 0), ("revision", 1), ("body", 0)]
    hint = "" if rev >= 3 else " INDEXED BY notebook_latest"
    plan = cx.execute("EXPLAIN QUERY PLAN SELECT body,revision FROM notebook_entries" + hint +
                      " WHERE item=? ORDER BY revision DESC LIMIT 1", ("archive",)).fetchall()
    require(columns == expected and len(plan) == 1 and "SEARCH" in plan[0][-1] and name in plan[0][-1],
            "unexpected lookup or temporary sort")
    return dict(index="primary" if rev >= 3 else name, keys=[k for k, _ in columns], sorted_in_index=True)


def upgrade(root, old, middle, third, rebuilt, current):
    source = root / "original" / "book.db"
    versions = {1: old, 2: middle, 3: third, 4: current}
    require(digest(rebuilt) != digest(third), "same revision test needs a different executable")
    pins = {v: "sha256:" + digest(program) for v, program in versions.items()}
    with Book(old, source, create=True) as b:
        require((b.info["revision"], b.info["sdk"]) == (1, "go/preview.1"), "previous pairing")
        commands = [(data, b.write(data)) for data in (
            entry("archive", "  origin  "), entry("archive", "m"*1024, 1),
            entry("archive", "latest", 2), entry("keep", "  note中  "))]
    before = state(source)
    require(len(before["receipts"]) == 4 and len(before["records"]) == 4 and
            all(row[1:] == (pins[1], 1) for row in before["releases"]), "baseline records")
    require([r["value"] for _, r in commands] == [
        record("archive", "ORIGIN", 1), record("archive", "M"*1024, 2),
        record("archive", "LATEST", 3), record("keep", "NOTE中", 1)], "initial revisions")

    def copy(name, original=source):
        db = root / name / "book.db"
        db.parent.mkdir(mode=0o700)
        shutil.copyfile(original, db)
        return db

    def replay(b):
        for data, reply in commands:
            op = reply["operation_id"]
            require(b.send("result", PUT, target(data["record_id"]), op) == reply ==
                    b.send("invoke", PUT, data, op), "same-operation replay")
        require(b.query("archive") == commands[2][1]["value"] and
                b.query("keep") == commands[3][1]["value"], "incorrect history or projection")

    blocked = {}
    for name, sql in {
        "schema": "UPDATE schema_migrations SET checksum=lower(hex(randomblob(32))) WHERE owner='notes'",
        "contract": "UPDATE module_configs SET contract_version='9.0.0' WHERE module_id='notes'",
        "window": "DELETE FROM fons_idempotency_windows WHERE command_id='notes.trim'",
        "binding": "UPDATE extension_bindings SET provider_id='other' WHERE extension_id='notes.batch'",
        "pin": "",
        "jump": "",
    }.items():
        db = copy(name)
        if sql:
            apply_sql(db, sql)
        with snapshot(db) as cx:
            original = cx.execute("SELECT count(*) FROM schema_migrations").fetchone()[0]
        pin = "sha256:"+"0"*64 if name == "pin" else pins[1]
        Book(current if name == "jump" else middle, db, upgrade=pin, refuse="UNSUPPORTED_VERSION")
        with snapshot(db) as cx:
            require(cx.execute("SELECT count(*) FROM schema_migrations").fetchone()[0] == original and
                    cx.execute("SELECT DISTINCT release,revision FROM module_selections").fetchall() == [(pins[1], 1)]
                    and cx.execute("SELECT count(*) FROM fons_command_receipts").fetchone()[0] == 4,
                    "incompatible pairing mutated " + name)
        blocked[name] = "UNSUPPORTED_VERSION"

    path, steps, copies = source, [], []
    for rev in (2, 3, 4):
        previous, program = versions[rev-1], versions[rev]
        prior = state(path)
        copies.append((rev-1, path, digest(path), prior))
        if rev in (3, 4):
            key, wrong = ("skip_third", current) if rev == 3 else ("same_revision", rebuilt)
            rejected = copy(key, path)
            Book(wrong, rejected, upgrade=pins[rev-1], refuse="UNSUPPORTED_VERSION")
            intact = state(rejected)
            require(all(intact[k] == prior[k] for k in prior if k != "epoch"), "changed " + key)
            blocked[key] = "UNSUPPORTED_VERSION"
        candidate = copy("upgrade-" + str(rev), path)
        Book(program, candidate, refuse="UNSUPPORTED_VERSION")
        apply_sql(candidate, """CREATE TRIGGER cut BEFORE UPDATE OF release ON module_selections
            WHEN old.module_id='catalog' BEGIN SELECT RAISE(ABORT,'offline test'); END;""")
        Book(program, candidate, upgrade=pins[rev-1], refuse="INTERNAL")
        partial = state(candidate)
        added = set(partial["contracts"]) - set(prior["contracts"])
        require(all(prior[k] == partial[k] for k in ("releases", "records", "windows", "receipts", "catalog")),
                "partial selection")
        checksum = None
        if rev == 4:
            require(partial["contracts"] == prior["contracts"], "unexpected migration on code-only upgrade")
        else:
            require(set(prior["contracts"]) < set(partial["contracts"]) and len(added) == 1, "schema delta")
            owner, migration, checksum, status = added.pop()
            require((owner, migration, status) == ("notes", f"{rev:04d}", "applied"), "owner ledger")
        with snapshot(candidate) as cx:
            require(cx.execute("SELECT DISTINCT revision FROM module_configs").fetchall() == [(rev-1,)], "partial config")
        apply_sql(candidate, "DROP TRIGGER cut")
        if rev == 4:
            # There was no new DDL before the failed selection transaction.
            # Verify the old pair on an independent copy of the interrupted slot.
            with Book(previous, copy("cut-restart", candidate)) as b:
                replay(b)
        else:
            Book(previous, candidate, refuse="UNSUPPORTED_VERSION")
        with Book(program, candidate, upgrade=pins[rev-1]) as b:
            require((b.info["revision"], b.info["sdk"]) == (rev, "go/preview.2"), "upgrade target")
            replay(b)
        switched = state(candidate)
        require(all(switched[k] == before[k] for k in ("records", "windows", "receipts", "catalog"))
                and switched["contracts"] == partial["contracts"] and len(switched["releases"]) == 2
                and all(row[1:] == (pins[rev], rev) for row in switched["releases"]), "upgrade consistency")
        Book(previous, candidate, upgrade=pins[rev], refuse="UNSUPPORTED_VERSION")
        Book(previous, candidate, refuse="UNSUPPORTED_VERSION")
        with snapshot(candidate) as cx:
            require(cx.execute("SELECT DISTINCT revision FROM module_configs").fetchall() == [(rev,)], "selection")
            require(cx.execute("SELECT body_bytes FROM notebook_entries WHERE item='archive' "
                               "ORDER BY revision").fetchall() == [(6,), (1024,), (6,)], "upgraded values")
            lookup = indexed_lookup(cx, rev)
        steps.append(dict(revision=rev, program=pins[rev], migration=checksum, lookup=lookup, receipts=4,
                          atomic_selection_cut=True, resumed=True, old_binary_refused=True,
                          old_usable_after_cut=rev == 4))
        path = candidate

    with Book(current, path) as b:
        replay(b)
        trimmed = b.write(dict(record_id="archive", keep=1), "notes.trim")
        require(trimmed["value"] == {"deleted": "2"}, "retention")
        replay(b)
    after = state(path)
    require(after["records"] == [("archive", 3, "LATEST"), ("keep", 1, "NOTE中")] and
            after["catalog"] == before["catalog"] and before["windows"] == after["windows"] and
            set(before["receipts"]) < set(after["receipts"]) and len(after["receipts"]) == 5, "trim scope")
    with snapshot(path) as cx:
        sizes = cx.execute("SELECT body_bytes FROM notebook_entries ORDER BY item").fetchall()
        require(sizes == [(6,), (7,)], "indexed migration")

    rollbacks = []
    for rev, saved, original_hash, prior in reversed(copies):
        restored = copy("rollback-" + str(rev), saved)
        with Book(versions[rev], restored) as b:
            require(b.info["revision"] == rev, "rollback application")
            replay(b)
        rollback = state(restored)
        require(all(prior[k] == rollback[k] for k in set(prior) - {"epoch"}) and
                rollback["epoch"] != prior["epoch"] and digest(saved) == original_hash, "rollback pair")
        rollbacks.append(dict(revision=rev, program=pins[rev], preserved_copy_sha256=original_hash, replayed=4))
    return dict(rejected=blocked, before_pin=pins[1], after_pin=pins[4], upgrades=steps, rollbacks=rollbacks,
                migrated_bytes=[6, 7], deleted=2, original_receipts=4, retained_receipts=5,
                replay_after_trim=len(commands), retry_window_ms=3600000, catalog_unchanged=True)


def isolation(root, binary):
    a, b = [root / k / "book.db" for k in ("one", "two")]
    first = entry("same", "left")
    with Book(binary, b, create=True) as right:
        other = right.write(entry("same", "right"))
        left = Book(binary, a, create=True)
        try:
            initial = left.write(first)
            require(left.query("same") == initial["value"] != other["value"], "crossed data")
            left.query("same", key=right.keys["NOTEBOOK_EDITOR"], deny="UNAUTHENTICATED")
            right.query("same", key=left.keys["NOTEBOOK_EDITOR"], deny="UNAUTHENTICATED")
            require(first["record_id"] == "same" and
                    initial["operation_id"][:32] != other["operation_id"][:32], "shared window")
        finally:
            left.stop(crash=True)
        newer = right.write(entry("same", "survived", 1))
        with Book(binary, a) as restarted:
            require(restarted.send("invoke", PUT, first, initial["operation_id"]) == initial and
                    restarted.query("same") == initial["value"], "lost after interruption")
            restarted.query("same", key=left.keys["NOTEBOOK_EDITOR"], deny="UNAUTHENTICATED")
            require(right.query("same") == newer["value"], "surviving process changed")
        require(right.send("result", PUT, target("same"), other["operation_id"]) == other, "lost peer receipt")
    x, y = state(a), state(b)
    require(x["epoch"] != y["epoch"] and x["windows"] != y["windows"] and x["releases"] == y["releases"]
            and x["records"] == [("same", 1, "LEFT")] and y["records"] == [("same", 1, "RIGHT"), ("same", 2, "SURVIVED")]
            and len(x["receipts"]) == 1 and len(y["receipts"]) == 2, "isolated final state")
    return dict(processes=2, separate_windows=True, credentials_rejected=3, independent_epochs=True,
                confirmed_replay=True, interrupted_revisions=[1], peer_revisions=[1, 2])


def browser_trial(root, binary, browser, *, source=ROOT):
    root.mkdir(mode=0o700)
    # The shared A08 builder prints the generated pin before the inventory.
    output = subprocess.check_output(["node", "web/notebook.mjs", "fixtures", root], cwd=source, timeout=60)
    fixtures = json.loads(output.splitlines()[-1])
    db = root / "app" / "book.db"
    runtime = fixtures["runtime"]

    def options(name, expected):
        p = fixtures[name]
        return dict(Runtime=runtime["release"], RuntimePath=runtime["path"], Plugin=p["release"],
                    PluginPath=p["path"], Expected=expected)

    def selection():
        with snapshot(db) as cx:
            rows = cx.execute("SELECT selected_release,revision FROM plugin_activations").fetchall()
            require(len(rows) == 1, "editor inventory")
            return rows[0]

    clients = []
    previous = None
    for index, name in enumerate(("editor", "next")):
        with Book(binary, db, create=index == 0, web=options(name, index)) as app:
            grant = app.send("session")
            viewer = app.send("session", reader=True)
            if not index:
                peer_db = root / "peer" / "book.db"
                with Book(binary, peer_db, create=True, web=options(name, 0)) as peer:
                    second = peer.send("session")
                    require(peer.info["url"] != app.info["url"], "shared listener")
                    app.http(second, "ui/manifest", status=401)
                    peer.http(grant, "ui/manifest", status=401)
                    peer.http(second, "ui/manifest")
                    peer.write(entry("shared", "only peer"))
                require(state(peer_db)["records"] == [("shared", 1, "ONLY PEER")], "peer data")
            rev = index * 2
            before, after = "CLI " + str(index), "REACT " + str(index)
            if previous is not None:
                old, sent, result = previous
                app.http(old, "ui/manifest", status=401)
                require(app.send("result", PUT, target("shared"), sent["operation_id"]) == result,
                        "plugin replacement lost receipt")
                require(app.http(grant, COMMAND, sent, 409)["error"]["code"] == "STALE_PLAN",
                        "stale UI bindings")
            manifest = app.http(grant, "ui/manifest")
            active = manifest["plugins"]
            require(len(active) == 1 and active[0]["release"] == fixtures[name]["release"], "unexpected editor")
            start = app.write(entry("shared", before, rev))
            receipt = app.http(grant, COMMAND + "/operations/" + start["operation_id"])
            require(receipt["result"] == start["value"] == app.query("shared", reader=True),
                    "CLI and browser differ")
            args = dict(url=app.info["url"], token=grant["token"], revision=rev+1, before=before, after=after,
                        upgraded=index == 1)
            obs = json.loads(subprocess.check_output(["node", "web/notebook.mjs", "client", browser],
                                                    input=json.dumps(args).encode(), cwd=source, timeout=60))
            sent, reply = obs["sent"], obs["received"]
            op = sent["operation_id"]
            result = app.send("result", PUT, target("shared"), op)
            require(app.query("shared") == result["value"] == reply["result"] == record("shared", after, rev+2)
                    and reply["status"] == "succeeded" and reply["operation_id"] == op and
                    app.send("invoke", PUT, sent["input"], op) == result, "React to CLI handoff")
            app.send("invoke", PUT, sent["input"], op, reader=True, deny="FORBIDDEN")
            require(app.http(viewer, COMMAND, sent, 403)["error"]["code"] == "FORBIDDEN", "reader could replay")
            app.send("revoke", data={"session_id": viewer["session_id"]})
            app.http(viewer, COMMAND + "/operations/" + op, status=401)
            previous = grant, sent, result
            clients.append(dict(chromium=obs["chromium"], cli=rev+1, react=rev+2, binding=sent["expected_bindings"],
                                received_by_cli=True, equal_receipt=True, reader="FORBIDDEN", revoked_status=401))
        require(selection() == (fixtures[name]["release"], index+1), "selection pin")
        if not index:
            Book(binary, db, web=options("invalid", 1), refuse="UNSUPPORTED_VERSION")
            Book(binary, db, web=options("next", 0), refuse="CONFLICT")
            Book(binary, db, web=options("editor", 0), refuse="CONFLICT")
            for corruption, sql in {
                "missing": "DELETE FROM extension_bindings WHERE extension_id='workspace.editor'",
                "drift": "UPDATE extension_bindings SET revision=7 WHERE extension_id='workspace.editor'",
            }.items():
                copy = root / corruption / "book.db"
                copy.parent.mkdir(mode=0o700)
                shutil.copyfile(db, copy)
                shutil.copytree(str(db) + ".web", str(copy) + ".web")
                apply_sql(copy, sql)
                Book(binary, copy, web=options("next", 1), refuse="UNSUPPORTED_VERSION")
                with snapshot(copy) as cx:
                    require(cx.execute("SELECT selected_release,revision FROM plugin_activations").fetchall() ==
                            [(fixtures["editor"]["release"], 1)] and
                            cx.execute("SELECT count(*) FROM plugin_releases").fetchone()[0] == 1,
                            "invalid prior binding was replaced")
            require(selection() == (fixtures[name]["release"], 1), "failed change altered selected editor")
            with snapshot(db) as cx:
                require(cx.execute("SELECT count(*) FROM plugin_releases").fetchone()[0] == 1,
                        "incompatible publication")
    # Reload immutable installed artifacts, with neither source directory supplied.
    cfg = options("next", 2)
    with Book(binary, db, web=dict(cfg, PluginPath="", RuntimePath="")) as app:
        require(app.query("shared") == record("shared", "REACT 1", 4), "restart")
        app.http(previous[0], "ui/manifest", status=401)
    final = state(db)
    require(len(final["records"]) == len(final["receipts"]) == 4 and
            selection() == (fixtures["next"]["release"], 2), "cross-client duplication or CAS")
    return dict(artifacts={name: v["release"] for name, v in fixtures.items()}, clients=clients, restart=True,
                versions=["1.0.0", "1.1.0"], rejected_react="18.3.1", unchanged_selection=True,
                binding_conflict=True, denied_peer_sessions=2, refused_bindings=["missing", "drift"],
                writes=4, receipts=4)


def process_sample(book):
    proc = Path("/proc") / str(book.proc.pid)
    status = dict(line.split(":", 1) for line in (proc / "status").read_text().splitlines())
    ticks = (proc / "stat").read_text().rsplit(")", 1)[1].split()
    io = dict(line.split(": ") for line in (proc / "io").read_text().splitlines())
    files = [p.name for p in book.db.parent.iterdir()]
    allowed = {"book.db", "book.db-wal", "book.db-shm", "book.db.lock"}
    require(set(files) <= allowed, "unrequested file")
    fds = [os.readlink(p) for p in (proc / "fd").iterdir()]
    return dict(cpu_ticks=sum(int(ticks[n]) for n in (11, 12)), files=sorted(files),
                read_bytes=int(io["read_bytes"]), write_bytes=int(io["write_bytes"]),
                sockets=sum(fd.startswith("socket:") for fd in fds), handles=len(fds),
                sqlite_handles=sum(Path(fd).name in allowed for fd in fds),
                rss_kib=int(status["VmRSS"].split()[0]), threads=int(status["Threads"]))


def idle_facts(samples, hz):
    require(len(samples) == 11 and 0 < hz <= 10000, "sampling clock")
    first, last = samples[0], samples[-1]
    cpu = 1000 * (last["cpu_ticks"] - first["cpu_ticks"]) / hz
    require(0 <= cpu <= 150 and all(
        0 < r["sqlite_handles"] <= r["handles"] <= 24 and r["sockets"] == 0 and 0 < r["threads"] <= 32
        and 0 < r["rss_kib"] <= 40 * 1024 and r["write_bytes"] == first["write_bytes"]
        and r["files"] == first["files"] and r["sqlite_handles"] == first["sqlite_handles"]
        for r in samples), "idle budgets")
    require(all(a[k] <= b[k] for a, b in zip(samples, samples[1:]) for k in ("cpu_ticks", "read_bytes")),
            "counter reset")
    return dict(count=len(samples), cpu_ms=cpu, files=first["files"], sockets=0,
                read_bytes=last["read_bytes"] - first["read_bytes"], write_bytes=0,
                database_handles=first["sqlite_handles"],
                peaks={k: max(v[k] for v in samples) for k in ("rss_kib", "handles", "threads")})


def idle(root, binaries, observations):
    for number, name in enumerate(("headless", "web", "web", "headless", "headless", "web")):
        db = root / str(number) / "book.db"
        with Book(binaries[name], db, create=True, idle_report=True) as b:
            require(not b.info.get("url") and 0 < b.info["goroutines"] <= 14, "idle workers")
            start = time.monotonic()
            samples = [process_sample(b)]
            row = dict(profile=name, goroutines_at_ready=b.info["goroutines"],
                       hz=os.sysconf("SC_CLK_TCK"), samples=samples)
            observations.append(row)
            for i in range(1, 11):
                time.sleep(max(0, start + i * .5 - time.monotonic()))
                samples.append(process_sample(b))
            elapsed = time.monotonic() - start
            row["seconds"] = elapsed
            require(5 <= elapsed < 6, "idle duration")
            row.update(idle_facts(samples, row["hz"]))
            # The process stays alive until EOF. Observe it just before
            # shutdown, without sending a command during the idle window.
            b.proc.stdin.close()
            eof = b.receive()
            row["goroutines_at_eof"] = eof["goroutines"]
            require(eof == {"goroutines": 2}, "unexpected persistent worker")
    require(len({row["database_handles"] for row in observations}) ==
            len({row["goroutines_at_eof"] for row in observations}) == 1, "optional resource overhead")


def inspect_load(root):
    load = root / "load/book.db"
    with snapshot(load) as cx:
        receipts = cx.execute("""SELECT r.command_id,r.operation_id,r.target_scope_json,r.result_json
            FROM fons_command_receipts r JOIN fons_idempotency_windows w USING (app_id,command_id,window_epoch)
            WHERE r.app_id='notebook' AND r.idempotency_scope='deployment:go' AND r.outcome='succeeded'
            AND r.contract_version='1.0.0' AND r.result_contract=r.command_id||'@1.0.0'
            AND w.retry_window_ms=3600000 AND r.retain_until-r.issued_at=w.retry_window_ms""").fetchall()
        rows = cx.execute("SELECT item,revision,body,operation_id FROM notebook_entries").fetchall()
        require(len(rows) == 5904 and len(receipts) == 1872 ==
                cx.execute("SELECT count(*) FROM fons_command_receipts").fetchone()[0], "owner and receipt counts")
        # Check target groups independently of recorded results and owner rows.
        pending = {(f"{mode}-{n}-{i}",) for mode in ("single", "burst", "mixed")
                   for n in range(3) for i in range(0, 192, 4 if mode == "mixed" else 1)}
        pending.update(tuple(f"batch-{n}-{i}-{j}" for j in range(8)) for n in range(3) for i in range(192))
        expected = set()
        for command, op, raw_scope, value in receipts:
            scope = json.loads(raw_scope)
            ids = (scope["record_id"],) if command == PUT else tuple(scope["ids"])
            require(ids in pending and ((command == PUT and len(ids) == 1 and scope == target(ids[0])) or
                    (command == "notes.batch" and len(ids) == 8 and scope == dict(ids=list(ids)))), "load target")
            pending.remove(ids)
            values = [json.loads(value)] if command == PUT else json.loads(value)
            require(values == [record(k, "X"*1024, 1) for k in ids], "load result")
            expected.update((k, 1, "X"*1024, op) for k in ids)
        require(not pending and set(rows) == expected, "owner/receipt mismatch")
    return dict(rows=5904, receipts=1872, reads=432, errors=0, reconciled=True)


def inspect_effects(root):
    facts = inspect_load(root)
    # Offline SQL returns item/revision order, while the command returns input order.
    batch = [("absent", 1, "PRIOR"), ("absent", 2, "TWO"), ("fresh", 1, "ONE"), ("last <&>三", 1, "THREE")]
    expected = {"access": (1, 1), "batch": (len(batch), 2), "left": (1, 1), "right": (1, 1), "pressure": (33, 33)}
    for folder, counts in expected.items():
        result = state(root / folder / "book.db")
        require((len(result["records"]), len(result["receipts"])) == counts, "final state " + folder)
        if folder == "batch":
            require(result["records"] == batch, "retry did not commit all rows")
        if folder == "access":
            require(result["records"] == [("private", 1, "CONFIDENTIAL")], "late or forbidden mutation")
    return dict(facts, fixture_counts={name: list(v) for name, v in expected.items()})


def workload(root):
    rows = json.loads((root / "load.json").read_bytes())
    return dict(groups=summary(rows), source_sha256=digest(root / "load.json"), final=inspect_effects(root))


def summary(rows):
    groups = {}
    for mode, clients, (requests, reads, writes, committed) in [
            ("single", 1, (192, 0, 192, 192)), ("batch", 8, (192, 0, 192, 1536)),
            ("mixed", 8, (192, 144, 48, 48)), ("burst", 32, (192, 0, 192, 192))]:
        rounds = [r for r in rows if r["mode"] == mode]
        require([r["round"] for r in rounds] == [0, 1, 2], "rounds")
        stats = []
        for r in rounds:
            lat = r["latencies_ns"]
            rate = requests * 1e9 / r["elapsed_ns"]
            require(len(lat) == requests and sorted(lat) == lat and 0 < lat[0] <= lat[-1] <= r["elapsed_ns"] and
                    r["clients"] == clients and (r["reads"], r["writes"], r["rows"]) == (reads, writes, committed),
                    "workload dimensions")
            require(rate >= 30 and lat[190] < 2_000_000_000, "consumer latency")
            stats.append(dict(elapsed_ns=r["elapsed_ns"], calls_s=rate, p50_ms=lat[95]/1e6, p95_ms=lat[182]/1e6,
                              p99_ms=lat[190]/1e6, max_ms=lat[-1]/1e6))
        rates = [s["calls_s"] for s in stats]
        groups[mode] = dict(clients=clients, reads=reads, written_ops=writes, rows=committed, rounds=stats,
                            rate_cv_percent=statistics.pstdev(rates)*100/statistics.mean(rates))
    require(len(rows) == 12, "unexpected load cases")
    return groups
