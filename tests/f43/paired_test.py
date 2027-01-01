"""Fail closed on missing, repeated or misattributed measurements."""

from copy import deepcopy
from datetime import datetime, timezone
import json
import runpy
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "f3"))
import compare_data as paired
import compare_workspace as workspace


class PairTest(unittest.TestCase):
    def test_commit_coverage(self):
        self.assertEqual(workspace.REVIEW["MAINLINE"], paired.HTTP_BASELINES["mainline"][0])
        check = workspace.REVIEW["record_commits"]

        def rows(total, sizes):
            return {"commit": {"count": total},
                    **{f"record_commit_{k}": {"count": n} for k, n in sizes.items()}}

        check("c32", rows(12, {1: 10}), 10, 1)
        check("c8", rows(4, {1: 1, 2: 1, 3: 1, 4: 1}), 10, 4)
        check("c8", rows(3, {1: 2, 6: 1}), 8, 6)
        check("c32", rows(2, {5: 2}), 10, 6)
        for counts, total, phase, limit in (
            ({}, 12, "seed", 4), ({4: 2}, 10, "c32", 4), ({5: 2}, 12, "c8", 4),
            ({1: 2, 4: 2}, 4, "c1", 6), ({1: 2, 4: 2}, 4, "c32", 1),
            ({1: 2, 4: 2}, 3, "c32", 4), ({1: 10, 4: 0}, 12, "c32", 4),
            ({1: True, 3: 3}, 4, "c32", 4), ({4: 1, 6: 1}, 2, "c8", 4),
            ({3: 1, 7: 1}, 2, "c8", 6), ({1: 10}, 10, "c1", True),
        ):
            with self.assertRaisesRegex(ValueError, "COMMIT"):
                check(phase, rows(total, counts), 10, limit)

    def test_commit_limit_uses_measured_sources(self):
        files = ["internal/core/write_group.go", "internal/storage/postgres/commit_pressure.go"]
        for size, expected in enumerate((1, 4, 6)):
            with patch.object(workspace.subprocess, "check_output", return_value="\n".join(files[:size])) as git:
                self.assertEqual(workspace.commit_limit("a"*40), expected)
                self.assertIn("a"*40, git.call_args.args[0])
        with self.assertRaisesRegex(ValueError, "revision"):
            workspace.commit_limit("HEAD")

    def test_cpu_intervals(self):
        check = workspace.REVIEW["check_cpu"]
        second = 1_000_000_000
        rows = [[-1, second, 400, 0], [second, second * 2, 381, 48]]
        check(rows, second * 2)
        for index, key, value in [(0, 0, 1), (0, 2, 0), (1, 0, second+1), (1, 3, -1),
                                   (1, 3, True), (1, 3, 382), (1, 1, second*2-200_000_000)]:
            edited = deepcopy(rows)
            edited[index][key] = value
            with self.assertRaisesRegex(ValueError, "CPU"):
                check(edited, second * 2)

    def test_group_overlay(self):
        # Both the short and instrumented HTTP drivers must find the actual
        # hooks. This test touches temporary copies only.
        for timed in (False, True):
            with tempfile.TemporaryDirectory() as tmp:
                path = workspace.overlay(workspace.ROOT, Path(tmp), timed, False, timed, "disk" if timed else None)
                files = json.loads(path.read_bytes())["Replace"]
                patched = {Path(k).name: Path(v).read_text() for k, v in files.items()}
                self.assertIn("phaseprobe.Share(", patched["write_group.go"])
                self.assertIn("shareStage(", patched["probe.go"])
                self.assertEqual(patched["transaction.go"].count("phaseprobe.Record("), 1)
                self.assertEqual("phaseprobe.Each(" in patched["transaction.go"], timed)
                self.assertEqual('"incomplete_drain"' in patched["endurance_test.go"], timed)
                self.assertIn('"receipt"', patched["operation_read.go"])

    def test_chronological_phases(self):
        import endurance

        ms = 1_000_000
        row = dict(phases={k: {"seconds": 1} for k in ("c1", "c32", "c8", "drain", "seed")},
                   clock=dict(cpu_ticks=[[100*ms, 200*ms, 40, 5], [950*ms, 1050*ms, 43, 4],
                                         [4001*ms, 4101*ms, 20, 1], [4200*ms, 4300*ms, 39, 8]],
                              stages=[["c32", "publish_wait", 3010*ms, 175*ms],
                                      ["c32", "commit", 2980*ms, 40*ms]]))
        self.assertEqual(endurance.phase_ticks(row),
                         dict(seed=(40, 5), c1=(0, 0), c8=(0, 0), c32=(0, 0), drain=(39, 8)))
        for bad in (["c8", "publish_wait", 3010*ms, 175*ms],
                    ["c1", "record_commit_1", 1990*ms, 40*ms],
                    ["drain", "record_commit_2", 4200*ms, 18*ms]):
            edited = deepcopy(row)
            edited["clock"]["stages"].append(bad)
            with self.assertRaisesRegex(ValueError, "outside its phase"):
                endurance.phase_ticks(edited)

    def test_timing_inventory_is_separate(self):
        import endurance

        with tempfile.TemporaryDirectory() as tmp:
            base = Path(tmp)
            for name in endurance.TIMINGS:
                data = dict(endurance.SERVICES, track_wal_io_timing="on") if name == "postgres.json" else {}
                (base / name).write_text(json.dumps(data))
            row = dict(schema="fons.linux-timings/1", measured="a"*40, run=1, attempt=2, exit=0,
                       machine="x86_64", network="none", python="3.12.0", cc="14.2.0", clean=True,
                       distribution="Debian GNU/Linux 13", device="sda",
                       files={k: workspace.digest(base / k) for k in endurance.TIMINGS})
            (base / "run.json").write_text(json.dumps(row))
            args = base, row["measured"], 1, 2
            with patch.object(endurance, "native_review", side_effect=AssertionError):
                self.assertEqual(endurance.inventory(*args, timings=True), row)
            (base / "run.json").write_text('{"run":1,' + json.dumps(row)[1:])
            with self.assertRaisesRegex(ValueError, "duplicate"):
                endurance.inventory(*args, timings=True)
            for patch_row in ({"run": True}, {"attempt": 2.0}, {"exit": False}):
                (base / "run.json").write_text(json.dumps(row | patch_row))
                with self.assertRaisesRegex(ValueError, "identity"):
                    endurance.inventory(*args, timings=True)
            (base / "run.json").write_text(json.dumps(row))
            with self.assertRaisesRegex(ValueError, "input files"):
                endurance.inventory(*args)
            (base / "clock.json").write_text("[]")
            with self.assertRaisesRegex(ValueError, "bytes"):
                endurance.inventory(*args, timings=True)

    def test_processor_inventory_is_separate(self):
        import endurance

        with tempfile.TemporaryDirectory() as tmp:
            base = Path(tmp)
            for name in endurance.PROCESSORS:
                path = base / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("{}")
            row = dict(schema="fons.linux-processors/1", measured="a"*40, run=1, attempt=2, exit=0,
                       machine="x86_64", network="none", python="3.12.0", cc="14.2.0", clean=True,
                       distribution="Debian GNU/Linux 13",
                       files={k: workspace.digest(base / k) for k in endurance.PROCESSORS})
            (base / "run.json").write_text(json.dumps(row))
            args = base, row["measured"], 1, 2
            self.assertEqual(endurance.inventory(*args, processors=True), row)
            for opts in ({}, dict(timings=True), dict(timings=True, processors=True), dict(waves=True)):
                with self.assertRaises(ValueError):
                    endurance.inventory(*args, **opts)
            with self.assertRaises(ValueError):
                endurance.inventory(*args, processors=True, waves=True)
            observed = row | dict(schema="fons.linux-processor-waves/1", device="vda")
            (base / "run.json").write_text(json.dumps(observed))
            self.assertEqual(endurance.inventory(*args, processors=True, waves=True), observed)
            with self.assertRaises(ValueError):
                endurance.inventory(*args, processors=True)
            (base / "run.json").write_text(json.dumps(observed | dict(device="../other")))
            with self.assertRaises(ValueError):
                endurance.inventory(*args, processors=True, waves=True)
            (base / "run.json").write_text(json.dumps(row))
            (base / "processors-extended.json").write_text("[]")
            with self.assertRaisesRegex(ValueError, "bytes"):
                endurance.inventory(*args, processors=True)
            (base / "processors-extended.json").unlink()
            with self.assertRaisesRegex(ValueError, "input files"):
                endurance.inventory(*args, processors=True)

    def test_processor_pins(self):
        import endurance

        root = endurance.ROOT / "docs/evidence/f3/amd64-preview-20261227/linux"
        base, reference = (endurance.read(root / name) for name in ("f1.json", "f2a.json"))
        revision = reference["commit"]
        endurance.processor_inputs(base, reference, reference, revision)
        for field, value in (("dirty", True), ("base_commit", "a"*40), ("tests", dict(passed=0))):
            with self.assertRaisesRegex(ValueError, "F1"):
                endurance.processor_inputs(base | {field: value}, reference, reference, revision)
        for path, value in [(("recovery", "previous_binary"), ""),
                            (("binaries", "processors", "sha256"), "0"*64),
                            (("abi", "guest_sha256"), "0"*64),
                            (("commands", 1, "exit_code"), False),
                            (("commands",), reference["commands"][1:]),
                            (("performance", "release_pins"), {}),
                            (("previous_performance", "exported_pins_match"), False)]:
            edited = deepcopy(reference)
            item = edited
            for key in path[:-1]:
                item = item[key]
            item[path[-1]] = value
            with self.subTest(path=path), self.assertRaises(ValueError):
                endurance.processor_inputs(base, edited, reference, revision)

    def test_invocation_budgets(self):
        import endurance

        root = endurance.ROOT / "docs/evidence/f3/amd64-preview-20261227/linux"
        base, reference = (endurance.read(root / name) for name in ("f1.json", "f2a.json"))
        abi = runpy.run_path(str(endurance.ROOT / "tests/f2a/abi.py"))
        limits = endurance.read(endurance.ROOT / "tests/f1/budgets.json")["thresholds"]
        costs = deepcopy(reference["invocation_costs"])

        def review():
            abi["review_invocations"](costs)
            parent = reference | dict(invocation_costs=costs)
            endurance.processor_inputs(base, parent, reference, reference["commit"])

        row = costs["wasm3"]["rows"][0]
        row.update(p95_ns=limits["p95_ms"]*10**6, p99_ns=limits["p99_ms"]*10**6,
                   calls_per_second=limits["throughput_per_second"])
        review()
        for field, value in [("p95_ns", row["p95_ns"]+1), ("p99_ns", row["p99_ns"]+1),
                             ("calls_per_second", row["calls_per_second"]-0.01)]:
            with self.subTest(field=field), patch.dict(row, {field: value}):
                self.assertIs(abi["invocation_verdicts"](costs)["wasm3"], False)
                self.assertIs(costs["wasm3"]["passed"], True)
                with self.assertRaisesRegex(ValueError, "invocation budget"):
                    review()

        for field, value in [("workers", True), ("errors", False), ("errors", 1), ("calls", 0),
                             ("calls_per_second", float("inf")), ("calls_per_second", float("nan"))]:
            with self.subTest(field=field, value=value), patch.dict(row, {field: value}):
                with self.assertRaises(ValueError):
                    review()
        for flag in (1, False):
            with patch.dict(costs["go1"], passed=flag), self.assertRaises(ValueError):
                review()
        with patch.dict(costs["wasm1"]["cold"][0], compile_us=0), self.assertRaises(ValueError):
            review()
        with patch.dict(costs["wasm1"], guest_pin="sha256:"+"0"*64):
            with self.assertRaises(ValueError):
                review()
            with patch.dict(costs["wasm3"], guest_pin=costs["wasm1"]["guest_pin"]):
                with self.assertRaisesRegex(ValueError, "guest"):
                    review()
        with patch.dict(costs["go3"], max_rss_kib=limits["max_rss_kib"]+1), self.assertRaises(ValueError):
            review()
        rows = costs["go3"]["rows"]
        for incomplete in (rows[1:], [rows[1], *rows[1:]]):
            with patch.dict(costs["go3"], rows=incomplete), self.assertRaises(ValueError):
                review()
        del costs["wasm3"]
        with self.assertRaises(ValueError):
            review()

    def test_native_cost_record_preserves_failure(self):
        import endurance

        path = endurance.ROOT / "docs/evidence/f3/amd64-preview-20261227/linux/f2a.json"
        costs = endurance.read(path)["invocation_costs"]
        abi = runpy.run_path(str(endurance.ROOT / "tests/f2a/abi.py"))
        with tempfile.TemporaryDirectory() as tmp:
            def log(step, *args):
                name = step.removeprefix("cost-")
                row = costs[name].copy()
                del row["passed"]
                out = Path(tmp) / (name+".log")
                out.write_text("F2A_COST " + json.dumps(row) + "\n", encoding="utf-8")
                return out

            self.assertEqual(abi["invocation_costs"](log), costs)
            costs["wasm3"]["rows"][-1]["calls_per_second"] = 1.0
            results = abi["invocation_costs"](log)
            self.assertIs(results["wasm3"]["passed"], False)
            self.assertEqual(results["wasm3"]["rows"], costs["wasm3"]["rows"])
            with self.assertRaisesRegex(ValueError, "invocation budget"):
                abi["review_invocations"](results)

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
