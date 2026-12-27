"""Rebuild the pinned F2 query extension. Review only the resulting measurements."""

import hashlib
import json
import statistics as st
import subprocess

from compare_web import FLAGS, read, run
from compare_workspace import ROOT, archive, check, digest
from review_diagnostics import WEB_SERIES_ORDER, web_reads
from summarize_writes import quantile, spread

SCHEMA = "fons.paired-web-reads/v1"
CLIENT = "cd88069c4df31e70b439efc6e8a37bc277007e0c4966962c3a0fb75ddc8d9e9e"
ORDER = [(i, arm, "web") for i, arms in enumerate((WEB_SERIES_ORDER[:2], WEB_SERIES_ORDER,
                                                   WEB_SERIES_ORDER)) for arm in arms]


def build_client(root, env):
    """Use only immutable historical inputs. Never build anything from a submitted report."""
    history = ROOT / "docs/evidence/f3"
    writer = history / "amd64-stability-20261225/diagnostics/web-writer-trial.json"
    mixed = history / "amd64-recovery-20261226/diagnostics/web-mixed.json"
    check(digest(writer) == "d717ccdc78b664232ac513568adcf1b1b66a81b9751948f78114dcad0fae25b6" and
          digest(mixed) == "ef94d7373e18f2c852bf2e6d3dbd92082a7dfd34c628403b1339bce0e85f51d2", "test recipe")
    plan = read(mixed)["plan"]
    source = root / "read-source"
    archive(source, plan["baseline"])
    test = source / "tests/f2/smoke_test.go"
    check(digest(test) == plan["client_base_sha256"], "smoke source")
    body = test.read_text()
    for old, new in read(writer)["overlay"]:
        check(body.count(old) == 1, "client instrumentation")
        body = body.replace(old, new)
    test.write_text(body)
    check(digest(test) == plan["client_edited_sha256"], "recorded client")
    subprocess.run(["git", "apply", "--whitespace=nowarn", "-"], cwd=source,
                   input=plan["client_addition"], text=True, check=True)
    check(digest(test) == plan["client_mixed_sha256"], "mixed source")
    client = root / "client"
    run(source, ["go", "test", "-c", *FLAGS, "-vet=off", "-tags", "fons_web,fons_data",
                 "-o", client, "./tests/f2"], env)
    check(digest(client) == CLIENT == plan["client_sha256"], "mixed client binary")
    return client


def verify(row, budget):
    for key in ("result", "additional"):
        raw = json.dumps(row[key], indent=2) + "\n"
        check(hashlib.sha256(raw.encode()).hexdigest() == row[key + "_sha256"], "Web read timings")
    web_reads(row["additional"], row["result"], budget)


def summary(rows):
    """Pool the 512-request batches only. Keep both calibration and warm-ups for review."""
    results = {}
    for mode in ("read", "mixed"):
        cases = results[mode] = {}
        for clients in (1, 8, 32):
            entry = cases[str(clients)] = {}
            runs = {}
            for arm in ("previous", "candidate"):
                groups = [[b for b in r["additional"]["runs"] if b["mode"] == mode and
                           b["clients"] == clients and b["requests"] == 512]
                          for r in rows if r["iteration"] and r["build"] == arm]
                rates = [[512e9 / b["elapsed_ns"] for b in group] for group in groups]
                times = [[v for b in group for v in b["latencies_ns"]] for group in groups]
                runs[arm] = [(st.harmonic_mean(a), quantile(t, .99)) for a, t in zip(rates, times, strict=True)]
                pooled = [t for group in times for t in group]
                entry[arm] = dict(calls_per_second=st.harmonic_mean(v for a in rates for v in a),
                                  rates=spread(rates), requests=len(pooled),
                                  p99_ms=quantile(pooled, .99) / 1e6, maximum_ms=max(pooled) / 1e6)
            pairs = list(zip(runs["previous"], runs["candidate"], strict=True))
            entry["faster"] = sum(a[0] < b[0] for a, b in pairs)
            entry["lower_p99"] = sum(a[1] > b[1] for a, b in pairs)
    return results
