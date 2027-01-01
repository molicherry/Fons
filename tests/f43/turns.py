"""Measure optional event work at the start of the pinned Linux HTTP workload."""

import argparse
from bisect import bisect_right
import hashlib
import json
import os
from pathlib import Path
import runpy
import statistics
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "tests/f3"))

import compare_data as data
from compare_web import FLAGS, build_pair, read, run
from compare_workspace import check, digest

PROBE = Path(__file__).resolve().with_name("testdata") / "workspace" / "turns.go"
ARMS = ("candidate", "previous", "previous-offset", "candidate-offset")
EFFECTS = 2016
BATCH = 192
WARM = 32


def order():
    # Each group of four blocks on one control covers all four positions
    # and each ordered pair of adjacent programs once. Reverse for set two.
    for indices in [(0, 1, 2, 3), (1, 0, 3, 2)]:
        for i in indices:
            block = [("sqlite-web", i), ("postgres-web", 3 - i)]
            for profile, start in block[::-1] if i % 2 else block:
                for step in (0, 1, 3, 2):
                    yield profile, ARMS[(start + step) % 4]


def build(source, dest, offset, env):
    dest.mkdir()
    workspace = source / "internal/workspace"
    overlay = {str(workspace / "turn_probe.go"): str(PROBE)}

    def patch(name, edits):
        path = workspace / name
        code = path.read_text()
        for anchor, replacement in edits:
            check(code.count(anchor) == 1, "event probe anchor in " + name)
            code = code.replace(anchor, replacement)
        (dest / name).write_text(code)
        overlay[str(path)] = str(dest / name)

    def after(anchor, line):
        return anchor, anchor + "\n\t" + line

    patch("host.go", [after("func Serve(ctx context.Context, root, listen string, out io.Writer) error {",
                            "defer writeTurnProbe()")])
    patch("records.go", [after("func (h *Host) invoke(ctx context.Context, a actor, op string, "
                               "raw json.RawMessage) (result core.Result, err error) {",
                               "defer markProbe(probeInvoke)()")])
    changes = [
        after("func (h *Host) pumpEvents(ctx context.Context) (bool, error) {", "defer markProbe(probeTurn)()"),
        ("deliveryErr := in.Consume(ctx, *claim)", """endDelivery := markProbe(probeDelivery)
            deliveryErr := in.Consume(ctx, *claim)
            endDelivery()"""),
    ]
    if offset:
        changes.extend([
            ("launch := func(step", "launch := func(offset bool, step"),
            ("launch(h.pumpEvents)", "launch(true, h.pumpEvents)"),
            ("launch(func(c", "launch(false, func(c"),
            after("const poll = 250 * time.Millisecond", """if offset {
                select {
                case <-ctx.Done(): return
                case <-time.After(125 * time.Millisecond):
                }
            }"""),
        ])
    patch("execution.go", changes)
    spec = dest / "overlay.json"
    spec.write_text(json.dumps(dict(Replace=overlay)))
    run(source, ["go", "build", *FLAGS, "-overlay", spec, "-tags", data.TAGS, "-ldflags=-s -w",
                 "-o", dest / "host", "./cmd/fons-workspace"], env)
    return digest(dest / "host")


def summarize(result, spans):
    check(type(spans) is list and all(type(r) is list and len(r) == 3
          and all(type(n) is int for n in r) and 1 <= r[0] <= 3 and 0 < r[1] <= r[2] for r in spans),
          "invalid intervals")
    calls, turns, deliveries = (sorted((a, b) for k, a, b in spans if k == kind) for kind in (1, 2, 3))
    check(len(calls) == len(deliveries) == result["committed"] == EFFECTS, "effect count")
    check(len(result["measured"]) == 9 and calls[0][0] <= deliveries[0][0], "workload boundaries")
    for i in range(1, 9):
        stop = i * (WARM + BATCH)
        check(max(b for _, b in calls[stop - WARM - BATCH:stop]) <= calls[stop][0], "crossed batch boundary")
    for stream in (turns, deliveries, calls[:3 * (WARM + BATCH)]):
        check(all(x[1] <= y[0] for x, y in zip(stream, stream[1:])), "overlapping serial intervals")
    edges = [t for pair in turns for t in pair]
    for a, b in deliveries:
        index = bisect_right(edges, a)
        check(index % 2 and b <= edges[index], "delivery outside worker turn")
    positions = []
    for i in range(3):
        start = i * (WARM + BATCH) + WARM
        batch = calls[start:start + BATCH]
        lo, hi = batch[0][0], batch[-1][1]
        check(0 < hi - lo <= round(result["measured"][i]["elapsed_s"] * 1e9), "batch clock")
        # Classify at entry, before observing the call's duration.
        idle, busy = [], []
        for a, b in batch:
            (busy if bisect_right(edges, a) % 2 else idle).append(b - a)
        overlap = sum(max(0, min(hi, b) - max(lo, a)) for a, b in turns)
        positions.append([len(busy), round(statistics.median(busy)) if busy else None,
                          round(statistics.median(idle)) if idle else None, hi - lo, overlap,
                          sum(lo <= b <= hi for _, b in deliveries)])
    origin = calls[0][0]
    return dict(first_ns=deliveries[0][0] - origin, end_ns=max(b for _, b in calls + deliveries) - origin,
                positions=positions, effects=len(deliveries),
                batches=[[round(r["elapsed_s"] * 1e9), round(r["p99_ms"] * 1e6)] for r in result["measured"]])


