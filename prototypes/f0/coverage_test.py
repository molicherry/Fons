"""Evidence-gate regressions: omissions, blockers and stale bytes never pass."""
import copy
import contextlib
import importlib.util
import io
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest import mock

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("f0_coverage", HERE / "coverage.py")
coverage = importlib.util.module_from_spec(spec)
spec.loader.exec_module(coverage)
REGISTRY = json.loads((HERE / "acceptance-cases.json").read_text())


class CoverageTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.repo = Path(self.temp.name)
        subprocess.run(["git", "init", "-q", str(self.repo)], check=True)
        (self.repo / "source.go").write_text("package fixture\n")
        (self.repo / "spec.md").write_text("fixture specification\n")
        (self.repo / "lock.txt").write_text("locked dependency\n")
        self.out = self.repo / "run"
        self.out.mkdir()
        self.commands = [
            {"id": name, "status": "passed", "exit_code": 0}
            for name in sorted({name for group in REGISTRY["experiments"] for name in group["commands"]})
        ]
        for group in REGISTRY["experiments"]:
            self.write_report(group, {
                "verdict": "passed", "os": "linux", "arch": "amd64",
                "cases": [{"case_id": name, "status": "passed", "ok": True} for name in group["cases"]],
            })
            for name in group.get("support_reports", []):
                (self.out / name).write_text(json.dumps({"verdict": "passed", "checked": 40}))
        self.seal()

    def write_report(self, group, document):
        (self.out / group["report"]).write_text(json.dumps(document))

    def seal(self, registry=REGISTRY):
        source = coverage.source_snapshot(self.repo, [self.out])
        manifest = {
            "registry_sha256": coverage.object_digest(registry),
            "provenance": {
                "base_sha": "a" * 40, "head_sha": "b" * 40,
                "source_before": source, "source_after": copy.deepcopy(source),
                "specification": {"spec.md": {"sha256": coverage.sha256_file(self.repo / "spec.md")}},
                "locks": {"lock.txt": {"sha256": coverage.sha256_file(self.repo / "lock.txt")}},
            },
            "commands": self.commands, "artifacts": coverage.artifacts_snapshot(self.out),
        }
        (self.out / "run.json").write_text(json.dumps(manifest))

    def result(self):
        return coverage.build_coverage(self.out, self.repo, REGISTRY)

    def test_linux_success_does_not_promote_native_acceptance(self):
        result = self.result()
        self.assertEqual(result["linux_status"], "passed")
        self.assertEqual(result["native_status"], "blocked")
        self.assertEqual(result["verdict"], "blocked")
        self.assertEqual(coverage.result_exit_code(result), 2)
        self.assertEqual(coverage.result_exit_code(result, require_linux=True), 0)
        self.assertEqual(coverage.result_exit_code(result, require_native=True), 2)
        self.assertEqual(coverage.result_exit_code(result, require_linux=True, require_native=True), 2)

    def test_amd64_scope_retains_cases_and_cannot_pass_as_full(self):
        scoped = coverage.amd64_registry(REGISTRY)
        self.assertEqual([g["cases"] for g in scoped["experiments"]],
                         [g["cases"] for g in REGISTRY["experiments"]])
        self.commands = [c for c in self.commands if c["id"] != "p4-windows-arm64-build"]
        self.seal(scoped)
        result = coverage.build_coverage(self.out, self.repo, scoped)
        self.assertEqual(result["scope"], "linux/amd64")
        self.assertEqual(result["linux_status"], "passed")
        self.assertEqual(result["native_status"], "blocked")
        self.assertEqual(result["verdict"], "blocked")
        self.assertEqual(self.result()["provenance"]["status"], "failed")
        with contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(coverage.main(["--dir", str(self.out), "--repo", str(self.repo),
                                            "--amd64-only", "--require-linux"]), 0)
        self.commands = [c for c in self.commands if c["id"] != "p4-linux"]
        self.seal(scoped)
        self.assertNotEqual(coverage.build_coverage(self.out, self.repo, scoped)["linux_status"], "passed")

    def test_amd64_scope_rejects_wrong_architecture(self):
        scoped = coverage.amd64_registry(REGISTRY)
        probe, = (g for g in scoped["experiments"] if g["id"] == "F0-E04-Linux")
        path = self.out / probe["report"]
        self.write_report(probe, dict(json.loads(path.read_text()), arch="arm64"))
        self.seal(scoped)
        self.assertEqual(coverage.build_coverage(self.out, self.repo, scoped)["linux_status"], "failed")

    def test_exit_codes_match_selected_status_in_every_mode(self):
        for status, expected in [("passed", 0), ("failed", 1), ("blocked", 2), ("not-run", 2)]:
            result = {"linux_status": status, "native_status": "passed", "verdict": status}
            for linux, native in [(False, False), (True, False), (False, True), (True, True)]:
                with self.subTest(status=status, linux=linux, native=native):
                    self.assertEqual(coverage.result_exit_code(result, linux, native), expected)

    def test_only_explicit_linux_gate_ignores_native_failure(self):
        result = {"linux_status": "passed", "native_status": "failed", "verdict": "failed"}
        self.assertEqual(coverage.result_exit_code(result), 1)
        self.assertEqual(coverage.result_exit_code(result, require_linux=True), 0)
        self.assertEqual(coverage.result_exit_code(result, require_native=True), 1)

    def test_explicit_directory_bypasses_default_index(self):
        with mock.patch.object(coverage, "current_evidence_directory", side_effect=AssertionError("default index used")), contextlib.redirect_stdout(io.StringIO()):
            code = coverage.main(["--dir", str(self.out), "--repo", str(self.repo), "--registry", str(HERE / "acceptance-cases.json"), "--require-linux"])
        self.assertEqual(code, 0)
        self.assertEqual(json.loads((self.out / "coverage.json").read_text())["linux_status"], "passed")

    def test_required_case_omission_is_not_success(self):
        group = REGISTRY["experiments"][1]
        path = self.out / group["report"]
        document = json.loads(path.read_text())
        document["cases"].pop()
        path.write_text(json.dumps(document))
        self.seal()
        self.assertNotEqual(self.result()["linux_status"], "passed")

    def test_original_failure_is_never_promoted_by_passed_cases(self):
        group = REGISTRY["experiments"][0]
        path = self.out / group["report"]
        document = json.loads(path.read_text())
        document["verdict"] = "failed"
        path.write_text(json.dumps(document))
        self.seal()
        self.assertEqual(self.result()["linux_status"], "failed")

    def test_blocked_case_stays_blocked(self):
        group = REGISTRY["experiments"][1]
        path = self.out / group["report"]
        document = json.loads(path.read_text())
        document["cases"][0].update(status="blocked", ok=False)
        document["verdict"] = "blocked"
        path.write_text(json.dumps(document))
        self.seal()
        self.assertEqual(self.result()["linux_status"], "blocked")

    def test_modified_evidence_fails_its_recorded_digest(self):
        path = self.out / REGISTRY["experiments"][0]["report"]
        path.write_text(path.read_text() + "\n")
        result = self.result()
        self.assertEqual(result["provenance"]["status"], "failed")
        self.assertEqual(result["linux_status"], "failed")

    def test_source_changes_invalidate_previous_execution(self):
        (self.repo / "source.go").write_text("package changed\n")
        self.assertEqual(self.result()["provenance"]["status"], "failed")

    def test_recording_outcomes_does_not_rewrite_execution_inputs(self):
        before = coverage.source_snapshot(self.repo, [self.out])
        (self.repo / "README.md").write_text("Measured outcomes and usage\n")
        self.assertEqual(before["sha256"], coverage.source_snapshot(self.repo, [self.out])["sha256"])
        contracts = self.repo / "docs/contracts"
        contracts.mkdir(parents=True)
        (contracts / "protocol.md").write_text("A changed normative contract\n")
        self.assertNotEqual(before["sha256"], coverage.source_snapshot(self.repo, [self.out])["sha256"])

    def test_empty_evidence_is_not_a_pass(self):
        empty = self.repo / "empty"
        empty.mkdir()
        result = coverage.build_coverage(empty, self.repo, REGISTRY)
        self.assertNotEqual(result["linux_status"], "passed")
        self.assertNotEqual(result["verdict"], "passed")

    def test_linux_report_cannot_masquerade_as_native(self):
        native = REGISTRY["native"]
        self.write_report(native, {
            "verdict": "passed", "os": "linux", "arch": "amd64",
            "native_acceptance": {"status": "passed"},
            "cases": [{"case_id": name, "status": "passed"} for name in native["cases"]],
        })
        self.seal()
        self.assertNotEqual(self.result()["native_status"], "passed")

    def test_inconsistent_case_status_is_rejected(self):
        cases, errors = coverage.case_index({"cases": [{"case_id": "x", "status": "passed", "ok": False}]})
        self.assertTrue(errors)
        self.assertEqual(cases["x"]["status"], "failed")


if __name__ == "__main__":
    unittest.main()
