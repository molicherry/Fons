"""Validate paired workload and media records alongside native F3 evidence."""
import math
import re

PRIOR = "3c13bccdaf9a6fa00e0d6ad626894e5a69ee24fa"
ORDER = ["previous", "candidate", "candidate", "previous"]
INTERIM = "1478e693fab8f316e5a274c372c3f14065f42321"


def require(condition, message):
    if not condition:
        raise ValueError(message)


def media(r, native):
    require(r["schema"] == "fons.media/v1" and r["complete"] and r["accel"] == "tcg" and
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
                    and reboot.get("damaged_rejected", False) == (point == "redis-published"),
                    "fact recovery")
        else:
            require(not reboot["reuse"], "reused joint target")


def restart(r, commit, host, redis):
    hashes = r["binaries"]
    require(r["schema"] == "fons.postgres-restart/v1" and r["commit"] == commit and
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
        "restarts=8 verified_source=true fresh_restore=true",
    ]
    name = "TestRecoveryPostgresCrash"
    subs = [name + "/" + s.split()[0].split("=")[1] for s in steps[2:-1]]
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
        require(row["errors"] == 0 and 0 < row["p50_ms"] <= row["p95_ms"] <= row["p99_ms"]
                <= 3000 and row["seconds"] > 0 and row["throughput_rps"] == row["requests"]/row["seconds"],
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


def http_samples(run, candidate):
    phases = run["phases"]
    require(set(phases) == {"seed", "c1", "c8", "c32", "drain"}, "paired phases")
    fields = {"operation", "admission", "verify", "begin", "receipt", "sequence", "commit"}
    if candidate:
        fields.add("publish_wait")
    loads = {s["name"]: s for s in [run["seed"], *run["load"]]}
    names = [f"c{n}-r{r}" for n in (1, 8, 32) for r in (1, 2, 3)]
    require(list(loads) == ["seed", *names], "missing measured batch")
    for key, phase in phases.items():
        timings = phase["timings"]
        require(0 < phase["seconds"] < math.inf and timings, "phase time")
        check_timings(timings)
        tails = phase["tails_ms"]
        if key == "drain":
            require(not tails, "unexpected client activity")
            continue
        count = 10000 if key == "seed" else 672
        require(timings["operation"]["count"] == timings["invoke"]["count"] ==
                timings["sequence"]["count"] == timings["cache"]["count"] == count and
                timings["receipt"]["count"] == 3*count, "timing coverage")
        require(("publish_wait" in timings) == candidate, "unexpected publisher limit")
        if candidate:
            require(timings["publish_wait"]["count"] == count, "publisher timing coverage")
        batches = ({"seed"} if key == "seed" else
                   {f"{key}-r{n}{suffix}" for n in (1, 2, 3) for suffix in ("", "-warm")})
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
