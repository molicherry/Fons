"""Compare identical Linux amd64 HTTP loads on both sides of the F3 changes."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import runpy
import shutil
import subprocess
import tarfile
import tempfile


ROOT = Path(__file__).resolve().parents[2]
BASE = "3c13bccdaf9a6fa00e0d6ad626894e5a69ee24fa"
ORDER = ("previous", "candidate", "candidate", "previous")
PROBE = ROOT / "tests/f3/testdata/phaseprobe.go"
REVIEW = runpy.run_path(str(ROOT / "tests/f3/review_diagnostics.py"))
EXTENDED = {1: 3, 8: 24, 32: 24}


def check(ok, problem):
    if not ok:
        raise ValueError(problem)


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def commit_limit(revision):
    # Read the measured revision, independent of the reviewer's checkout.
    check(re.fullmatch("[0-9a-f]{40}", revision), "timing revision")
    files = subprocess.check_output(
        ["git", "ls-tree", "--name-only", revision, "--", "internal/core/write_group.go",
         "internal/storage/postgres/commit_pressure.go"], text=True, cwd=ROOT).splitlines()
    if "internal/core/write_group.go" not in files:
        return 1
    return 6 if "internal/storage/postgres/commit_pressure.go" in files else 4


def overlay(source, path, longer=False, projections=False, clock=False, device=None):
    probe = source / "internal/phaseprobe/probe.go"
    files = {str(probe): str(PROBE)}
    grouped = (source / "internal/core/write_group.go").is_file()
    retained = (source / "internal/workspace/window_probe.go").is_file()
    if grouped or retained:
        files[str(probe.with_name("groups.go"))] = str(PROBE.with_name("groups.go"))
    if clock or grouped:
        extra = path / "timed.go"
        body = PROBE.read_text()
    if grouped:
        marker = "row := current.rows[name]"
        check(body.count(marker) == 1, marker)
        body = body.replace(marker, "shareStage(ctx,name,elapsed);" + marker)
    if clock:
        for marker, hook in [
            ("now := time.Now()", "openClock(name);"),
            ("row := current.rows[name]", "observeClock(current.name, name, began, elapsed);"),
            ("current = nil", "closeClock();"),
        ]:
            check(body.count(marker) == 1, marker)
            body = body.replace(marker, hook + marker)
        if device:
            marker = "type sample struct {"
            check(body.count(marker) == 1, marker)
            body = body.replace(marker, marker + "\n publication")
            files[str(probe.with_name("order.go"))] = str(PROBE.with_name("order.go"))
        files[str(probe.with_name("wake.go"))] = str(PROBE.with_name("wake.go"))
    if clock or grouped:
        extra.write_text(body)
        files[str(probe)] = str(extra)

    def patch(name, substitutions):
        original = source / "internal" / name
        body = original.read_text()
        body = body.replace("import (", 'import (\n "fons.dev/fons/internal/phaseprobe"', 1)
        for before, after in substitutions:
            check(body.count(before) == 1, (name, before))
            body = body.replace(before, after)
        out = path / name.replace("/", "-")
        out.write_text(body)
        files[str(original)] = str(out)

    # Measure the real call, including the operation guard, separately from SQL.
    keyed = (source / "internal/workspace/operation_locks.go").exists()
    lock = "if e := h.locks.acquire(c, key);" if keyed else "if e := lock.Lock(c);"
    acquired = "defer h.locks.release(key)" if keyed else "defer lock.Unlock()"
    publication = []
    if device:
        inserted = 'if w, ok := tx.(interface{ ReceiptWritten() }); ok {'
        publication.append((inserted, "phaseprobe.Inserted(ctx);" + inserted))
        allocated = "e = Event{Message: v,"
        patch("modules/events/stream.go", [
            (allocated, "phaseprobe.Allocated(c);" + allocated),
        ])
    patch("workspace/records.go", publication + [
        ("key := sha256.Sum256([]byte(op))", "key:=sha256.Sum256([]byte(op));ctx,stopTiming:=phaseprobe.Command(ctx,key);defer stopTiming()"),
        (lock, "waited:=time.Now();"+lock),
        (acquired, 'phaseprobe.Observe(c,"operation",waited);'+acquired),
    ])
    enter = "func (l limit) enter(ctx context.Context) (func(), error) {"
    limits = [(enter, enter+'defer phaseprobe.Observe(ctx,"admission",time.Now())')]
    if grouped:
        # Measure waiting until selection, including for followers. A member
        # returning from enter() may already have waited through COMMIT.
        held = """
        for range group { phaseprobe.Observe(context.Background(),"publisher",selected) }
        """ if clock else ""
        patch("core/write_group.go", [
            ("type groupWrite struct {", "type groupWrite struct { arrived time.Time;"),
            ("w := &groupWrite{", "w := &groupWrite{arrived:time.Now(),"),
            ("first := group[0]", """
             calls:=make([]context.Context,len(group))
             for i,w:=range group {
                 calls[i]=w.Context
                 phaseprobe.Observe(w.Context,"publish_wait",w.arrived)
             }
             """ + ("selected:=time.Now();" if clock else "") + "first := group[0]"),
            ("for i, w := range group {\n\t\t\tdelete(q.active, w.key)",
             held + "for i, w := range group { delete(q.active, w.key)"),
            ("context.WithDeadline(context.Background(), end)",
             "context.WithDeadline(phaseprobe.Share(context.Background(),calls),end)"),
        ])
        query = "err := s.db.QueryRowContext(c,"
        missing = "if errors.Is(err, sql.ErrNoRows) {"
        patch("storage/postgres/operation_read.go", [
            (query, "began:=time.Now();" + query),
            (missing, 'phaseprobe.Observe(c,"receipt",began);' + missing),
        ])
    elif keyed:
        admission = "if !read && d.writes != nil {"
        release = "defer func() { <-d.writes }()"
        limits.extend([
            (admission, admission+"waited:=time.Now()"),
            (release, 'phaseprobe.Observe(c,"publish_wait",waited);'+release),
        ])
        if clock:
            # Time the permit until release. This interval includes writes,
            # driver waits and commit replies and can overlap other fields.
            limits.append((release, 'held:=time.Now();defer func(){<-d.writes;'
                           'phaseprobe.Observe(context.Background(),"publisher",held)}()'))
    patch("core/domain.go", limits)
    verify = "func (s *Store) Verify(ctx context.Context) error {"
    patch("storage/postgres/store.go", [
        (verify, verify+'defer phaseprobe.Observe(ctx,"verify",time.Now())'),
    ])
    cache = "func (h *Host) cacheCommit(ctx context.Context, d *core.Domain, raw json.RawMessage) {"
    # The extra cache probes use an independent context. They measure each
    # EVAL result and each real loader without adding fields to client ranks.
    refresh = [(cache, cache+'defer phaseprobe.Observe(ctx,"cache",time.Now())')]
    if projections:
        fill = "func(load context.Context, key string) (redis.Entry, error) {"
        refresh.append((fill, fill+'defer phaseprobe.Observe(context.Background(),"cache_fill",time.Now())'))
        evaluate = "result, e := c.c.Eval(ctx, updateCache, []string{c.key}, key, body, ttl, token, expected).Text()"
        patch("storage/redis/cache.go", [
            (evaluate, "started:=time.Now();"+evaluate+"""
                kind:="error"
                if e==nil {kind=result}
                phaseprobe.Observe(context.Background(),"redis_"+kind,started)
            """),
        ])
    skip = "if !fill && current.Revision == 1 {"
    if clock and skip in (source / "internal/workspace/cache.go").read_text():
        refresh.append((skip, skip+'phaseprobe.Observe(context.Background(),"skip_first",time.Now())'))
    patch("workspace/cache.go", refresh)
    context = "t.statementContext(c)" if grouped else "c"
    call = "return row{t, t.raw.QueryRowContext(" + context + ", stmt, args...), nil}"
    begin = "raw, err := s.db.BeginTx(ctx, opts)"
    commit = "var started commitTime" if grouped else "if err = raw.Commit();"
    confirm = 'defer phaseprobe.Observe(ctx,"commit",time.Now())'
    if device and grouped:
        confirm = ('phaseprobe.Each(ctx,phaseprobe.BeforeCommit);'
                   'defer phaseprobe.Each(ctx,phaseprobe.Committed);' + confirm)
    elif device:
        confirm = 'phaseprobe.BeforeCommit(ctx);defer phaseprobe.Committed(ctx);' + confirm
    # Keep all probes outside the sample used for the scheduling decision.
    records = []
    if grouped:
        sample = "s.sampleCommit(started)"
        records.append((sample, sample + ";phaseprobe.Record(ctx,tx.receipts,started)"))
    elif retained:
        after = "if tx.receipt && s.receipts.Load() < seedThreshold {"
        records.append((after, "if tx.receipt{phaseprobe.Record(ctx,1,started)};" + after))
    start = "started:=time.Now();" if retained and not grouped else ""
    patch("storage/postgres/transaction.go", records + [
        (begin, 'began:=time.Now();'+begin+';phaseprobe.Observe(ctx,"begin",began)'),
        (commit, 'if !read{'+confirm+'};'+start+commit),
        (call, '''switch {
 case strings.Contains(q,"SET last_sequence=last_sequence+1"):
  defer phaseprobe.Observe(c,"sequence",time.Now())
 case strings.Contains(q,"SELECT issued_at,window_epoch,contract_version") || strings.Contains(q,"SELECT 1 FROM fons_command_receipts r"):
  defer phaseprobe.Observe(c,"receipt",time.Now())
 case strings.Contains(q,"JOIN outbox_events e ON")||strings.Contains(q,"JOIN LATERAL"):
  defer phaseprobe.Observe(c,"delivery",time.Now())
 }
 '''+call),
    ])
    begin_level = "for _, n := range b.Concurrency {"
    repetitions = []
    if clock:
        repetitions.append(('w.result["violation"] = result',
                            'if bad==0{w.result["phases"]=phaseprobe.Finish()};w.result["violation"]=result'))
    if longer:
        repetitions.append(("for r := 1; r <= b.Repeat; r++ {",
                            "repetitions:=b.Repeat;if n==8||n==32{repetitions=24};for r:=1;r<=repetitions;r++{"))
    patch("workspace/endurance_load_test.go", repetitions + [
        ('"context"', '"context"\n "crypto/sha256"'),
        ("op := w.window + core.Identity()", "op:=w.window+core.Identity();phaseprobe.Link(ctx,sha256.Sum256([]byte(op)))"),
        ("began := w.clock.now()", "trace:=phaseprobe.Client(t.Context());began:=w.clock.now()"),
        ("w.write(t.Context(), id, text)", "w.write(trace,id,text)"),
        ("delays[i] = w.clock.elapsed(began).Microseconds()",
         "delays[i]=w.clock.elapsed(began).Microseconds();phaseprobe.Complete(trace,prefix,delays[i])"),
        ("count := b.Initial", 'phaseprobe.Start("seed");count := b.Initial'),
        (begin_level, begin_level+'phaseprobe.Start(fmt.Sprintf("c%d",n))'),
    ])
    # Stop only this diagnostic after the initial drain. Keep the native HTTP
    # client, all row counts, the final ACK, the real workers and clean shutdown.
    lifecycle = (source / "internal/workspace/endurance_test.go").read_text()
    active = lifecycle[lifecycle.index("ids := s.traffic()"):lifecycle.index("start := time.Now()")]
    offline = lifecycle[lifecycle.index("// Check the release inventory"):lifecycle.index('s.result["finished_at"]')]
    interruption = []
    if clock:
        # Drain is measured after all clients have finished. A timeout
        # still fails the test, but the load timings must survive it.
        timeout = 's.t.Fatal("drain timed out", meta, stream)'
        interruption.append((timeout, """
         s.result["incomplete_drain"]=args{
           "expected":events, "acknowledged":stream["acknowledged_sequence"],
           "last":stream["last_sequence"], "effects":meta["event_effects"],
           "worker_errors":meta["worker_errors"], "failed":stream["failed"],
         }
         s.result["phases"]=phaseprobe.Finish()
         s.save()
         """ + timeout))
    patch("workspace/endurance_test.go", interruption + [
        ("beganDrain := time.Now()", 'phaseprobe.Start("drain");beganDrain := time.Now()'),
        (active, 's.result["phases"]=phaseprobe.Finish();s.assertCounts(total,total,0)\n'),
        (offline, 's.result["effects"]=total\n'),
        ('s.result["passed"] = true', 's.result["diagnostic_complete"]=true;s.save()'),
    ])
    dest = path / "overlay.json"
    dest.write_text(json.dumps({"Replace": files}))
    return dest

def compact(report):
    # Preserve all measured rows and the exact command at the worst p99.
    # The unabridged warm and ranked samples are checked before compaction.
    phases = {}
    for name, phase in report["phases"].items():
        item = phases[name] = {k: phase[k] for k in ("seconds", "timings")}
        if name != "drain":
            rows = [report["seed"]] if name == "seed" else [
                r for r in report["load"] if r["concurrency"] == int(name[1:])]
            slowest = max(rows, key=lambda r: r["p99_ms"])["name"]
            item["slowest_p99"] = dict(phase["tails_ms"][slowest]["p99"], batch=slowest)
    report["phases"] = phases


def run(source, out, driver, longer=False, projections=False, clock=False, device=None, *, cpu=False):
    out.mkdir()
    env = {k: v for k, v in os.environ.items() if not k.startswith("FONS_") or
           k in ("FONS_TEST_PG", "FONS_TEST_REDIS_SERVER")}
    env.update(GOMAXPROCS="4", GOTOOLCHAIN="local", FONS_F2_ACCEPT="1", FONS_WEB_BUILDS="1",
               FONS_F3_REPORT=str(out), FONS_F3_LIFECYCLE="1")
    files = overlay(source, out, longer, projections, clock, device)
    cmd = ["go", "test", "-count=1", "-vet=off", "-overlay=" + str(files),
           "-tags", "fons_web,fons_data,fons_recovery", "-timeout=12m",
           "-run", "^TestNativeLifecycle$/^" + driver + "$", "./internal/workspace"]
    if clock:
        observe = runpy.run_path(str(ROOT / "tests/f3/wake.py"))["observe"]
        timing = observe(cmd, source, out, env, device, cpu=cpu)
    else:
        subprocess.run(cmd, env=env, cwd=source, check=True)
    report = json.loads((out / f"lifecycle-{driver}.json").read_bytes())
    check(report["diagnostic_complete"] and report["effects"] == (21424 if longer else 12016) and
          report["shutdown"]["workers"] == 0 and report["rejected_bytes"] == [65536, 1048576] and
          report["seed"]["requests"] == 10000 and all(row["requests"] == 192 for row in report["load"]),
          "incomplete diagnostic")
    REVIEW["http_rates"]([report["seed"], *report["load"]])
    REVIEW["http_samples"](report, (source / "internal/workspace/operation_locks.go").exists(),
                           EXTENDED if longer else None)
    if longer:
        compact(report)
    record = {k: report[k] for k in ("profile", "seed", "load", "phases", "effects", "shutdown",
                                     "started_at", "rejected_bytes")}
    if clock:
        record["clock"] = timing
    return record


def archive(source, commit):
    tar = source.with_suffix(".tar")
    with tar.open("xb") as out:
        subprocess.run(["git", "archive", "--format=tar", commit, "--", "internal", "examples",
                        "go.mod", "go.sum", "sdk", "cmd", "tests", "docs/contracts", "web"],
                       cwd=ROOT, stdout=out, check=True)
    with tarfile.open(tar) as data:
        data.extractall(source, filter="data")
    for name in ("go.mod", "go.sum", "tests/f3/budget.json"):
        check(digest(source / name) == digest(ROOT / name), "input drift " + name)


def interrupted(dest, report, folder, driver, build, code):
    # An interrupted Go process may leave only a partial JSON file. Never
    # copy process logs, command arguments or service configuration.
    failure = dict(number=len(report["runs"]) + 1, profile=driver, build=build, exit=code)
    keep = ("started_at", "rejected_bytes", "seed", "load", "violation", "phases", "shutdown", "incomplete_drain")
    for name in (f"lifecycle-{driver}.json", "failed-clock.json"):
        try:
            data = json.loads((folder / name).read_bytes())
        except (OSError, ValueError):
            continue
        if name == "failed-clock.json":
            failure["clock"] = data
        else:
            failure.update({k: data[k] for k in keep if k in data})
    with dest.open("x") as file:
        json.dump(dict(schema="fons.interrupted-http/v1", completed=False, comparison=report,
                       failure=failure), file, indent=2)
        file.write("\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=Path, required=True)
    group = parser.add_mutually_exclusive_group()
    group.add_argument("--longer", action="store_true",
                       help="extend the 8- and 32-client groups to 24 measured batches")
    group.add_argument("--cache", choices=("concurrent", "display", "first"),
                       help="isolate one cache change in the longer workload")
    group.add_argument("--publication", metavar="DEVICE",
                       help="isolate event publication order and sample Linux block device stats")
    group.add_argument("--recovery", metavar="DEVICE",
                       help="repeat both recovery-baseline builds with event and block device timings")
    group.add_argument("--mainline", metavar="DEVICE",
                       help="measure publisher waits and record COMMITs against the merged Host")
    parser.add_argument("--invert", action="store_true", help="exchange builds in a full device comparison")
    args = parser.parse_args()
    comparison = args.recovery or args.mainline
    check(not args.invert or comparison, "--invert needs --recovery or --mainline")
    trial = bool(args.cache or args.publication)
    longer = bool(args.longer or trial or comparison)
    out = args.out.resolve()
    check(platform.system() == "Linux" and platform.machine() == "x86_64" and
          not out.exists() and not out.is_relative_to(ROOT), "use Linux amd64 and a new external file")
    current = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True, cwd=ROOT).strip()
    prior = REVIEW["MAINLINE"] if args.mainline else REVIEW["RECOVERY"] if args.recovery else BASE
    builds = {"previous": prior, "candidate": current}
    pins = json.loads((ROOT / "docs/evidence/f3/amd64-20261224/linux/f2.json").read_bytes())["artifacts"]
    check(set(pins) == {"web", "examples/web/editor", "examples/web/inspector"}, "Web projects")
    report = dict(schema="fons.paired-http/v1", builds=builds, artifacts=pins,
                  budget_sha256=digest(ROOT / "tests/f3/budget.json"), runs=[])
    if longer:
        report.update(schema="fons.http-repetitions/v1", repetitions={str(k): v for k, v in EXTENDED.items()})
    if args.mainline:
        check(not subprocess.check_output(["git", "status", "--porcelain"], cwd=ROOT), "clean timing checkout")
        report["schema"] = "fons.commit-timings/v1"
    if comparison:
        report["inverted"] = args.invert
    if trial:
        base, change, paths = {
            "concurrent": (REVIEW["PG_TUNING"], REVIEW["PROJECTION"], REVIEW["CONCURRENT_SOURCES"]),
            "display": (REVIEW["PROJECTION"], REVIEW["DISPLAY"], REVIEW["CACHE_SOURCES"]),
            "first": (REVIEW["DISPLAY"], REVIEW["FIRST"], ["internal/workspace/cache.go"]),
            "publication": (REVIEW["FIRST"], REVIEW["PUBLICATION"], REVIEW["PUBLICATION_SOURCES"]),
        }[args.cache or "publication"]
        builds = {"previous": base, "candidate": base}
        report.pop("builds")
        schema = "fons.publication-trial/v1" if args.publication else "fons.cache-trial/v1"
        report.update(schema=schema, baseline=base, candidate_patch={})
    with tempfile.TemporaryDirectory(prefix="fons-http-") as tmp:
        tmp = Path(tmp)
        for build, commit in builds.items():
            tree = tmp / build
            archive(tree, commit)
            if trial and build == "candidate":
                for path in paths:
                    contents = subprocess.check_output(["git", "show", change + ":" + path], cwd=ROOT)
                    check((tree / path).read_bytes() != contents, "unchanged trial control")
                    (tree / path).write_bytes(contents)
                    report["candidate_patch"][path] = digest(tree / path)
            for name, pin in pins.items():
                dist = ROOT / name / "dist"
                check(json.loads((dist / "pin.json").read_bytes())["release"] == pin, "Web pin")
                shutil.copytree(dist, tree / name / "dist")
        for driver in ("postgres", "sqlite"):
            order = ORDER if (driver == "postgres") != args.invert else ORDER[2:] + ORDER[:2]
            for build in order:
                number = len(report["runs"]) + 1
                print(number, driver, build, flush=True)
                folder = tmp / str(number)
                try:
                    sample = run(tmp / build, folder, driver, longer, trial,
                                 bool(args.publication or comparison) or args.cache == "first",
                                 args.publication or comparison, cpu=bool(args.mainline))
                except subprocess.CalledProcessError as error:
                    interrupted(out, report, folder, driver, build, error.returncode)
                    raise
                report["runs"].append(dict(build=build, **sample))
    if args.mainline:
        check(not subprocess.check_output(["git", "status", "--porcelain"], cwd=ROOT) and
              subprocess.check_output(["git", "rev-parse", "HEAD"], text=True, cwd=ROOT).strip() == current,
              "changed timing checkout")
    native = dict(commit=current, budget_sha256=digest(ROOT / "tests/f3/budget.json"))
    if args.mainline:
        native["commit_limit"] = commit_limit(current)
    if longer:
        REVIEW["long_http"](report, native, pins, report.get("baseline"), report.get("candidate_patch"),
                            recovery=bool(args.recovery), mainline=bool(args.mainline), inverted=args.invert)
    else:
        REVIEW["paired_http"](report, native, pins)
    with out.open("x") as file:
        if args.mainline:
            json.dump(report, file, allow_nan=False, separators=(",", ":"))
        else:
            json.dump(report, file, indent=2)
        file.write("\n")


if __name__ == "__main__":
    main()
