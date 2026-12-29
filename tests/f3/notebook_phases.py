"""Localize E02 write queue delays with a diagnostic Go overlay, off the production path."""

import argparse
from bisect import bisect_left
from collections import Counter
import json
from pathlib import Path
import subprocess
import tempfile

from notebook_build import MODULE, ROOT, digest, git, require
from repeat_notebook import ARGS, check_runs, exercise, now, prepare, quantile, validate as validate_repeats
from review_notebook import LATEST, hexadecimal, review, sha

PAIR = ["native", "timed"]
PLAN = [PAIR] + [PAIR, PAIR[::-1]] * 6
EVENTS = ["entry", "queue", "reserved", "owned", "commit", "committed", "return"]
PROBE = "ctx.Value(struct{ NotebookProbe bool }{true}).(interface{ ObservePhase(int) })"
# Only the private copy of the load test passes a probe. No hook, mutable
# global, timing call or context lookup is compiled into a normal consumer.
PATCH = {
    "examples/notebook/load_test.go": [
        ("type sample struct {", """type phases [7]int64
var origin = time.Now()
var trace [12][192]phases
var nextRun int

func (p *phases) ObservePhase(i int) {
    p[i] = time.Since(origin).Nanoseconds()
}

type sample struct {"""),
        ("s := sample{Mode: mode", "idx := nextRun; nextRun++; s := sample{Mode: mode"),
        ("r, err := h.Invoke(ctx, command, op, data)", """probe := &trace[idx][i]
        probe[0] = then.Sub(origin).Nanoseconds()
        timed := context.WithValue(ctx, struct{ NotebookProbe bool }{true}, probe)
        r, err := h.Invoke(timed, command, op, data)"""),
        ("if err != nil || r.Outcome", "probe[6] = probe[0] + s.Latencies[i]; if err != nil || r.Outcome"),
        ("stop(t, h)\n\tif err := os.WriteFile", """stop(t, h)
    if err := os.WriteFile(filepath.Join(dir, "trace.json"), raw(trace), 0600); err != nil { t.Fatal(err) }
    if err := os.WriteFile""")],
    "sdk/host/host.go": [
        ("select {\n\tcase d.write <- struct{}{}:", "probe, _ := " + PROBE + """
    if probe != nil { probe.ObservePhase(1) }
    select {
    case d.write <- struct{}{}:
        if probe != nil { probe.ObservePhase(2) }""")],
    "internal/storage/sqlite/store.go": [
        ("tx := &transaction{conn: conn,", "var probe interface{ ObservePhase(int) }\n"
         "    if !readOnly { probe, _ = " + PROBE + """
        if probe != nil { probe.ObservePhase(3) }
    }
    tx := &transaction{conn: conn,"""),
        ('if _, err = conn.ExecContext(ctx, "COMMIT"); err != nil {\n\t\tif readOnly {',
         """if probe != nil { probe.ObservePhase(4) }
    if _, err = conn.ExecContext(ctx, "COMMIT"); err != nil {
        if readOnly {"""),
        ("committed = true\n\treturn nil", "if probe != nil { probe.ObservePhase(5) }; committed = true; return nil")],
}


def instrument(name, source):
    for before, after in PATCH[name]:
        require(source.count(before) == 1, "ambiguous probe in " + name)
        source = source.replace(before, after)
    return source.encode()


def overlay(root, p, builds):
    # Go forbids overlays on its module cache. Vendor the exact offline inputs.
    p.go("mod", "vendor")
    files, sources = {}, {}
    for name in PATCH:
        src = p.cwd/"load_test.go" if name.startswith("examples/") else p.cwd/"vendor"/MODULE/name
        require(digest(src) == digest(ROOT/name), "overlay baseline")
        path = root/name.replace("/", "-")
        path.write_bytes(instrument(name, src.read_text()))
        files[str(src)] = str(path)
        sources[name] = dict(input=digest(src), overlay=digest(path))
    plan = root/"probe.json"
    plan.write_text(json.dumps(dict(Replace=files)))
    binary = root/"observed"
    p.go("test", "-c", "-mod=vendor", "-trimpath", "-buildvcs=false", "-overlay="+str(plan), "-o", binary, ".")
    p.go("mod", "verify")
    require(p.locks() == p.record["locks"], "probe changed application locks")
    builds["timed"] = dict(test_sha256=digest(binary), sources=sources, mode="vendor")
    return binary


