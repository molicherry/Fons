"""Fail closed on missing, repeated or misattributed measurements."""

from copy import deepcopy
from datetime import datetime, timezone
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "f3"))
import compare_data as paired


class PairTest(unittest.TestCase):
    def test_observation_only(self):
        log = (b"   smoke_test.go:201: c32-r1 n=192 c=32 p95=1396.22ms p99=1454.95ms t=3.60s errors=map[]\n"
               b"   smoke_test.go:205: smoke budget exceeded\n")
        self.assertEqual(paired.timing_failure(log),
                         dict(batch="c32-r1", count=192, concurrency=32, p95_ms=1396.22, p99_ms=1454.95,
                              elapsed_s=3.60, errors=0))
        self.assertIsNone(paired.timing_failure(log.replace(b"map[]", b"map[error:1]")))
        self.assertIsNone(paired.timing_failure(log.replace(b"smoke budget exceeded", b"receipt mismatch")))
        self.assertIsNone(paired.timing_failure(log.splitlines()[0]))

    def test_wal(self):
        def iso(s):
            return datetime.fromtimestamp(s, timezone.utc).isoformat()

        def snap(seconds):
            return dict(observed_us=seconds * 1_000_000, server_us=10, reset_us=0,
                        **{k: 5 * seconds for k in paired.paired_wal.COUNTERS})

        rows = []
        for index, (i, build, profile) in enumerate(paired.ORDER):
            t = 10*index + 1
            rows.append(dict(iteration=i, build=build, profile=profile, started=iso(t+1), ended=iso(t+2),
                             wal=[snap(t), snap(t+3)]))
        report = dict(started=iso(0), ended=iso(1000), runs=rows)
        report["wal"] = paired.paired_wal.summary(report)
        self.assertEqual(paired.paired_wal.verify(report)["medians"]["postgres-web"]["candidate"]["syncs"], 15)
        for index, edit in [(0, dict(records=-1)), (2, dict(writes=True)), (4, dict(server_us=11)),
                            (8, dict(observed_us=82_000_000)), (9, dict(reset_us=1)),
                            (50, dict(syncs=0)), (99, dict(sync_us=1)), (97, dict(extra=1))]:
            changed = deepcopy(report)
            changed["runs"][index]["wal"][1].update(edit)
            with self.assertRaisesRegex(ValueError, "WAL"):
                paired.paired_wal.verify(changed)
        with self.assertRaisesRegex(ValueError, "WAL summary"):
            paired.paired_wal.verify(dict(report, wal={}))
        with patch.dict("os.environ", FONS_TEST_PG="postgres:///production"), patch("subprocess.run") as run:
            with self.assertRaisesRegex(ValueError, "local WAL fixture"):
                paired.paired_wal.snapshot()
            run.assert_not_called()

    def test_complete_series(self):
        # Parser fixture only. Isolate the identity, ordering and summary
        # checks from the existing F2 timing and effect validator.
        path = paired.parent("mainline")
        parent = paired.read(path)
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        path2 = Path(temp.name) / "candidate.json"
        path2.write_text(json.dumps(dict(parent, commit="1"*40)))
        sha = paired.digest(path)
        hashes = {build: parent["binaries"]["full"]["sha256"] for build in ("previous", "candidate")}
        runs = []
        for index, (i, build, profile) in enumerate(paired.ORDER):
            result = deepcopy(parent["smoke"][profile])
            result["measured"][0]["elapsed_s"] += index / 1e6
            runs.append(dict(iteration=i, build=build, profile=profile, exit=0,
                             started=2*index, ended=2*index+1, result=result))
        report = dict(runs=runs, started=0, ended=200, previous=parent["commit"], candidate="1"*40,
                      previous_f2_sha256=sha, f2_sha256=paired.digest(path2), artifacts=parent["artifacts"], binaries=hashes,
                      budget_sha256=parent["budget_sha256"], client_sha256=paired.MAINLINE_CLIENT, gomaxprocs=4,
                      schema="fons.full-http-series/v1", verdict="passed", summary=paired.summary(runs))

        def verify(**kwargs):
            paired.validate(dict(report, **kwargs), "mainline", path2, lambda *_: None)

        verify()
        with self.assertRaisesRegex(ValueError, "missing WAL"):
            paired.validate(report, "mainline", path2, lambda *_: None, require_wal=True)
        self.assertEqual(len(runs), 100)
        self.assertEqual(len({tuple(g) for g in list(paired.orders())[1:]}), 24)
        self.assertEqual(report["summary"]["sqlite-web"]["32"]["candidate"]["rates"]["samples"], 72)
        for change in (dict(runs=runs[:-1]), dict(verdict="failed"), dict(summary={}),
                       dict(client_sha256="f"*64), dict(runs=[dict(runs[0], exit=1), *runs[1:]]),
                       dict(runs=[dict(runs[0], result=runs[1]["result"]), *runs[1:]])):
            with self.assertRaises(ValueError):
                verify(**change)


if __name__ == "__main__":
    unittest.main()
