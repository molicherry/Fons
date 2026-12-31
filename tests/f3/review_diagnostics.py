"""Validate paired workload and media records alongside native F3 evidence."""
import hashlib
import json
import math
import re

PRIOR = "3c13bccdaf9a6fa00e0d6ad626894e5a69ee24fa"
RECOVERY = "a828c09b28583a789c6293afdeb77cafe96174e2"
ORDER = ["previous", "candidate", "candidate", "previous"]
INTERIM = "1478e693fab8f316e5a274c372c3f14065f42321"
PG_TUNING = "1573e9a2e67382b22ab695912ee7b285ecc98aaf"
PROJECTION = "13ab02cfba3ce998c00f27baa23d2ada64f8c2b5"
DISPLAY = "e29e94539d6bfd9891d453557e0e2bf51fb08b0c"
FIRST = "ca8c7b4d2ebace28c4d030c1f76f275ab8c35b06"
BEFORE_KEEPER = "7bfc51f4055771cab8d54264aa7ca663f5fa72af"
PUBLICATION = "43e8dd0b86330532c8dc1b0d9005ee40c0bb5d51"
MAINLINE = "40d56278ce88915bb97801a34a45cbe6304899e4"
PUBLICATION_SOURCES = ["internal/workspace/" + k + ".go" for k in ("events", "records", "without_data")]
CACHE_SOURCES = ["internal/workspace/cache.go", "internal/workspace/redis.go"]
CONCURRENT_SOURCES = CACHE_SOURCES + ["internal/workspace/operation_locks.go", "internal/storage/redis/cache.go"]


def require(condition, message):
    if not condition:
        raise ValueError(message)


def projection_checks(r, inputs, failure_digest):
    paths = {f"internal/workspace/{name}.go" for name in (
        "cache", "redis", "cache_linux_test", "redis_test", "cache_startup_linux_test")}
    require(r["schema"] == "fons.projection-checks/v1" and r["platform"] == "linux/amd64"
            and r["race"] is True and r["budget_ms"] == 25 and r["original_sha256"] == failure_digest
            and r["inputs"] == {p: inputs[p] for p in paths}, "projection check inputs")
    suites = r["suites"]
    for run in suites.values():
        require(re.fullmatch("[a-f0-9]{64}", run["log_sha256"]) and
                all(25 <= t < math.inf for t in run["rebuild_ms"]), "unexplained cache miss")
    for name, count in (("prepared", 10), ("stress", 100), ("forced", 4)):
        run = suites[name]
        require(not run["failed"] and all(run["passed"][f"Test{test}/{owner}"] == count
                for owner in ("sqlite", "postgres") for test in (
                    "FirstProjection", "ConcurrentProjection", "DisplayWarmup", "InterruptedProjection")),
                "cache owner coverage")
        if name != "stress":
            require(len(run["pause_us"]) == count and all(0 < t < 150000 for t in run["pause_us"]),
                    "paused Redis write")
    forced = suites["forced"]
    require(forced["cuts"] == 68 and len(forced["rebuild_ms"]) == 44 and
            all(forced["passed"][f"TestIndependentRedisProfiles/{owner}"] == 4
                and suites["extra_scripts"]["failed"][f"TestFirstProjection/{owner}"] == 1
                and suites["no_warmup"]["failed"][f"TestDisplayWarmup/{owner}"] == 1
                for owner in ("sqlite", "postgres")), "cache timeout and negative controls")


def redis_output(r, native, control):
    """Compare the same Linux observer against the three measured upgrade binaries."""
    pairs = (("PREVIOUS", "previous"), ("HOST", "full"), ("TOOL", "recovery"))
    require(r["schema"] == "fons.redis-output-sample/v1" and r["commit"] == native["commit"]
            and r["exit"] == 0 and r["started_at"] < r["finished_at"]
            and r["programs"] == {label: native["binaries"][name]["sha256"] for label, name in pairs}
            and r["control_driver"] == control["commit"] == "86c8014b23c6a724250dd47fe3d8431b5db99bc4"
            and all(r[k] == control[k] for k in ("driver_sha256", "test_overlays"))
            and len(r["checks"]) == 2, "Redis output observer")
    for store, row in zip(("sqlite", "postgres"), r["checks"], strict=True):
        require(row["primary"] == store and row["code"] == "NOT_READY"
                and row["reason"] == "recovery.restored-facts" and row["whole_error_json"] is True
                and type(row["facts_stderr_lines"]) is int and row["facts_stderr_lines"] == 1
                and type(row["cache_stderr_lines"]) is int and row["cache_stderr_lines"] == 0
                and row["facts_marker"] is False and row["cache_marker"] is False
                and row["authoritative_read"] is True, "Redis output streams")


def pending_windows(report, commit):
    jobs = [j for j in report["attempts"] if j["commit"] == commit]
    require(len(jobs) == 2 and {j["suite"] for j in jobs} == {"processors", "workspace"} and
            len({j["id"] for j in jobs}) == len({j["job"] for j in jobs}) == 2 and
            all(j["platform"] == "windows/amd64" and j["steps"] == [] and
                j["status"] == "not started" and j["conclusion"] == "failure" and
                j["id"] > 0 and j["job"] > 0 and
                j["url"] == f"https://github.com/molicherry/Fons/actions/runs/{j['id']}" for j in jobs),
            "pending native jobs")


def check_canaries(report):
    require(report.get("complete") is True and "pending" not in report and
            report["seed"].get("canary", False) is None, "incomplete media run")
    for case in report["cases"]:
        device = case["interrupt"]
        require(case["inspect"].get("canary", False) is None, "unexpected inspection cut")
        if case["fault"] == "stop":
            expected = {k: device.get(k) for k in ("writes", "flushes")}
            cut = device.get("canary")
            require(cut == expected and device.get("volatile") is True and
                    all(type(n) is int and n > 0 for n in (*cut.values(), *expected.values())),
                    "missing or misplaced terminal control write")
        else:
            require(device.get("canary", False) is None, "control write in fault injection")