def breakdown(samples, trace):
    modes = {k: [] for k in ("single", "batch", "mixed", "burst")}
    previous = 0
    for sample, calls in zip(samples, trace, strict=True):
        mode = sample["mode"]
        writes = []
        for i, stamps in enumerate(calls):
            if mode == "mixed" and i % 4:
                require(stamps == [0]*len(EVENTS), "unexpected read marker")
            else:
                require(len(stamps) == len(EVENTS) and stamps[0] > previous and
                        all(a < b for a, b in zip(stamps, stamps[1:])), "unordered write")
                writes.append(stamps)
        elapsed = Counter(r[-1]-r[0] for r in writes)
        previous = max(r[-1] for r in writes)
        require(len(calls) == 192 and len(writes) == sample["writes"] and
                elapsed <= Counter(sample["latencies_ns"]) and
                previous - min(r[0] for r in writes) <= sample["elapsed_ns"], "different workload")
        ordered = sorted(writes, key=lambda r: r[2])
        require(all(a[5] < b[2] for a, b in zip(ordered, ordered[1:])), "overlapping writers")
        ends = [r[5] for r in ordered]
        for r in writes:
            # Intersection with prior COMMITs is a subset of the queue time.
            peer = 0
            for j in range(bisect_left(ends, r[1]), len(ordered)):
                w = ordered[j]
                if w[4] >= r[2]:
                    break
                peer += max(0, min(w[5], r[2]) - max(w[4], r[1]))
            durations = [b-a for a, b in zip(r, r[1:])]
            keys = ("before_queue", "queue", "begin_fence", "callback", "commit", "finish")
            modes[mode].append(dict(zip(keys, durations, strict=True), call=r[-1]-r[0], peer_commit=peer))
    result = {}
    for mode, rows in modes.items():
        late = [r for r in rows if r["call"] >= 100_000_000]
        result[mode] = dict(count=len(rows), late=len(late),
            covered={k: sum(2*r[k] >= r["call"] for r in late) for k in rows[0] if k != "call"},
            ns={k: [quantile([r[k] for r in rows], q) for q in (.5, .99, 1)] for k in rows[0]},
            worst=max(rows, key=lambda r: r["call"]))
    return result


def observe(root, row):
    row["phase_ns"] = json.loads((root/"trace.json").read_bytes())
    row["observation"] = breakdown(row["samples"], row["phase_ns"])


def validate(report, app, repeats):
    native, timed = report["builds"]["native"], report["builds"]["timed"]
    require(report["schema"] == "fons.notebook-phases/v2" and report["commit"] == app["commit"]
            and report["verdict"] == "passed" and report["pair"] == LATEST
            and report["phase_order"] == EVENTS and report["args"] == ARGS
            and report["order"] == PLAN and report["calibration"] == 1
            and report["application_sha256"] == repeats["application_sha256"]
            and native == repeats["programs"][LATEST] and timed["mode"] == "vendor"
            and hexadecimal(timed["test_sha256"]) and timed["test_sha256"] != native["test_sha256"], "E02 arms")
    require(timed["sources"] == {k: dict(input=digest(ROOT/k), overlay=sha(instrument(k, (ROOT/k).read_text())))
                                 for k in PATCH}, "E02 markers")
    check_runs(report, app)
    for row in report["runs"]:
        if row["pair"] == "timed":
            require(row["observation"] == breakdown(row["samples"], row["phase_ns"]), "E02 trace")
        else:
            require("observation" not in row and "phase_ns" not in row, "native trace")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--application", type=Path, required=True)
    parser.add_argument("--repeats", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    out = args.out.resolve()
    require(not out.exists() and not out.is_relative_to(ROOT) and out.parent.is_dir(), "new external report")
    app = json.loads(args.application.read_bytes())
    repeats = json.loads(args.repeats.read_bytes())
    head = git("rev-parse", "HEAD").decode().strip()
    require(not git("status", "--porcelain") and
            subprocess.check_output(["go", "version"], text=True).strip() == app["go"], "clean pinned build")
    review(app, head)
    validate_repeats(repeats, app, digest(args.application))
    report = dict(schema="fons.notebook-phases/v2", commit=head, pair=LATEST, started=now(), args=ARGS, phase_order=EVENTS,
                  application_sha256=digest(args.application), order=PLAN, calibration=1, builds={}, runs=[],
                  scope=f"E02 pair {LATEST} only. The overlay records monotonic nanoseconds after ID allocation. "
                        "Zero markers denote reads. COMMIT includes driver and scheduling. peer_commit is "
                        "the part of the queue interval spent inside another writer's COMMIT. ns contains "
                        "p50, p99 and max. covered counts >=100 ms calls with at least half in that phase.",
                  verdict="incomplete")
    try:
        with tempfile.TemporaryDirectory(prefix="e02-probe-") as tmp:
            root = Path(tmp)
            p, native = prepare(root/LATEST, app["builds"][LATEST], report["builds"], "native")
            require(report["builds"]["native"] == repeats["programs"][LATEST], "changed native program")
            binaries = dict(native=native, timed=overlay(root, p, report["builds"]))
            for n, seq in enumerate(PLAN):
                for key in seq:
                    report["runs"].append(exercise(report, (p, binaries[key]), key, n,
                                                   observe=observe if key == "timed" else None))
        report["ended"] = now()
        require(git("rev-parse", "HEAD").decode().strip() == head and not git("status", "--porcelain"),
                "checkout changed during comparison")
        validate(dict(report, verdict="passed"), app, repeats)
        report["verdict"] = "passed"
    finally:
        with out.open("x") as f:
            json.dump(report, f, allow_nan=False, separators=(",", ":"))
            f.write("\n")


if __name__ == "__main__":
    main()
