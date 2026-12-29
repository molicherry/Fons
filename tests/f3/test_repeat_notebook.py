"""Check diagnostic handling without a Go build, database or service."""

import hashlib
import json
from pathlib import Path
import subprocess
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import repeat_notebook as runner


class ChildFailure(unittest.TestCase):
    def capture(self, failure):
        report = dict(verdict="incomplete", runs=[])
        with tempfile.TemporaryDirectory() as tmp:
            program = SimpleNamespace(cwd=Path(tmp), env={}), Path(tmp) / "load.test"
            with patch.object(subprocess, "check_output", side_effect=failure):
                with self.assertRaises(type(failure)) as caught:
                    runner.exercise(report, program, "32", 27)
        self.assertIs(caught.exception, failure)
        self.assertEqual(report["verdict"], "incomplete")
        self.assertEqual(report["runs"], [])
        self.assertNotIn("sensitive", json.dumps(report))
        row = report["failure"]
        self.assertEqual((row["pair"], row["iteration"]), ("32", 27))
        self.assertEqual(row["output_sha256"], hashlib.sha256(failure.output or b"").hexdigest())
        with self.assertRaisesRegex(ValueError, "failed E02"):
            runner.check_runs(dict(report, verdict="passed"), {})
        return row

    def test_exit(self):
        for text, stage in ((b"budget burst-2", "budget"), (b"apply burst-2-17 sensitive", "apply")):
            output = b"    load_test.go:103: " + text + b"\n    load_test.go:81: query mixed-0-1 sensitive"
            row = self.capture(subprocess.CalledProcessError(1, ["sensitive"], output=output))
            self.assertEqual((row["exit_code"], row["timeout"]), (1, False))
            self.assertEqual((row["stage"], row["mode"], row["round"]), (stage, "burst", 2))

    def test_timeout_and_unrecognized_output(self):
        for output in (None, b"\xffsensitive\nload_test.go:80: query mixed-20-1 sensitive"):
            row = self.capture(subprocess.TimeoutExpired(["sensitive"], 110, output=output))
            self.assertIsNone(row["exit_code"])
            self.assertTrue(row["timeout"])
            self.assertTrue({"stage", "mode", "round"}.isdisjoint(row))


if __name__ == "__main__":
    unittest.main()