def media(r, native):
    require(r["schema"] == "fons.media/v2" and r["complete"] and r["accel"] == "tcg" and
            r["disk_mib"] == 64 and r["filesystem"] == "ext4" and r["qemu"] and r["kernel"] and
            r["sha256"]["host"] == native["binaries"]["full"]["sha256"] and
            set(r["sha256"]) == {"host", "probe", "kernel", "module", "busybox", "mke2fs", "qemu", "bios", "redis"}
            and all(re.fullmatch("[a-f0-9]{64}", v) for v in r["sha256"].values()), "guest identity")
    require(isinstance(r["redis_runtime"], dict) and
            all(re.fullmatch(r"[a-zA-Z0-9_+.-]+", k) and re.fullmatch("[a-f0-9]{64}", v)
                for k, v in r["redis_runtime"].items()), "Redis runtime")
    stops = ["snapshot/primary", "before-manifest", "manifest-published", "stage/primary",
             "rotated", "commit/primary", "before-bootstrap", "bootstrap-published"]
    failures = ["snapshot/primary", "artifacts", "before-manifest", "before-bootstrap"]
    expected = [(p, "stop") for p in stops] + [(p, e) for p in failures for e in ("full", "eio")]
    expected.extend((p, "stop") for p in ("redis-ack", "redis-staged", "redis-published"))
    expected.append(("redis-commit", "eio"))
    require([(c["point"], c["fault"]) for c in r["cases"]] == expected, "missing device case")
    check_canaries(r)
    require(r["seed"]["writes"] > 0 and r["seed"]["flushes"] > 0 and not r["seed"]["refused"], "seed")
    for row in r["cases"]:
        point, error = row["point"], row["fault"]
        cut, reboot = row["interrupt"], row["inspect"]
        require(all(d["writes"] > 0 and d["flushes"] > 0 and 0 <= d["refused"] <= d["writes"]
                    for d in (cut, reboot)) and not reboot["refused"], "device barrier")
        require((cut["refused"] > 0) == (error == "eio"), "wrong device response")
        if error == "stop":
            require(cut["volatile"] and "result" not in cut, "missing unflushed control")
        else:
            code = "COMMIT_UNKNOWN"
            if point in ("snapshot/primary", "artifacts"):
                code = "RESOURCE_EXHAUSTED" if error == "full" else "NOT_READY"
            require(cut.get("result") == code, "publication error")
        if error == "full":
            require(32 << 20 <= cut.get("allocated", 0) < 64 << 20, "missing full device")
        require(reboot["published"] == (point in ("manifest-published", "bootstrap-published",
                                                  "redis-published")) and
                reboot["source"] == (2 if point == "redis-ack" else 1) and reboot["retry"] == 1,
                "reboot")
        if point.startswith("redis-"):
            require(reboot["redis"] == "8.0.2" and reboot["replay"] == 1 and reboot["detached"]
                    and reboot.get("staged_receipt", False) == (point in ("redis-staged", "redis-published"))
                    and reboot.get("damaged_rejected", False) == (point == "redis-published"),
                    "fact recovery")
        else:
            require(not reboot["reuse"], "reused joint target")


def restart(r, commit, host, redis):
    hashes = r["binaries"]
    require(r["schema"] == "fons.postgres-restart/v2" and r["commit"] == commit and
            r["postgres"].split()[2] == "17.12" and " v=8.0.2 " in r["redis"] and
            hashes["host"] == host and hashes["redis"] == redis and
            set(hashes) == {"host", "postgres", "initdb", "redis"} and
            all(re.fullmatch("[a-f0-9]{64}", d) for d in [*hashes.values(), r["log_sha256"]]) and
            r["command"] == ["go", "test", "-race", "-json", "-count=2", "-timeout=4m", "-tags",
                             "fons_data,fons_web,fons_recovery,fons_media", "-run",
                             "^TestRecoveryPostgresCrash$", "./internal/workspace"], "cluster inputs")
    steps = [
        "phase=before-manifest primary=true extra=true published=false lost=false",
        "phase=manifest-published primary=true extra=true published=true lost=true",
        "phase=stage/extra primary=false extra=false published=false lost=false",
        "phase=commit/extra primary=false extra=true published=false lost=false",
        "phase=commit/primary primary=true extra=true published=true lost=false",
        "phase=facts primary=true extra=true published=true lost=false",
        "phase=before-bootstrap primary=true extra=true published=false lost=false",
        "phase=bootstrap-published primary=true extra=true published=true lost=true",
    ]
    name = "TestRecoveryPostgresCrash"
    subs = [name + "/" + s.split()[0].split("=")[1] for s in steps[2:]]
    # A held reply leaves the current target committed. A held request
    # leaves only earlier participants committed. Late delivery changes the
    # committed state after the tool has already returned.
    for slot, destination in enumerate(("extra", "primary", "facts")):
        for direction in ("request", "reply", "late"):
            subs.append(f"{name}/link/{destination}/{direction}")
            n = slot + int(direction != "request")
            pending = str(direction == "late").lower()
            states = tuple(str(n >= threshold).lower() for threshold in (2, 1, 3))
            steps.append(f"link={destination} direction={direction} code=COMMIT_UNKNOWN retry=reconcile "
                         f"pending_checked={pending} primary={states[0]} extra={states[1]} facts={states[2]} restart=true published=false")
    steps.append("restarts=8 verified_source=true fresh_restore=true")
    require(r["passed"] == (subs + [name]) * 2 and
            [o["result"] for o in r["observations"]] == steps * 2 and
            [o["test"] for o in r["observations"]] == ([name, name] + subs + [name]) * 2,
            "PostgreSQL crash recovery")


def limits(r, native):
    require(r["schema"] == "fons.manual-file-limit/v1" and r["commit"] == native["commit"]
            and r["platform"] == "linux/amd64" and r["primary"] == "sqlite"
            and r["limit_bytes"] == 65536 < r["database_bytes"] < r["encrypted_snapshot_bytes"]
            and r["binaries"] == {k: native["binaries"][k]["sha256"] for k in ("full", "recovery")}
            and not r["bundle_marker_on_failure"] and not r["target_marker_on_failure"]
            and r["parent_limit_unchanged"] and r["isolated_intent"] and r["distinct_epochs"]
            and r["revision_source"] == r["revision_new"] == 1 and r["verified_bundle_unchanged"]
            and r["receipts_read"] and r["verdict"] == "passed", "file limit")
    for name in ("limited_restore", "limited_backup"):
        sample = r["observations"][name]
        require(sample["code"] == "RESOURCE_EXHAUSTED" and sample["reason"] == "recovery.storage-limit"
                and sample["limited"] and sample["exit_code"] == 1, "wrong file failure")
    for name, code in [("incomplete_start", "INVALID_ARGUMENT"), ("occupied_restore", "CONFLICT"),
                       ("partial_bundle", "NOT_READY")]:
        sample = r["observations"][name]
        require(sample["code"] == code and not sample["limited"] and sample["exit_code"] == 1, name)


def paired_processors(r, old, current, budget):
    binary = lambda d: d["binaries"]["processors"]["sha256"]
    require(r["order"] == ORDER and [a["build"] for a in r["runs"]] == ORDER and
            r["budget_sha256"] == budget and r["binaries"] == {"previous": binary(old), "candidate": binary(current)}
            and r["release_pins"] == old["performance"]["release_pins"] == current["performance"]["release_pins"],
            "paired processor inputs")
    for trial in r["runs"]:
        require(trial["generations"] == 7 and trial["peak_kib"] > 0 and len(trial["cycles"]) == 6 and
                trial["effects"] == dict(records=11056, receipts=1056, matching=1056,
                                         checked_seeds=10000, checked_intents=1056), "reactivation effects")
        require([s["requests"] for s in trial["single"]] == [32, 192]*3 and
                all(s["clients"] == 1 for s in trial["single"]) and
                all(c["requests"] == 64 and c["clients"] == 8 and c["activation_ms"] > 0 and
                    c["activation_cpu_ms"] >= 0 for c in trial["cycles"]), "activation workload")
        for s in trial["single"] + trial["cycles"]:
            t = s["success_ms"]
            require(s["passed"] and s["accepted"] == s["requests"] == sum(s["wave_accepted"])
                    and not (s["errors"] or s["rejected"] or s["retried"])
                    and s["seconds"] > 0 and s["accepted_per_second"] == s["requests"]/s["seconds"]
                    and 0 < t["p50_ms"] <= t["p95_ms"] <= t["p99_ms"] <= t["p100_ms"] < math.inf,
                    "invalid reactivation burst")

