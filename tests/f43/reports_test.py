"""Offline CI may identify a failing assertion without disclosing its text."""
import contextlib
import io
import json
import os
from pathlib import Path
import runpy
import tempfile
import unittest
from unittest.mock import patch


ROOT = Path(__file__).resolve().parents[2]
with patch.dict(os.environ, REVISION="0" * 40):
    report_failures = runpy.run_path(str(ROOT / ".github/endurance/reports.py"))["report_failures"]


def event(action, test="TestRestore/postgres", output=None, package="workspace"):
    return json.dumps(dict(Action=action, Package="fons.dev/fons/internal/" + package,
                           Test=test, Output=output)).encode()


class FailureLocations(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        folder = self.root / "internal/workspace"
        folder.mkdir(parents=True)
        (folder / "recovery_test.go").write_text("// test\n" * 4)

    def report(self, *events):
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            report_failures(events, self.root)
        return out.getvalue().splitlines()

    def test_classify_without_copying_output(self):
        for detail, kind in (("postgres application slot occupied", "occupied"),
                             ("offline SQL session unavailable", "disconnected"),
                             ("context deadline exceeded", "deadline"), ("context canceled", "canceled"),
                             ("SQLSTATE 55006", "database-in-use"), ("other", "unclassified")):
            with self.subTest(kind):
                self.assertEqual(self.report(
                    event("output", output="    recovery_test.go:3: first site"),
                    event("output", output="    recovery_test.go:4: " + detail + " private-address private-key\n"),
                    event("output", output="--- FAIL: TestRestore/postgres"),
                    event("fail")), ["Failed test TestRestore/postgres",
                                     "Last test location recovery_test.go 4 " + kind])

    def test_separate_packages_repeats_and_subtests(self):
        site = event("output", output="    recovery_test.go:4: hidden")
        self.assertEqual(self.report(site, event("fail", package="other"),
                                     event("fail", test="TestRestore"),
                                     event("pass"), event("run"), event("fail")),
                         ["Failed test TestRestore/postgres", "Failed test TestRestore",
                          "Failed test TestRestore/postgres"])
        self.assertEqual(self.report(site, event("skip")), [])

    def test_race_marker_without_stack_trace(self):
        self.assertEqual(self.report(event("output", output="WARNING: DATA RACE\n"),
                                     event("output", output="    private.stack.method()"),
                                     event("output", output="    testing.go:44: race detected during execution of test"),
                                     event("fail")),
                         ["Failed test TestRestore/postgres", "Race detector reported a race"])

    def test_unknown_site_or_corrupt_line(self):
        logs = ["    recovery_test.go:5: past end", "    unknown_test.go:2: absent",
                "    /private/recovery_test.go:1: path", "arbitrary text"]
        self.assertEqual(self.report(
            b"output", b"{", b"{\xff}", b"{}", event("fail", test="TestRestore\ninjected"),
            event("output", output="    recovery_test.go:1: text", package="../internal/workspace"),
            event("output", output=3), *(event("output", output=s) for s in logs),
            event("fail")), ["Failed test TestRestore/postgres"])


if __name__ == "__main__":
    unittest.main()
