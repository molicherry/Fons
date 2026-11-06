"""CLI defaults select current evidence and retain fresh output without running tools."""
import contextlib
import importlib.util
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest import mock

HERE = Path(__file__).resolve().parent


def load(name, filename):
    spec = importlib.util.spec_from_file_location(name, HERE / filename)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


coverage = load("indexed_coverage", "coverage.py")
runner = load("default_runner", "run-evidence.py")


class CurrentEvidenceTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.selected = self.root / "current-run"
        self.selected.mkdir()
        (self.root / "historical-report.json").write_text('{"verdict":"passed"}')
        self.write_index({"version": 1, "current_linux_run": "current-run"})

    def write_index(self, value):
        (self.root / "index.json").write_text(json.dumps(value))

    def test_index_selects_child_instead_of_historical_root(self):
        self.assertEqual(coverage.current_evidence_directory(self.root), self.selected)

    def test_missing_invalid_or_incomplete_index_never_falls_back(self):
        for raw in (None, "{", "[]", '{"version":1}', '{"version":2,"current_linux_run":"current-run"}'):
            with self.subTest(index=raw):
                index = self.root / "index.json"
                if raw is None:
                    index.unlink(missing_ok=True)
                else:
                    index.write_text(raw)
                with self.assertRaises(ValueError):
                    coverage.current_evidence_directory(self.root)

    def test_invalid_targets_are_refused(self):
        for selector in ("", ".", "../outside", "/tmp", "current-run/../current-run", "missing", "historical-report.json", r"..\outside", 7):
            with self.subTest(selector=selector):
                self.write_index({"version": 1, "current_linux_run": selector})
                with self.assertRaises(ValueError):
                    coverage.current_evidence_directory(self.root)

    def test_symlink_cannot_select_evidence_outside_root(self):
        with tempfile.TemporaryDirectory() as outside:
            try:
                (self.root / "escape").symlink_to(outside, target_is_directory=True)
            except OSError as error:
                self.skipTest("symlink unavailable: " + str(error))
            self.write_index({"version": 1, "current_linux_run": "escape"})
            with self.assertRaises(ValueError):
                coverage.current_evidence_directory(self.root)


class OutputDefaultTests(unittest.TestCase):
    def test_omitted_output_runs_choose_distinct_retained_directories(self):
        index = HERE / "evidence/index.json"
        original = index.read_bytes()
        outputs = []

        class BlockedCommands:
            """Keep the real CLI/provenance path, but execute no external experiments."""
            def __init__(self, output, env, timeout):
                self.output, self.commands = output, []
                (output / "logs").mkdir()
                outputs.append(output)

            def run(self, identifier, argv, cwd=None, **kwargs):
                log = self.output / "logs" / (identifier + ".log")
                log.write_text("External command intentionally blocked by entry-point regression fixture.\n")
                record = {"id": identifier, "status": "blocked", "exit_code": None}
                self.commands.append(record)
                return record

            def version(self, identifier, argv, cwd=None):
                self.run("version-" + identifier, argv, cwd=cwd)
                return {"status": "blocked", "value": "regression fixture"}

        with tempfile.TemporaryDirectory() as directory, mock.patch.object(tempfile, "tempdir", directory), mock.patch.object(runner, "Runner", BlockedCommands), mock.patch.object(runner.platform, "system", return_value="Linux"), contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(runner.main([]), 2)
            self.assertEqual(runner.main([]), 2)
            self.assertEqual(len(set(outputs)), 2)
            self.assertTrue(all(path.is_dir() and (path / "run.json").is_file() for path in outputs))
            self.assertTrue(all(path.parent == Path(directory) for path in outputs))
        self.assertEqual(index.read_bytes(), original)

    def test_explicit_nonempty_output_is_preserved(self):
        with tempfile.TemporaryDirectory() as directory, mock.patch.object(runner.platform, "system", return_value="Linux"):
            sentinel = Path(directory) / "old-evidence.json"
            sentinel.write_bytes(b"original evidence\n")
            with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit) as exit:
                runner.main(["--out", directory])
            self.assertEqual(exit.exception.code, 2)
            self.assertEqual(sentinel.read_bytes(), b"original evidence\n")

    def test_invalid_timeout_does_not_allocate_a_run(self):
        with mock.patch.object(runner.platform, "system", return_value="Linux"), mock.patch.object(runner, "output_directory", side_effect=AssertionError("allocated output")), contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit) as exit:
            runner.main(["--timeout", "0"])
        self.assertEqual(exit.exception.code, 2)


if __name__ == "__main__":
    unittest.main()