def http_rates(rows):
    for row in rows:
        require(row["errors"] == row["error_rate"] == 0 and row["p95_ms"] <= 1000 and
                0 < row["p50_ms"] <= row["p95_ms"] <= row["p99_ms"] <= 3000 and
                0 < row["seconds"] < math.inf and row["throughput_rps"] == row["requests"]/row["seconds"],
                "HTTP rates")


def width_trial(r):
    order = [("sqlite", w) for w in (2, 3, 3, 2)] + [("postgres", w) for w in (3, 2, 2, 3)]
    require(r["schema"] == "fons.publisher-width-trial/v1" and r["baseline"] == INTERIM and
            [(s["profile"], s["width"]) for s in r["runs"]] == order, "width inputs")
    for run in r["runs"]:
        require(run["seed"]["requests"] == 10000 and run["effects"] == 14032 and
                run["shutdown"]["workers"] == 0 and run["rejected_bytes"] == [65536, 1048576] and
                [s["name"] for s in run["load"]] == [f"c32-r{k}" for k in range(1, 13)] and
                all(s["requests"] == 192 and s["concurrency"] == 32 for s in run["load"]), "width batches")
        http_rates([run["seed"], *run["load"]])
        timings = run["timings"]
        require(all(timings[k]["count"] == 12 * (32 + 192)
                    for k in ("held", "reserved", "operation", "sequence", "invoke", "publish_wait")),
                "width coverage")
        check_timings(timings)


def turn_trial(r):
    order = [("postgres", "poll"), ("postgres", "continue"), ("sqlite", "continue"), ("sqlite", "poll")]
    require(r["schema"] == "fons.event-turn-trial/v1" and r["baseline"] == INTERIM and
            [(s["profile"], s["worker"]) for s in r["runs"]] == order + order[::-1], "turn inputs")
    http_runs(r["runs"], both_limited=True)


def paired_http(r, native, artifacts):
    require(r["schema"] == "fons.paired-http/v1" and r["budget_sha256"] == native["budget_sha256"]
            and r["builds"] == {"previous": PRIOR, "candidate": native["commit"]}
            and r["artifacts"] == artifacts, "paired HTTP inputs")
    order = [("postgres", b) for b in ORDER] + [("sqlite", b) for b in ORDER[2:]+ORDER[:2]]
    require([(s["profile"], s["build"]) for s in r["runs"]] == order, "paired HTTP order")
    http_runs(r["runs"], both_limited=False)


def http_runs(runs, both_limited):
    for run in runs:
        require(run["effects"] == 12016 and run["rejected_bytes"] == [65536, 1048576] and
                run["shutdown"]["workers"] == 0 and run["seed"]["requests"] == 10000 and
                [s["concurrency"] for s in run["load"]] == [1]*3+[8]*3+[32]*3 and
                all(s["requests"] == 192 for s in run["load"]), "HTTP effects")
        http_rates([run["seed"], *run["load"]])
        http_samples(run, both_limited or run["build"] == "candidate")


def check_timings(timings):
    for stat in timings.values():
        require(0 <= stat["slow_10ms"] <= stat["count"] and
                0 <= stat["p50_ms"] <= stat["p95_ms"] <= stat["p99_ms"] <= stat["max_ms"]
                <= stat["total_ms"] < math.inf, "phase samples")


def http_samples(run, candidate, sizes=None):
    sizes = sizes or {1: 3, 8: 3, 32: 3}
    phases = run["phases"]
    require(set(phases) == {"seed", "c1", "c8", "c32", "drain"}, "paired phases")
    fields = {"operation", "admission", "verify", "begin", "receipt", "sequence", "commit"}
    if candidate:
        fields.add("publish_wait")
    loads = {s["name"]: s for s in [run["seed"], *run["load"]]}
    names = [f"c{n}-r{r}" for n in (1, 8, 32) for r in range(1, sizes[n] + 1)]
    require(list(loads) == ["seed", *names], "missing measured batch")
    for key, phase in phases.items():
        timings = phase["timings"]
        require(0 < phase["seconds"] < math.inf and timings, "phase time")
        check_timings(timings)
        tails = phase["tails_ms"]
        if key == "drain":
            require(not tails, "unexpected client activity")
            continue
        count = 10000 if key == "seed" else 224 * sizes[int(key[1:])]
        require(timings["operation"]["count"] == timings["invoke"]["count"] ==
                timings["sequence"]["count"] == timings["cache"]["count"] == count and
                timings["receipt"]["count"] == 3*count, "timing coverage")
        require(("publish_wait" in timings) == candidate, "unexpected publisher limit")
        if candidate:
            require(timings["publish_wait"]["count"] == count, "publisher timing coverage")
        batches = ({"seed"} if key == "seed" else
                   {f"{key}-r{n}{suffix}" for n in range(1, sizes[int(key[1:])] + 1)
                    for suffix in ("", "-warm")})
        require(set(tails) == batches, "missing client measurements")
        for batch, ranks in tails.items():
            size = loads[batch]["requests"] if batch in loads else 32
            require(set(ranks) == {"requests", "p95", "p99", "max"} and ranks["requests"] == size,
                    "batch size and ranks")
            last = 0
            for rank in ("p95", "p99", "max"):
                row = ranks[rank]
                # The cache refresh can include another database read, so its
                # inclusive time must not be added to the other stages.
                require(set(row) == (fields | {"http", "invoke", "cache"}) and
                        row["cache"] <= row["invoke"] and
                        all(0 <= x < math.inf for x in row.values()) and
                        0 < sum(row[f] for f in fields) <= row["invoke"] <= row["http"] + .001
                        and last <= row["http"], "inconsistent command timings")
                if batch in loads and rank != "max":
                    require(row["http"] == loads[batch][rank + "_ms"], "HTTP sample mismatch")
                last = row["http"]


def pause(r, source_hash):
    order = ORDER + ORDER[2:] + ORDER[:2]
    require(r["schema"] == "fons.redis-pause/v1" and r["control"] == PG_TUNING and
            r["test_sha256"] == source_hash and r["pause_ms"] == 2000 and r["threshold_ms"] == 150
            and [x["build"] for x in r["runs"]] == order, "Redis pause control")
    for row in r["runs"]:
        failed = row["build"] == "previous"
        require(0 < row["command_us"] < 2_000_000 and (row["command_us"] >= 150_000) == failed and
                row["exit"] == int(failed) and row["observed_failure"] == ("cache wait" if failed else "")
                and re.fullmatch("[a-f0-9]{64}", row["log_sha256"]), "optional cache response")


