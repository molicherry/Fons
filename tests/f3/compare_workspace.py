"""Compare identical Linux amd64 HTTP loads on both sides of the F3 changes."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import runpy
import shutil
import subprocess
import tarfile
import tempfile


ROOT = Path(__file__).resolve().parents[2]
BASE = "3c13bccdaf9a6fa00e0d6ad626894e5a69ee24fa"
ORDER = ("previous", "candidate", "candidate", "previous")
PROBE = ROOT / "tests/f3/testdata/phaseprobe.go"
validate_samples = runpy.run_path(str(ROOT / "tests/f3/review_diagnostics.py"))["http_samples"]


def check(ok, problem):
    if not ok:
        raise ValueError(problem)


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def overlay(source, path):
    files = {str(source / "internal/phaseprobe/probe.go"): str(PROBE)}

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
    patch("workspace/records.go", [
        ("key := sha256.Sum256([]byte(op))", "key:=sha256.Sum256([]byte(op));ctx,stopTiming:=phaseprobe.Command(ctx,key);defer stopTiming()"),
        (lock, "waited:=time.Now();"+lock),
        (acquired, 'phaseprobe.Observe(c,"operation",waited);'+acquired),
    ])
    enter = "func (l limit) enter(ctx context.Context) (func(), error) {"
    limits = [(enter, enter+'defer phaseprobe.Observe(ctx,"admission",time.Now())')]
    if keyed:
        admission = "if !read && d.writes != nil {"
        release = "defer func() { <-d.writes }()"
        limits.extend([
            (admission, admission+"waited:=time.Now()"),
            (release, 'phaseprobe.Observe(c,"publish_wait",waited);'+release),
        ])
    patch("core/domain.go", limits)
    verify = "func (s *Store) Verify(ctx context.Context) error {"
    patch("storage/postgres/store.go", [
        (verify, verify+'defer phaseprobe.Observe(ctx,"verify",time.Now())'),
    ])
    cache = "func (h *Host) cacheCommit(ctx context.Context, d *core.Domain, raw json.RawMessage) {"
    patch("workspace/cache.go", [
        (cache, cache+'defer phaseprobe.Observe(ctx,"cache",time.Now())'),
    ])
    call = "return row{t, t.raw.QueryRowContext(c, stmt, args...), nil}"
    begin = "raw, err := s.db.BeginTx(ctx, opts)"
    commit = "if err = raw.Commit();"
    patch("storage/postgres/transaction.go", [
        (begin, 'began:=time.Now();'+begin+';phaseprobe.Observe(ctx,"begin",began)'),
        (commit, 'if !read{defer phaseprobe.Observe(ctx,"commit",time.Now())};'+commit),
        (call, '''switch {
 case strings.Contains(q,"SET last_sequence=last_sequence+1"):
  defer phaseprobe.Observe(c,"sequence",time.Now())
 case strings.Contains(q,"SELECT issued_at,window_epoch,contract_version"):
  defer phaseprobe.Observe(c,"receipt",time.Now())
 case strings.Contains(q,"JOIN outbox_events e ON")||strings.Contains(q,"JOIN LATERAL"):
  defer phaseprobe.Observe(c,"delivery",time.Now())
 }
 '''+call),
    ])
    begin_level = "for _, n := range b.Concurrency {"
    patch("workspace/endurance_load_test.go", [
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
    patch("workspace/endurance_test.go", [
        ("beganDrain := time.Now()", 'phaseprobe.Start("drain");beganDrain := time.Now()'),
        (active, 's.result["phases"]=phaseprobe.Finish();s.assertCounts(total,total,0)\n'),
        (offline, 's.result["effects"]=total\n'),
        ('s.result["passed"] = true', 's.result["diagnostic_complete"]=true;s.save()'),
    ])
    dest = path / "overlay.json"
    dest.write_text(json.dumps({"Replace": files}))
    return dest

def run(source, out, driver):
    out.mkdir()
    env = {k: v for k, v in os.environ.items() if not k.startswith("FONS_") or
           k in ("FONS_TEST_PG", "FONS_TEST_REDIS_SERVER")}
    env.update(GOMAXPROCS="4", GOTOOLCHAIN="local", FONS_F2_ACCEPT="1", FONS_WEB_BUILDS="1",
               FONS_F3_REPORT=str(out), FONS_F3_LIFECYCLE="1")
    subprocess.run(["go", "test", "-count=1", "-vet=off", "-overlay=" + str(overlay(source, out)),
                    "-tags", "fons_web,fons_data,fons_recovery", "-timeout=12m",
                    "-run", "^TestNativeLifecycle$/^" + driver + "$", "./internal/workspace"],
                   env=env, cwd=source, check=True)
    report = json.loads((out / f"lifecycle-{driver}.json").read_bytes())
    check(report["diagnostic_complete"] and report["effects"] == 12016 and
          report["shutdown"]["workers"] == 0, "incomplete diagnostic")
    validate_samples(report, (source / "internal/workspace/operation_locks.go").exists())
    return {k: report[k] for k in ("profile", "seed", "load", "phases", "effects", "shutdown",
                                   "started_at", "rejected_bytes")}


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


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=Path, required=True)
    out = parser.parse_args().out.resolve()
    check(platform.system() == "Linux" and platform.machine() == "x86_64" and
          not out.exists() and not out.is_relative_to(ROOT), "use Linux amd64 and a new external file")
    current = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True, cwd=ROOT).strip()
    builds = {"previous": BASE, "candidate": current}
    pins = json.loads((ROOT / "docs/evidence/f3/amd64-20261224/linux/f2.json").read_bytes())["artifacts"]
    check(set(pins) == {"web", "examples/web/editor", "examples/web/inspector"}, "Web projects")
    report = dict(schema="fons.paired-http/v1", builds=builds, artifacts=pins,
                  budget_sha256=digest(ROOT / "tests/f3/budget.json"), runs=[])
    with tempfile.TemporaryDirectory(prefix="fons-http-") as tmp:
        tmp = Path(tmp)
        for build, commit in builds.items():
            tree = tmp / build
            archive(tree, commit)
            for name, pin in pins.items():
                dist = ROOT / name / "dist"
                check(json.loads((dist / "pin.json").read_bytes())["release"] == pin, "Web pin")
                shutil.copytree(dist, tree / name / "dist")
        for driver in ("postgres", "sqlite"):
            for build in (ORDER if driver == "postgres" else ORDER[2:] + ORDER[:2]):
                number = len(report["runs"]) + 1
                print(number, driver, build, flush=True)
                sample = run(tmp / build, tmp / str(number), driver)
                report["runs"].append(dict(build=build, **sample))
    with out.open("x") as file:
        json.dump(report, file, indent=2)
        file.write("\n")


if __name__ == "__main__":
    main()
