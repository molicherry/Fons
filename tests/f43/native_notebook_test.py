from copy import deepcopy
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock, patch

import native_notebook as n


class NotebookTest(unittest.TestCase):
    def test_shared_review(self):
        # Older F3 observations exercise the reusable checks. They have a
        # sparse SDK identity and cannot stand in for a full-module rebuild.
        app = json.loads((n.preview.EVIDENCE / "linux/application.json").read_bytes())
        profiles = app["builds"][n.review.LATEST]["profiles"]
        n.review.inspect_profiles(profiles)
        n.review.inspect_load(app)
        n.review.inspect_peers(app)
        changed = deepcopy(profiles)
        changed["headless"]["deps_sha256"] = "0" * 64
        with self.assertRaisesRegex(ValueError, "optional dependency"):
            n.review.inspect_profiles(changed)
        for key, field, value, reason in [
                ("peers", "confirmed_replay", False, "isolation"),
                ("presentation", "denied_peer_sessions", 0, "editor transition"),
                ("workload", "source_sha256", "0" * 64, "application load")]:
            changed = deepcopy(app)
            changed[key][field] = value
            with self.assertRaisesRegex(ValueError, reason):
                n.review.inspect_peers(changed)
                n.review.inspect_load(changed)

    def test_load_clock(self):
        linux = n.clock("linux/amd64", 1_000_000_000)
        win = n.clock("windows/amd64", 10_000_000)
        self.assertEqual(linux["original"], linux["measured"])
        self.assertEqual(linux["original"], win["original"])
        self.assertNotEqual(linux["measured"], win["measured"])
        for hz in (0, 1000, 1.5e6, True):
            with self.assertRaisesRegex(ValueError, "frequency"):
                n.clock("windows/amd64", hz)
        with self.assertRaisesRegex(ValueError, "timer sites"):
            n.windows_driver(b"time.Now()")

    def test_rejection_counter(self):
        win = n.clock("windows/amd64", 10_000_000)
        self.assertNotEqual(win["pressure_original"], win["pressure_measured"])
        raw = n.review.git("show", n.preview.SOURCE + ":examples/notebook/notebook_test.go")
        measured = n.windows_pressure(raw)
        self.assertIn(b"time.Now().Add(-time.Second)", measured)
        self.assertIn(b"elapsed >= time.Second", measured)
        self.assertEqual(raw, measured.replace(b"loadNow()", b"time.Now()")
                         .replace(b"pressureSince(before)", b"time.Since(before)"))
        for changed in (measured, raw + raw, raw.replace(b"TestIndependentPressure", b"TestOther")):
            with self.assertRaisesRegex(ValueError, "rejection timer"):
                n.windows_pressure(changed)
        # Sub-microsecond observations are valid only with a positive delta.
        for ticks, us in ((9, 0), (21, 2), (9_999_999, 999_999)):
            n.check_pressure(dict(rejection_ticks=ticks, rejection_us=us), 10_000_000)
        for ticks, us in ((None, 0), (False, 0), (0, 0), (20, 1), (30, 3.0), (10_000_000, 1_000_000)):
            with self.assertRaisesRegex(ValueError, "rejection"):
                n.check_pressure(dict(rejection_ticks=ticks, rejection_us=us), 10_000_000)

    def test_failure_context(self):
        output = ("--- FAIL: TestIndependentLoad (1.23s)\n    load_test.go:110: budget mixed-2\n"
                  "    notebook_test.go:33: token=secret no space left on device\n"
                  "--- FAIL: TestPrivate (0.34s)\n    user.go:3: secret\n")
        project = Mock(cwd=n.ROOT)
        error = n.subprocess.CalledProcessError(1, ["go", "test"], output=output)
        project.go.side_effect = error
        with self.assertRaises(n.subprocess.CalledProcessError) as failure:
            n.notebook.run_tests(project, "-count=1")
        self.assertIs(failure.exception, error)
        note, = error.__notes__
        for item in ("load failed", "free_bytes=", "TestIndependentLoad", "budget mixed-2",
                     "load_test.go:110", "disk full"):
            self.assertIn(item, note)
        for private in ("token", "secret", "TestPrivate", "user.go"):
            self.assertNotIn(private, note)
        timeout = n.subprocess.TimeoutExpired(["go", "test"], 300, output=b"\xffsecret")
        project.go.side_effect = timeout
        with patch("shutil.disk_usage", side_effect=OSError), self.assertRaises(n.subprocess.TimeoutExpired):
            n.notebook.run_tests(project, "-race")
        self.assertEqual(timeout.__notes__, ["Notebook race failed, free_bytes=unknown"])

    def test_wrong_file(self):
        with tempfile.TemporaryDirectory() as work:
            p = Path(work) / "observations"
            p.write_bytes(n.encode({"samples": []}))
            with self.assertRaisesRegex(ValueError, "wrong application digest"):
                n.verify(p, {"notebook_sha256": "0" * 64})
            with self.assertRaisesRegex(ValueError, "oversized"):
                n.encode({"unexpected": "z" * (128 * 1024)})