def display_failure(r, native, patch, retry, digest):
    require(r["schema"] == "fons.cache-failure/v1" and r["baseline"] == PROJECTION and
            r["candidate_patch"] == patch and r["budget_sha256"] == native["budget_sha256"] and
            r["index"] == 8 and r["attempt"] == 1 and r["build"] == "candidate" and
            r["reason"] == "p95_ms" and r["profile"] == "sqlite", "failed display control")
    report, batch = r["report"], r["batch"]
    require(report["violation"] == batch and report["passed"] is False and report["redis"] and
            report["profile"] == r["profile"] and report["budget_digest"] == "sha256:" + r["budget_sha256"]
            and batch["name"] == "c32-r19" and batch["concurrency"] == 32 and batch["requests"] == 192
            and batch["errors"] == batch["error_rate"] == 0 and
            0 < batch["p50_ms"] < 1000 < batch["p95_ms"] <= batch["p99_ms"] <= 3000 and
            batch["seconds"] > 0 and batch["throughput_rps"] == 192 / batch["seconds"],
            "display trial violation")
    http_rates([report["seed"]])
    message = next((line for line in r["output"] if "load exceeded map[" in line), "")
    require(any("--- FAIL: TestNativeLifecycle/sqlite" in x for x in r["output"]) and
            message and all(f"{k}:{v}" in message for k, v in batch.items()) and
            retry["retry"] == dict(index=8, attempt=2, failed_sha256=digest) and
            retry["runs"][7]["started_at"] > report["started_at"], "display trial retry")


def check_device(data, duration):
    require(re.fullmatch(r"[a-zA-Z0-9_-]{1,64}", data["device"]) and
            0 < data["samples"] <= duration // 10_000_000 + 2 and
            len(data["totals"]) == 4 and 0 <= len(data["busy"]) <= data["samples"] and
            all(type(v) is int and v >= 0 for v in data["totals"]) and data["totals"][0] > 0,
            "block device sampling")
    previous = None
    sums = [0]*4
    for start, end, *delta in data["busy"]:
        require(type(start) is type(end) is int and start < duration and 0 <= end and
                (previous is None or previous < start) and end - start >= 10_000_000 and
                len(delta) == 4 and all(type(v) is int and v >= 0 for v in delta) and
                (delta[1] >= 20 or delta[3] >= 10), "block device activity")
        sums = [a + b for a, b in zip(sums, delta)]
        previous = start
    require(all(x <= y for x, y in zip(sums, data["totals"])), "block device totals")


