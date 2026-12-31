"""Optional cluster counters around the existing mainline HTTP comparison."""

from datetime import datetime, timedelta
import json
import os
import re
import statistics
import subprocess

from compare_workspace import check


COUNTERS = ("records", "bytes", "writes", "syncs", "write_us", "sync_us")
IDENTITY = ("server_us", "reset_us")
FIELDS = ("observed_us", *IDENTITY, *COUNTERS)
# No client identities, query text, database names or paths in observations.
QUERY = """
SELECT (extract(epoch FROM clock_timestamp()) * 1000000)::bigint,
       (extract(epoch FROM pg_postmaster_start_time()) * 1000000)::bigint,
       coalesce((extract(epoch FROM stats_reset) * 1000000)::bigint, 0),
       wal_records, wal_bytes, wal_write, wal_sync,
       round(wal_write_time * 1000)::bigint, round(wal_sync_time * 1000)::bigint
FROM pg_catalog.pg_stat_wal
WHERE current_setting('server_version_num') = '170012'
  AND current_setting('track_wal_io_timing') = 'on'
  AND current_setting('fsync') = 'on'
  AND current_setting('full_page_writes') = 'on'
  AND current_setting('synchronous_commit') = 'on'
  AND current_setting('wal_sync_method') = 'fdatasync'
  AND NOT pg_is_in_recovery()
"""


def snapshot():
    # Limit this opt-in to the credential-free, local fixture used by F3.
    fixture = os.environ.get("FONS_TEST_PG", "")
    check(re.fullmatch(r"postgres:///postgres\?host=/[a-zA-Z0-9._/-]+&sslmode=disable", fixture)
          and not os.getenv("PGHOSTADDR") and not os.getenv("PGSERVICE"), "expected local WAL fixture")
    p = subprocess.run(["psql", "-XAtqw", "-v", "ON_ERROR_STOP=1", "-d", fixture, "-c", QUERY],
                       timeout=10, capture_output=True)
    raw = p.stdout.strip().split(b"|")
    check(p.returncode == 0 and len(raw) == len(FIELDS) and all(s.isdigit() for s in raw),
          "expected durable PostgreSQL 17.12 with track_wal_io_timing enabled")
    return dict(zip(FIELDS, map(int, raw), strict=True))


def timestamp(value):
    t = datetime.fromisoformat(value)
    check(t.utcoffset() == timedelta(0), "expected UTC HTTP time")
    return round(t.timestamp() * 1_000_000)


def summary(report):
    """Retain both snapshots. Never treat cluster sync counts as application commits."""
    samples = {}
    last = None
    for row in report["runs"]:
        observations = row.get("wal")
        check(isinstance(observations, list) and len(observations) == 2, "missing WAL samples")
        before, after = observations
        for point in observations:
            check(isinstance(point, dict) and set(point) == set(FIELDS)
                  and all(type(v) is int and 0 <= v < 1 << 63 for v in point.values())
                  and 0 < point["server_us"] <= point["observed_us"]
                  and point["reset_us"] <= point["observed_us"], "invalid WAL fields")
            if last:
                check(all(point[k] == last[k] for k in IDENTITY)
                      and all(point[k] >= last[k] for k in COUNTERS)
                      and point["observed_us"] > last["observed_us"], "WAL reset, restart or out-of-order sample")
            last = point
        check(timestamp(report["started"]) <= before["observed_us"] <= timestamp(row["started"])
              < timestamp(row["ended"]) <= after["observed_us"] <= timestamp(report["ended"]),
              "WAL interval does not enclose HTTP process")
        delta = {k: after[k] - before[k] for k in COUNTERS}
        check(min(delta.values()) > 0, "inactive WAL counters")
        if row["iteration"]:
            samples.setdefault(row["profile"], {}).setdefault(row["build"], []).append(delta)

    result = {}
    for profile, arms in samples.items():
        result[profile] = {}
        for build, rows in arms.items():
            check(len(rows) == 24, "missing WAL intervals")
            result[profile][build] = {k: statistics.median(r[k] for r in rows) for k in COUNTERS}
    return dict(scope="cluster including setup and teardown", track_wal_io_timing=True, medians=result)


def verify(report):
    expected = summary(report)
    check(json.dumps(report.get("wal"), sort_keys=True) == json.dumps(expected, sort_keys=True), "WAL summary")
    return expected