def measure(client, folder, env, profile, program, smoke, budget):
    folder.mkdir()
    trace = folder / "turns.json"
    result = subprocess.run([client, "-test.run=^TestNativeSmoke$/^" + profile + "$", "-test.count=1",
                             "-test.timeout=3m", "-test.v"], cwd=ROOT / "tests/f2", timeout=200,
                            env=dict(env, FONS_F2_REPORT=str(folder), FONS_F2_FULL_BIN=str(program),
                                     FONS_TURN_TRACE=str(trace)),
                            stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    if result.returncode:
        failure = data.timing_failure(result.stdout)
        if failure:
            print("Event timing budget", failure["batch"], failure["p95_ms"], failure["p99_ms"])
        raise ValueError("event probe workload failed")
    check(b"SKIP:" not in result.stdout and ("--- PASS: TestNativeSmoke/" + profile + " ").encode()
          in result.stdout, "missing workload")
    path = folder / ("smoke-" + profile + ".json")
    observed = read(path)
    smoke({profile: observed}, budget, {profile})
    return dict(smoke_sha256=digest(path), trace_sha256=digest(trace), **summarize(observed, read(trace)))


def main(f2):
    env = dict(os.environ, GOTMPDIR=tempfile.gettempdir(), GOTOOLCHAIN="local", GOFLAGS="", GOWORK="off",
               GOMAXPROCS="4", FONS_WEB_BUILDS="1", FONS_F2_ACCEPT="1")
    head = run(ROOT, ["git", "rev-parse", "HEAD"], env)
    check(not run(ROOT, ["git", "status", "--porcelain"], env)
          and run(ROOT, ["go", "version"], env) == "go version go1.26.0 linux/amd64", "clean Linux build")
    current = read(f2 / "report.json")
    budget = digest(ROOT / "tests/f2/budget.json")
    check(current["commit"] == head and current["verdict"] == "passed" and current["budget_sha256"] == budget,
          "run F2 first")
    prior = read(data.parent("mainline"))
    check(all(current[key] == prior[key] for key in ("system", "arch", "go", "gomaxprocs", "budget_sha256",
                                                       "artifacts", "web_v1_sha256")), "F2 inputs differ")
    for name, pin in current["artifacts"].items():
        check(read(ROOT / name / "dist/pin.json")["release"] == pin, "Web pin")
    smoke = runpy.run_path(str(ROOT / "scripts/review-f3.py"))["smoke"]
    evidence = hashlib.sha256()

    def record(**values):
        line = json.dumps(values, separators=(",", ":"), sort_keys=True, allow_nan=False)
        evidence.update((line + "\n").encode())
        print("Event turn sample", line, flush=True)

    with tempfile.TemporaryDirectory(prefix="event-turns-") as tmp:
        root = Path(tmp)
        sources = dict(previous=data.HTTP_BASELINES["mainline"][0], candidate=head, binaries={})
        client = build_pair(root, sources, prior, current, env, profile="full", tags=data.TAGS,
                            client_tags=data.TAGS, baseline_client=True)
        check(digest(client) == data.MAINLINE_CLIENT, "wrong client")
        programs = root / "programs"
        programs.mkdir()
        hashes = {arm: build(root / "src" if arm.startswith("previous") else ROOT, programs / arm,
                             arm.endswith("-offset"), env) for arm in ARMS}
        check(len(set(hashes.values())) == len(ARMS), "indistinguishable event probes")
        record(schema="fons.event-turns/v1", f2=digest(f2 / "report.json"), budget=budget, sources=sources,
               probe=digest(PROBE), driver=digest(Path(__file__)), measured=hashes)
        for i, (profile, arm) in enumerate(order(), 1):
            host = programs / arm / "host"
            check(digest(host) == hashes[arm] and digest(client) == data.MAINLINE_CLIENT, "changed program")
            print("Starting event turn sample", i, profile, arm, flush=True)
            row = measure(client, root / str(i), env, profile, host, smoke, budget)
            record(index=i, profile=profile, arm=arm, **row)
        check(digest(client) == data.MAINLINE_CLIENT and
              all(digest(programs / arm / "host") == hashes[arm] for arm in ARMS), "program changed during load")
        check(run(ROOT, ["git", "rev-parse", "HEAD"], env) == head and
              not run(ROOT, ["git", "status", "--porcelain"], env), "changed checkout")
    print("Complete event turn series", evidence.hexdigest())


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--f2", type=Path, required=True, help="native F2 output for this checkout")
    main(parser.parse_args().f2.resolve())
