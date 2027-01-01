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
    handlers = runpy.run_path(str(ROOT / ".github/endurance/reports.py"))
    report_failures = handlers["report_failures"]
    check_interruptions = handlers["check_interruptions"]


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


class InterruptionChecks(unittest.TestCase):
    @staticmethod
    def batch():
        cancel = "TestInterruptedPublisher"
        recover = "TestRecoveryExternal"
        p9 = recover + "/postgres"
        child = cancel + "/cancel"
        steps = [event("run", cancel), event("run", child),
                 event("output", child, "    a_test.go:1: A10 interrupted mode=cancel blocked=2 permits=0 prior=1 confirmed=3\n"),
                 event("pass", child), event("pass", cancel), event("run", recover), event("run", p9)]
        for case in ("backup", "key", "digest", "target", "attempt", "negative", "reference", "duplicate", "partial", "pin"):
            steps.extend([event("run", p9 + "/" + case), event("pass", p9 + "/" + case)])
        return steps + [event("pass", p9), event("pass", recover)]

    def test_require_each_repetition(self):
        batch = self.batch()
        start, end = event("start", None), event("pass", None)
        rows = [start, *batch, *batch, end]
        check_interruptions(rows, 2)
        for change in ([start, *batch, end], rows[1:], rows[:-1], [*rows, end],
                       [start, *batch[:7], *batch[9:], *batch, end],
                       [start, *batch[:7], *batch[7:9], *batch[7:], *batch, end]):
            with self.assertRaises(ValueError):
                check_interruptions(change, 2)

    def test_reject_partial_or_skipped_replay(self):
        batch = self.batch()
        for change in (batch[:2] + batch[3:], batch[:3] + batch[2:], [batch[0], event("skip")],
                       [s.replace(b"permits=0", b"permits=1") for s in batch],
                       [s.replace(b'"pass"', b'"fail"') for s in batch],
                       [s.replace(b"internal/workspace", b"internal/storage") for s in batch]):
            with self.assertRaises(ValueError):
                check_interruptions([event("start", None), *change, event("pass", None)], 1)


if __name__ == "__main__":
    unittest.main()