def check_cpu(rows, duration):
    step = 100_000_000
    require(rows and len(rows) <= duration // step + 2, "CPU sample count")
    last = None
    for start, end, total, stolen in rows:
        require(all(type(k) is int for k in (start, end, total, stolen)) and
                (start <= 0 if last is None else start == last) and
                start < duration and end >= 0 and end - start >= step and
                total > 0 and 0 <= stolen <= total, "CPU sample values or order")
        last = end
    require(last >= duration - step, "short CPU observation")


def wake_intervals(run, device=False, *, cpu=False):
    clock = run["clock"]
    duration = clock["duration_ns"]
    measured = round(sum(v["seconds"] for v in run["phases"].values()) * 1e9)
    fields = {"duration_ns", "bracket_ns", "drift_ns", "stages", "gaps", "throttles"}
    if cpu:
        fields.add("cpu_ticks")
        check_cpu(clock["cpu_ticks"], duration)
    if device:
        fields.add("disk")
    require(set(clock) == fields
            and type(duration) is int and measured <= duration <= measured + 10_000_000
            and 0 <= clock["bracket_ns"] <= 1_000_000 and 0 <= clock["drift_ns"] <= 1_000_000,
            "clock scope or alignment")
    if device:
        check_device(clock["disk"], duration)
    for key in ("gaps", "throttles"):
        previous = None
        for row in clock[key]:
            start, end, *counts = row
            require(all(type(v) is int for v in row) and start < end and start < duration and 0 <= end
                    and (previous is None or previous <= start), "observer order")
            if key == "gaps":
                require(not counts and end - start >= 10_000_000, "observer gap")
            else:
                require(len(counts) == 2 and min(counts) >= 0 and max(counts) > 0 and
                        end - start >= 20_000_000, "CPU counter interval")
            previous = end if key == "gaps" else start

    # Durations are checked against the separately aggregated phase rows.
    observed = {}
    phases = run["phases"]
    require(0 < len(clock["stages"]) <= 32768, "no stage intervals")
    high = {"invoke", "publish_wait"}
    for phase, stage, start, elapsed in clock["stages"]:
        require(phase in phases and stage in phases[phase]["timings"] and
                type(start) is type(elapsed) is int and 0 <= start + elapsed <= duration and
                elapsed >= (100_000_000 if stage in high else 10_000_000), "stage interval")
        observed.setdefault((phase, stage), []).append(elapsed)
    for phase, values in phases.items():
        for stage, stats in values["timings"].items():
            rows = observed.get((phase, stage), [])
            floor = 100 if stage in high else 10
            require(len(rows) <= stats["slow_10ms"] and
                    (stage in high or len(rows) == stats["slow_10ms"]) and
                    bool(rows) == (stats["max_ms"] >= floor) and
                    (not rows or max(rows) == round(stats["max_ms"]*1e6)), "stage timing disagreement")


def record_commits(phase, timings, requests, limit):
    # Warm-up commands are real writes. Count each shared commit once and
    # reconcile its receipts against all the logical commands in this phase.
    require(type(limit) is int and limit in (1, 4, 6), "record COMMIT limit")
    widths = {f"record_commit_{n}": n for n in range(1, 2 if phase == "c1" else limit + 1)}
    seen = {key: s["count"] for key, s in timings.items() if key.startswith("record_commit")}
    require(seen and set(seen) <= set(widths)
            and all(type(k) is int and k > 0 for k in seen.values())
            and sum(widths[name]*count for name, count in seen.items()) == requests
            and sum(seen.values()) <= timings["commit"]["count"],
            "confirmed record COMMIT coverage")


def long_http(r, native, artifacts, control=None, patch=None, *, recovery=False, mainline=False, inverted=False):
    require(not mainline or (not recovery and control is None and patch is None), "ambiguous HTTP baseline")
    paired = recovery or mainline
    publication = control == FIRST
    clock = control == DISPLAY or publication or paired
    cache = control is not None
    if cache:
        schema = "fons.publication-trial/v1" if publication else "fons.cache-trial/v1"
        require(r["schema"] == schema and r["baseline"] == control
                and r["candidate_patch"] == patch, "trial sources")
    else:
        schema = "fons.commit-timings/v1" if mainline else "fons.http-repetitions/v1"
        prior = MAINLINE if mainline else RECOVERY if recovery else PRIOR
        require(r["schema"] == schema and
                r["builds"] == {"previous": prior, "candidate": native["commit"]},
                "HTTP series sources")
    sizes = {1: 3, 8: 24, 32: 24}
    runs = r["runs"]
    order = [("postgres", b) for b in ORDER] + [("sqlite", b) for b in ORDER[2:] + ORDER[:2]]
    if paired:
        require(not cache and r["inverted"] is inverted, "HTTP controls")
        if inverted:
            order = [(p, "previous" if b == "candidate" else "candidate") for p, b in order]
    require(r["artifacts"] == artifacts and r["repetitions"] == {str(k): v for k,v in sizes.items()}
            and r["budget_sha256"] == native["budget_sha256"] and
            [(s["profile"], s["build"]) for s in runs] == order, "HTTP series settings")
    groups = [(n, f"c{n}-r{k+1}") for n, count in sizes.items() for k in range(count)]
    for run in runs:
        rows = run["load"]
        require(run["effects"] == 21424 and run["rejected_bytes"] == [65536, 1048576] and
                run["seed"]["requests"] == 10000 and all(x["requests"] == 192 for x in rows) and
                [(x["concurrency"], x["name"]) for x in rows] == groups and
                all(run["shutdown"][k] == 0 for k in ("workers", "sessions", "streams")), "HTTP series cases")
        http_rates([run["seed"], *rows])
        limited = cache or paired or run["build"] == "candidate"
        require(("clock" in run) == clock, "independent clock coverage")
        if clock:
            wake_intervals(run, publication or paired, cpu=mainline)
        require(set(run["phases"]) == {"seed", "c1", "c8", "c32", "drain"}, "HTTP series phases")
        for key, phase in run["phases"].items():
            stats = phase["timings"]
            require(0 < phase["seconds"] < math.inf and stats, "HTTP series elapsed")
            check_timings(stats)
            if key == "drain":
                require(phase["seconds"] <= 120, "late drain")
                if mainline:
                    require(not any(k.startswith("record_commit") for k in stats), "record COMMIT during drain")
                continue
            seed = key == "seed"
            total = 10000 if seed else sizes[int(key[1:])] * 224
            for stage in ("invoke", "operation", "cache", "sequence"):
                require(stats[stage]["count"] == total, "HTTP series command coverage")
            require(stats["receipt"]["count"] == total * 3 and
                    stats.get("publish_wait", {}).get("count", 0) == (total if limited else 0),
                    "HTTP series publisher coverage")
            if cache:
                fills = stats.get("cache_fill", {}).get("count", 0)
                responses = sum(v["count"] for name, v in stats.items() if name.startswith("redis_"))
                skipped = stats.get("skip_first", {}).get("count", 0)
                # A request may find a connection attempt already in progress.
                # A confirmed load may be followed by one additional script.
                require(fills == stats.get("redis_load", {}).get("count", 0) and
                        0 <= fills <= total and responses >= fills and
                        0 < responses - fills + skipped <= total, "cache response accounting")
                require((skipped > 0) == (publication or clock and run["build"] == "candidate") and
                        stats.get("publisher", {}).get("count", 0) == (total if clock else 0),
                        "first revisions and publisher holds")
            if mainline:
                record_commits(key, stats, total, native["commit_limit"] if run["build"] == "candidate" else 1)
            if publication or paired:
                require(stats["publisher"]["count"] == total, "publisher duration coverage")
                order = "stream_after_receipt" if paired or run["build"] == "candidate" else "stream_before_receipt"
                require({n for n in stats if n.startswith("stream_")} == {order} and
                        stats[order]["count"] == stats["through_commit"]["count"] == total and
                        all(stats[order][k] <= stats["through_commit"][k] for k in
                            ("p50_ms", "p95_ms", "p99_ms", "max_ms", "total_ms", "slow_10ms")),
                        "ordered publication and commit interval")
            level = [run["seed"]] if seed else [x for x in rows if x["concurrency"] == int(key[1:])]
            slow = max(level, key=lambda x: x["p99_ms"])
            tail = phase["slowest_p99"]
            stages = ["admission", "begin", "commit", "operation", "receipt", "sequence", "verify"]
            if limited:
                stages.append("publish_wait")
            require(tail["batch"] == slow["name"] and tail["http"] == slow["p99_ms"]
                    and set(tail) == set(stages) | {"batch", "http", "cache", "invoke"}
                    and 0 <= tail["cache"] <= tail["invoke"] <= tail["http"] + .001 and
                    all(tail[k] >= 0 for k in stages) and 0 < sum(tail[k] for k in stages) <= tail["invoke"],
                    "HTTP series percentile")


def _overlap(first, last, windows):
    """Duration of the union within the request, including overlapping samples only once."""
    total = 0
    for lo, hi, *_ in windows:
        total += max(0, min(last, hi) - max(first, lo))
        first = max(first, hi)
    return total


def _client_batch(batch, measured):
    count, elapsed = batch["count"], batch["range_ns"]
    p99, peak, slow = batch["p99"], batch["peak"], batch["slow"]
    windows = [batch[k] for k in ("gaps", "busy", "throttles")]
    require(0 < elapsed <= 60_000_000_000, "client batch duration")
    for group, width in zip(windows, (2, 6, 4)):
        require(group == sorted(group), "observer interval order")
        for row in group:
            a, b, *extra = row
            require(len(row) == width and all(type(x) is int for x in row) and a < b and
                    a < elapsed and b > 0 and all(x >= 0 for x in extra), "client observer interval")
            if width == 2:
                require(b - a >= 8_000_000, "observation below gap threshold")
            elif width == 6:
                require(extra[1] >= 20 or extra[3] >= 10, "device threshold")
            else:
                require(any(extra), "missing CPU event")
    for sample in [p99, peak, *slow]:
        require(len(sample) == 7 and all(type(x) is int for x in sample), "client clock sample")
        a, sent, received, b, *observed = sample
        require(0 <= a <= sent <= received <= b <= elapsed and a < b and
                observed == [_overlap(a, b, group) for group in windows], "client interval overlap")

    def ns(sample):
        return sample[3] - sample[0]

    n = count // 100 + 1
    require(ns(p99) <= ns(peak) and len(slow) <= count and slow == sorted(slow, key=ns) and
            all(ns(x) >= 50_000_000 for x in slow) and
            (slow[-1] == peak if slow else ns(peak) < 50_000_000) and
            (slow[-n] == p99 if len(slow) >= n else ns(p99) < 50_000_000), "slow sample rank")
    if measured is None:
        require(count == 32 and p99 == peak, "warm-up peak")
    else:
        require(measured["count"] == count == 192 and elapsed / 1e9 <= measured["elapsed_s"] and
                ns(p99) / 1e6 == measured["p99_ms"] and ns(peak) / 1e6 == measured["max_ms"],
                "ranked client timings")


def _recipe(value):
    # Treat recorded substitutions as data. Never apply or execute them.
    return hashlib.sha256(json.dumps(value, sort_keys=True, separators=(",", ":")).encode()).hexdigest()


WEB_SERIES_INPUTS = ("tests/f2/web_series_test.go", "tests/f2/smoke_test.go", "tests/f2/native_test.go",
                     "tests/f3/compare_web.py")
WEB_SERIES_ORDER = ("previous", "candidate", "candidate", "previous",
                    "candidate", "previous", "previous", "candidate") * 3


def web_series(r, prior, current, inputs, budget, calibration=False,
               previous="ea8577e4134f46c741b38928c6e97106e0577ffb", intervals=False):
    """Validate uninterrupted groups on the two actual Web-only programs."""
    require(r["verdict"] == "passed" and r["schema"] == "fons.web-series/v1" and r["platform"] == "linux/amd64" and r["gomaxprocs"] == 4
            and r["calibration"] is calibration and r["previous"] == previous
            and r["candidate"] == current["commit"] and r["artifacts"] == prior["artifacts"] == current["artifacts"]
            and r["budget_sha256"] == prior["budget_sha256"] == current["budget_sha256"]
            and r["inputs"] == {k: inputs[k] for k in WEB_SERIES_INPUTS}
            and re.fullmatch("[0-9a-f]{64}", r["client_sha256"]), "Web series inputs")
    require(r["binaries"] == {"previous": prior["binaries"]["web"]["sha256"],
                              "candidate": current["binaries"]["web"]["sha256"]}, "Web series programs")
    order = WEB_SERIES_ORDER[:2] if calibration else WEB_SERIES_ORDER
    end = ""
    seen = set()
    for label, trial in zip(order, r["runs"], strict=True):
        require(trial["build"] == label and trial["exit"] == 0 and end < trial["started"] < trial["ended"],
                "Web series order")
        end = trial["ended"]
        s = trial["result"]
        body = json.dumps(s, indent=2) + "\n"
        require(trial["sha256"] not in seen and hashlib.sha256(body.encode()).hexdigest() == trial["sha256"],
                "Web series result hash")
        seen.add(trial["sha256"])
        require(s["clients"] == 32 and len(s["batches"]) == 97 and s["initial"] == budget["initial_records"]
                and s["matched"] == s["receipts"] == budget["warmup_requests"] + 96 * budget["measured_requests"]
                and s["records"] == s["initial"] + s["matched"] and 0 < s["peak_bytes"] <= budget["peak_host_rss_mib"] << 20
                and 0 < s["growth_bytes"] <= budget["disk_growth_mib"] << 20
                and 0 <= s["shutdown_ms"] <= budget["shutdown_ms"] and s["host_user_ms"] > 0 and s["host_system_ms"] > 0,
                "Web series final state")
        for i, batch in enumerate(s["batches"]):
            n = budget["measured_requests" if i else "warmup_requests"]
            t = batch["elapsed_ns"]
            values = sorted(batch["latencies_ns"])
            require(batch["group"] == i and batch["errors"] == 0 and len(values) == n and type(t) is int
                    and 0 < t <= budget["max_run_seconds"] * 10**9 and sum(values) <= 32 * t
                    and all(type(v) is int and 0 < v <= t for v in values), "Web series timings")
            for p in (95, 99):
                require(values[math.ceil(n * p / 100) - 1] <= budget[f"p{p}_ms"] * 10**6, "Web series latency")
        require(sum(b["elapsed_ns"] for b in s["batches"][1:]) <= s["elapsed_ns"] <= 180 * 10**9,
                "Web series active duration")
        if intervals or "completed_100ms" in s:
            counts = s["completed_100ms"]
            require(len(counts) == s["elapsed_ns"] // 100_000_000 + 1 and
                    all(type(n) is int and n >= 0 for n in counts) and
                    sum(counts) == s["receipts"] - budget["warmup_requests"], "Web series completions")


def web_preparation(r, trials):
    """Validate SQLite statement counters separately from native timings."""
    require(r["schema"] == "fons.web-preparation-trace/v1" and r["instrumented"] is True
            and r["platform"] == "linux/amd64" and r["go"] == "1.26.0" and r["gomaxprocs"] == 4
            and r["tag"] == "fons_web" and r["module"] == "modernc.org/sqlite@v1.61.0"
            and r["columns"] == ["closes", "live_handles_at_close", "SQLITE_STMTSTATUS_RUN",
                                 "SQLITE_STMTSTATUS_REPREPARE"]
            and _recipe(r["inputs"]) == "8d94c318ae07fba92581c69736d317bbcf111d28923acfa5ef41e6c3f15e4ddb",
            "SQLite recompile probe")
    direct = {"consecutive": 0, "interleaved": 0, "guard": 128, "nochange": 128}
    require(set(r["groups"]) == set(trials) == {"shared", "split", "candidate"}, "SQLite trace groups")
    for key, trial in trials.items():
        group = r["groups"][key]
        require(group["source"] == {k: v["after"] for k, v in trial.items()} and
                group["patch"] == _recipe(trial) and re.fullmatch("[0-9a-f]{64}", group["raw_log_sha256"]),
                "SQLite trace sources")
        rows = group["runs"]
        for name, count in direct.items():
            require(rows[name]["INSERT INTO counter VALUES(?,?)"] == [1, 1, 128, count],
                    "SQLite query_only control")
        for mode, writes in (("write", 512), ("mixed", 128), ("read", 0)):
            for c in (1, 8, 32):
                row = rows[mode + str(c)]
                reads = 512 + writes
                require(row["BEGIN"] == row["PRAGMA query_only=ON"] == row["PRAGMA query_only=OFF"]
                        == [reads, reads, reads, 0] and row["COMMIT"][2] == reads + writes
                        and row.get("BEGIN IMMEDIATE", [0, 0, 0])[2] == writes, "Web transaction counts")
                # Counters on the two inserts include one priming write.
                inserts = [v for q, v in row.items() if q.startswith("INSERT INTO ")]
                require(len(inserts) == 2 and inserts[0] == inserts[1], "SQLite receipt and record")
                closes, live, steps, again = inserts[0]
                require(1 <= closes == live <= (4 if key == "shared" else 1) and steps == writes + 1
                        and 0 <= again <= writes and (c != 1 or again == (writes if key == "shared" else 0)),
                        "SQLite prepared insert totals")


def web_startup(r, previous, current):
    """Check redacted observations from two real CLI attempts per program."""
    failure = dict(code="INTERNAL", message="Internal operation failed",
                   reason="request.internal", retry="never", request_id="")
    expected = {}
    for name, app in (("prior", previous), ("candidate", current)):
        before = name == "prior"
        for n in (1, 2):
            expected[f"{name}-{n}"] = dict(
                executable=app["binaries"]["web"]["sha256"], exit=2 if before else 1,
                stdout_bytes=0, one_json_error=None if before else failure, panic=before,
                ownership_unchanged=True, configuration_unchanged=True)
    require(r == expected, "Web startup after owner term exhaustion")


def web_durations(ns, n, elapsed, clients, budget):
    require(type(elapsed) is int and 0 < elapsed <= budget["max_run_seconds"] * 10**9
            and len(ns) == n and all(type(v) is int and 0 < v <= elapsed for v in ns)
            and sum(ns) <= elapsed * clients, "Web client durations")
    values = sorted(ns)
    q = {p: values[math.ceil(n * p / 100) - 1] / 1e6 for p in (50, 95, 99, 100)}
    require(q[95] <= budget["p95_ms"] and q[99] <= budget["p99_ms"], "Web client latency")
    return q


def web_reads(extra, sample, budget):
    groups = [(mode, c, rep, n) for mode in ("read", "mixed") for c in (1, 8, 32)
              for rep in (1, 2, 3) for n in (64, 512)]
    for item, (mode, c, rep, n) in zip(extra["runs"], groups, strict=True):
        require((item["mode"], item["clients"], item["trial"], item["requests"], item["errors"])
                == (mode, c, rep, n, 0), "Web read workload")
        web_durations(item["latencies_ns"], n, item["elapsed_ns"], c, budget)
    writes = sum(n // 4 for mode, _, _, n in groups if mode == "mixed")
    require(extra["seed"] == sample["initial_records"] and extra["additional_writes"] == writes
            and extra["receipts"] == extra["matched"] == writes + sample["committed"]
            and extra["records"] == extra["seed"] + extra["matched"], "Web record and receipt totals")


def web_mix(r, previous, current, inputs, smoke, budget, earlier=None):
    """Check client intervals against the measured Web-only binaries and existing limits."""
    plan = r["plan"]
    order = ["control", "candidate", "candidate", "control", "candidate", "control", "control", "candidate"] * 3
    require(r["schema"] == "fons.workspace-read-mix/v1" and r["calibration"] is False
            and plan["schema"] == "fons.workspace-read-mix-input/v1" and plan["order"] == order
            and plan["baseline"] == previous["commit"] == "ea8577e4134f46c741b38928c6e97106e0577ffb"
            and previous["verdict"] == current["verdict"] == "passed"
            and plan["platform"] == "linux/amd64" and plan["gomaxprocs"] == 4 and plan["go"] == "1.26.0"
            and plan["flags"] == ["-tags", "fons_web", "-trimpath", "-buildvcs=false", "-ldflags=-s -w"]
            and plan["budget_sha256"] == current["budget_sha256"] == previous["budget_sha256"]
            and plan["artifacts"] == previous["artifacts"] == current["artifacts"]
            and plan["client_base_sha256"] == inputs["tests/f2/smoke_test.go"]
            and plan["client_edited_sha256"] == "55ffabaa20ab15e57d174f5cf72e12d8c92baf2efb89b4567074729a84c44cc3"
            and plan["client_sha256"] == "cd88069c4df31e70b439efc6e8a37bc277007e0c4966962c3a0fb75ddc8d9e9e"
            and plan["client_mixed_sha256"] == "90fd89f6b413bbcf8f4f6a475c75d697e83f0152e3c159412517f25b937f4675"
            and _recipe(plan["client_addition"]) == "eaf9bcdc9d8044cc7bdb6f61d29842d09448e669b819aae504b4bb5cd4b6a672",
            "Web read and write comparison inputs")
    require(_recipe(plan["source"]) == "4824a8d3dd826b513800313194b285fdc21579fa04857fabd55287704576c662" and
            all(v["after"] == inputs[k] for k, v in plan["source"].items()), "Web command sources")
    for arm, report in (("control", previous), ("candidate", current)):
        binary = report["binaries"]["web"]
        require(plan["binaries"][arm] == binary["sha256"] and plan["sizes"][arm] == binary["bytes"],
                "Web-only program")

    end = ""
    if earlier is not None:
        require(earlier["plan"] == plan, "changed Web trial inputs")
        end = earlier["runs"][-1]["ended"]
    require(len({row["client_sha256"] for row in r["runs"]}) == len(order), "repeated Web client")
    for i, (arm, row) in enumerate(zip(order, r["runs"], strict=True), 1):
        require(row["sequence"] == i and row["arm"] == arm and row["exit"] == 0
                and row["binary_sha256"] == plan["binaries"][arm] and end < row["started"] < row["ended"]
                and 0 <= row["drift_ns"] < 100000 and 0 <= row["bracket_ns"] < 100000
                and all(re.fullmatch("[0-9a-f]{64}", row[k + "_sha256"])
                        for k in ("client", "smoke", "additional", "log")), "Web trial order")
        end = row["ended"]
        for field in ("additional", "smoke"):
            body = json.dumps(row[field], indent=2) + "\n"
            require(hashlib.sha256(body.encode()).hexdigest() == row[field + "_sha256"],
                    "changed Web workload observations")
        sample = row["smoke"]
        smoke({"web": sample}, plan["budget_sha256"], {"web"})
        require(len(row["batches"]) == 18 and sample["host_user_ms"] > 0 and sample["host_system_ms"] > 0,
                "Web write coverage")
        for j, item in enumerate(row["batches"]):
            batch = sample["measured"][j // 2]
            c = batch["concurrency"]
            name = f"c{c}-r{batch['repetition']}" + ("-warm" if j % 2 == 0 else "")
            n = budget["measured_requests" if j % 2 else "warmup_requests"]
            q = web_durations(item["elapsed_ns"], n, item["window_ns"], c, budget)
            require(item["name"] == name, "Web write batch")
            if j % 2:
                require(batch["elapsed_s"] >= item["window_ns"] / 1e9 and
                        all(batch[f"p{k}_ms"] == q[k] for k in (50, 95, 99)) and
                        batch["max_ms"] == q[100], "Web write quantiles")
        web_reads(row["additional"], sample, budget)


def client_trial(r, previous, measured, inputs, smoke, runs=24, writer=False):
    order = (ORDER + ORDER[2:] + ORDER[:2]) * 3
    profiles = {"web"} if writer else {"web", "postgres-local"}
    schema = "fons.web-writer-trial/v1" if writer else "fons.standalone-client/v1"
    pattern = "^TestNativeSmoke$/^web$" if writer else "^TestNativeSmoke$/^(web|postgres-local)$"
    require(r["schema"] == schema and r["complete"] is True and r["platform"] == "linux/amd64" and
            r["command"] == ["go", "test", "-count=1", "-p", "1", "-tags", "fons_web,fons_data",
                             "-timeout", "25m", "-run", pattern, "-overlay=<overlay>", "./tests/f2"] and
            _recipe(r["overlay"]) == "054ec7bc3be1428699e51230a240937b319f120b04485480d32d313e2d7a2d6f" and
            r["observed_go_test_sha256"] == "55ffabaa20ab15e57d174f5cf72e12d8c92baf2efb89b4567074729a84c44cc3" and
            r["tags"] == "fons_web,fons_data" and r["go"] == "1.26.0" and
            r["order"] == [run["build"] for run in r["runs"]] == order[:runs] and
            r["observer_sha256"] == inputs["tests/f3/wake.py"] and
            r["go_test_sha256"] == inputs["tests/f2/smoke_test.go"] and
            r["budget_sha256"] == inputs["tests/f2/budget.json"] == measured["budget_sha256"] and
            r["artifacts"] == measured["artifacts"] and measured["commit"] == BEFORE_KEEPER and
            r["observer"] == dict(device="vda", wake_ns=2000000, wake_cut_ns=10000000, block_ms=10,
                                  write_ms=20, flush_ms=10, cpu_ms=20), "client observer inputs")
    if writer:
        source = "internal/workspace/without_data.go"
        require(r["commits"] == dict.fromkeys(("previous", "candidate"), BEFORE_KEEPER) and
                r["changed_file"] == source and r["source_sha256"] == inputs[source] and
                _recipe(r["patch"]) == "5872a5ab7cfa9685ad6f54bad5d5e1bbddbdbd03bb9790eddc74fe8751b8b53e" and
                r["patch_sha256"] == "612b4dc110b99b3e9cae41633a554b66e36b35de7fef8c5818529fdfbdc9f33b" and
                r["binaries"]["previous"] == {"web": measured["binaries"]["web"]["sha256"]} and
                r["binaries"]["candidate"] == {"web": "dd42db5419c8fb62dab6716b550d7b82fa4126ce0dfe891c0c23f3ca5d703281"},
                "experimental writer build")
    else:
        for name, native in (("previous", previous), ("candidate", measured)):
            require(r["commits"][name] == native["commit"] and r["binaries"][name] ==
                    {k: native["binaries"][k]["sha256"] for k in ("web", "data", "full")},
                    "client measurement binary")
    last = ""
    for run in r["runs"]:
        require(last < run["started_at"] < run["finished_at"] and
                0 <= run["bracket_ns"] < 100000 and 0 <= run["drift_ns"] < 100000 and
                set(run["batches"]) == profiles, "client sample scope")
        last = run["finished_at"]
        smoke(run["profiles"], r["budget_sha256"], profiles)
        for name, batches in run["batches"].items():
            require(len(batches) == 18, "client measurement coverage")
            for i, batch in enumerate(batches):
                result = run["profiles"][name]["measured"][i // 2]
                prefix = f'c{result["concurrency"]}-r{result["repetition"]}'
                require(batch["name"] == (prefix if i % 2 else prefix+"-warm"), "client batch order")
                _client_batch(batch, result if i % 2 else None)


def keeper_trial(report, native, prior_inputs, inputs):
    """Only the dedicated ownership query differs between these two trees."""
    name = "internal/storage/postgres/store.go"
    order = ORDER + ORDER[2:] + ORDER[:2]
    runs = report["runs"]
    require(report["schema"] == "fons.keeper-trial/v1" and report["complete"] is True and
            report["baseline"] == BEFORE_KEEPER and report["platform"] == "linux/amd64" and
            report["budget_sha256"] == native["budget_sha256"] and report["initial"] == 10000 and
            report["driver_sha256"] == prior_inputs["tests/f3/compare_workspace.py"] and
            _recipe(report["source_edits"]) == "a722860ce98024c87d0e1c31a3801e07868bb8079f557a572a8be1f405a48b2f" and
            _recipe(report["stage_overlay"]) == "17730aa4a61543f24cdb5003ce5774e953e525e8a48248bcb2ab988ca474244b" and
            report["changed_file"] == name and prior_inputs[name] != inputs[name] and
            report["hashes"] == {"source": prior_inputs[name], "candidate": inputs[name]} and
            report["order"] == [run["build"] for run in runs] == order, "keeper trial builds")
    groups = [(n, f"c{n}-r{k+1}") for n in (1, 8, 32) for k in range(3 if n == 1 else 24)]
    counts = {"seed": 10000, "c1": 672, "c8": 5376, "c32": 5376}
    for run in runs:
        rows = run["load"]
        require(run["profile"] == "postgres" and run["effects"] == 21424 and
                run["rejected_bytes"] == [65536, 1048576] and run["seed"]["requests"] == 10000 and
                all(run["shutdown"][k] == 0 for k in ("sessions", "streams", "workers")) and
                [(s["concurrency"], s["name"]) for s in rows] == groups and
                all(s["requests"] == 192 for s in rows) and set(run["phases"]) == {*counts, "drain"},
                "keeper trial load")
        http_rates([run["seed"], *rows])
        wake_intervals(run, device=True)
        probes = waits = checks = 0
        for name, phase in run["phases"].items():
            stats = phase["timings"]
            check_timings(stats)
            probes += stats["keeper_io"]["count"]
            waits += stats["keeper_wait"]["count"]
            checks += stats["verify"]["count"]
            if name == "drain":
                continue
            require(all(stats[k]["count"] == counts[name] for k in (
                "invoke", "operation", "publish_wait", "publisher", "sequence", "cache",
                "stream_after_receipt", "through_commit")) and
                stats["receipt"]["count"] == 3*counts[name], "keeper trial command coverage")
            bucket = [run["seed"]] if name == "seed" else [s for s in rows if name == f'c{s["concurrency"]}']
            worst = max(bucket, key=lambda s: s["p99_ms"])
            rank = phase["slowest_p99"]
            stages = ("admission", "begin", "commit", "operation", "receipt", "sequence", "verify", "publish_wait")
            require(rank["batch"] == worst["name"] and rank["http"] == worst["p99_ms"] and
                    0 <= rank["cache"] <= rank["invoke"] <= rank["http"] + .001 and
                    0 <= min(rank["keeper_io"], rank["keeper_wait"]) and
                    0 < rank["keeper_io"] + rank["keeper_wait"] <= rank["verify"] and
                    all(rank[k] >= 0 for k in stages) and sum(rank[k] for k in stages) <= rank["invoke"],
                    "keeper trial percentile")
        require(checks == waits and 0 < probes < waits, "keeper query coverage")


def postgres_media(r, base, cluster):
    # The second image must use the same guest, probe and Redis, plus the
    # same server and initializer as the independent native crash test.
    require(r["schema"] == "fons.media-postgres/v3" and r["complete"] and r["disk_mib"] == 384
            and r["postgres"] == "17.12" and all(r[k]==base[k] for k in
              ("sha256","redis_runtime","accel","filesystem","kernel","qemu")), "PostgreSQL guest inputs")
    files, libs = r["postgres_files"], r["postgres_runtime"]
    server = "usr/lib/postgresql/17/bin/postgres"
    require(set(files) == {server, "initdb", "usr/share/zoneinfo/UTC",
                           "usr/share/postgresql/17/timezonesets/Default"}
            and files[server] == cluster["binaries"]["postgres"]
            and files["initdb"] == cluster["binaries"]["initdb"]
            and libs and not set(libs).intersection(r["redis_runtime"])
            and all(re.fullmatch(r"[a-zA-Z0-9_+.-]+", k) for k in libs)
            and all(re.fullmatch("[a-f0-9]{64}", v) for v in (files | libs).values()), "PostgreSQL runtime")
    stops = ("ack", "stage/extra", "commit/extra", "commit/primary", "facts",
             "before-bootstrap", "bootstrap-published")
    failures = ("rotated", "commit/extra", "precheck/extra", "precheck/primary")
    expected = [("pg-" + p, "stop") for p in stops] + [("pg-" + p, "eio") for p in failures]
    require([(c["point"], c["fault"]) for c in r["cases"]] == expected, "missing PostgreSQL cut")
    check_canaries(r)
    seed = r["seed"]
    require(seed["writes"] and seed["flushes"] and not seed["refused"], "PostgreSQL seed")
    for case in r["cases"]:
        point, fault = case["point"], case["fault"]
        cut, boot = case["interrupt"], case["inspect"]
        require(all(0 < b["writes"] and 0 < b["flushes"] and 0 <= b["refused"] <= b["writes"]
                    for b in (cut, boot)) and not boot["refused"], "guest disk status")
        if fault == "stop":
            require(cut["volatile"] and not cut["refused"] and "result" not in cut, "uncut PostgreSQL guest")
        else:
            slot = "primary" if point in ("pg-precheck/primary", "pg-commit/extra") else "extra"
            outcome = ("commit", "COMMIT_UNKNOWN", "workspace.commit", "reconcile")
            if point.startswith("pg-precheck/"):
                outcome = ("check", "NOT_READY", "recovery.sql-session", "after-change")
            require(cut["refused"] and cut["slot"] == slot and
                    (cut["boundary"], cut["result"], cut["reason"], cut["retry"]) == outcome,
                    "wrong target or SQL failure boundary")
        published = point == "pg-bootstrap-published"
        facts = published or point in ("pg-facts","pg-before-bootstrap")
        primary = facts or point == "pg-commit/primary"
        extra = primary or point in ("pg-commit/extra", "pg-precheck/primary")
        require(boot["wal"] and boot["retry"] and boot["later"] == (point == "pg-ack")
                and boot.get("staged_receipt", False) == facts
                and (boot["primary"], boot["extra"], boot["facts"], boot["published"])
                == (primary, extra, facts, published), "durable SQL and fact state")
