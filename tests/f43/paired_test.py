"""Fail closed on missing, repeated or misattributed measurements."""

from copy import deepcopy
import json
from pathlib import Path
import sys
import tempfile
import unittest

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
