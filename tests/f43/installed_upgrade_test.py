import json
import subprocess
import tempfile
from pathlib import Path
import unittest
from unittest.mock import patch
import zipfile

import installed_upgrade as trial
from installer_events import retained_failure


class InstallerTest(unittest.TestCase):
    def test_exact_linker_inputs(self):
        a, b = "a" * 64, "b" * 64
        module = {"version": "v0.0.0-20261231000000-0123456789ab", "sum": "h1:" + "A" * 43 + "="}
        flags = trial.flags([a, b], module)
        self.assertEqual(flags[0], "-tags=fons_install_review")
        self.assertEqual(flags[1].count(" -X " + trial.LINK), 4)
        for key, value in zip(("previousManifest", "nextManifest", "nextVersion", "nextSum"),
                              (a, b, module["version"], module["sum"])):
            self.assertIn(" -X " + trial.LINK + key + "=" + value, flags[1])
        for pins in ([a], [b, b], [b, a, b], [b, "other"], [a, b + " -X bad"]):
            with self.assertRaises(ValueError):
                trial.flags(pins, module)
        for name in module:
            with self.assertRaises(ValueError):
                trial.flags([a, b], dict(module, **{name: module[name] + " -X bad"}))

    def test_label_control_preserves_the_program(self):
        with tempfile.TemporaryDirectory() as tmp:
            original, changed = Path(tmp, "released.zip"), Path(tmp, "changed.zip")
            with zipfile.ZipFile(original, "x") as archive:
                archive.writestr("manifest.json", b'{"tools":"exercise-only"}')
                archive.writestr("app", b"exercise-only")
            trial.wrong_label(original, changed)
            with zipfile.ZipFile(changed) as archive:
                self.assertEqual(archive.read("manifest.json"), b'{"tools":"0.1.0-rc.1"}')
                self.assertEqual(archive.read("app"), b"exercise-only")


class RecoveryChecks(unittest.TestCase):
    parent = "TestProcessRecovery"
    package = "fons.dev/fons/tools/internal/install"

    def events(self):
        yield dict(Action="start")
        yield dict(Action="run", Test=self.parent)
        for cut in trial.CUTS:
            name = self.parent + "/" + cut
            yield dict(Action="run", Test=name)
            yield dict(Action="output", Test=name, Output="a private path")
            yield dict(Action="pass", Test=name)
        yield dict(Action="pass", Test=self.parent)
        yield dict(Action="pass")

    def result(self, rows, code=0):
        raw = b"".join(json.dumps({"Package": self.package, **row}).encode() + b"\n" for row in rows)
        return subprocess.CompletedProcess([], code, raw, b"private child output")

    def test_complete_and_independent_passes(self):
        rows = list(self.events())
        trial.check_processes(self.result(rows))
        for bad in (rows[1:], rows[:-1], rows[:-2] + rows[-1:], rows[:2] + rows[5:],
                    rows[:5] + rows[2:], rows + rows, rows[:2] + rows[3:],
                    [dict(rows[0], Package="other"), *rows[1:]],
                    [*rows[:4], dict(rows[4], Action="skip"), *rows[5:]]):
            with self.assertRaises(ValueError):
                trial.check_processes(self.result(bad))
        with self.assertRaises(ValueError):
            trial.check_processes(self.result(rows, 1))

    def test_only_known_locations_and_categories(self):
        rows = list(self.events())
        for text, expected in (
            ("    manager_test.go:61: Access is denied", "manager_test.go:61 access"),
            ("    manager_test.go:61: being used by another process", "manager_test.go:61 sharing"),
            ("    manager_test.go:38: missed after-copy, error expected same application and next revision",
             "manager_test.go:38 revision"),
            ("    manager_test.go:60: publish installation: Access is denied",
             "manager_test.go:60 publish-root access"),
            ("    manager_test.go:60: prepare first slot: publish selection: Access is denied",
             "manager_test.go:60 publish-selection access"),
            ("    manager_test.go:60: prepare first slot: flush slot: Access is denied",
             "manager_test.go:60 flush-slot access"),
            ("    manager_test.go:60: installation published, check status: Access is denied",
             "manager_test.go:60 sync-parent access"),
            ("    manager_test.go:99999: private", "unknown unknown"),
            ("    private_test.go:1: private", "unknown unknown"),
        ):
            rows[3]["Output"] = text + " private data"
            rows[4]["Action"] = "fail"
            with self.assertRaises(ValueError) as error:
                trial.check_processes(self.result(rows, 1))
            self.assertEqual(str(error.exception), f"installer fail {rows[4]['Test']} {expected}")
        rows[4]["Test"] = "TestProcessRecovery/private"
        with self.assertRaisesRegex(ValueError, "^unexpected installer test identity$"):
            trial.check_processes(self.result(rows, 1))

    def test_move_waits_use_exact_parent_test_output(self):
        rows = list(self.events())
        self.assertEqual(trial.check_processes(self.result(rows)), {"access": 0, "sharing": 0})
        rows[3:4] = [dict(rows[3], Output=line + "\n") for line in (
            "    manager_test.go:55: publish-root-access",
            "    manager_test.go:55: publish-root-sharing",
            "    manager_test.go:55: publish-root-access",
            "    manager_test.go:55: publish-root-access private",
            "    manager_test.go:99999: publish-root-access",
            "    other_test.go:55: publish-root-sharing",
        )]
        self.assertEqual(trial.check_processes(self.result(rows)), {"access": 2, "sharing": 1})

    def test_no_last_site_from_a_passing_cut(self):
        rows = list(self.events())
        rows[3]["Output"] = "    manager_test.go:61: Access is denied"
        rows[7]["Action"] = "fail"
        with self.assertRaisesRegex(ValueError, "after-migration unknown unknown$"):
            trial.check_processes(self.result(rows, 1))

    def retained(self, result, tools=trial.TOOLS):
        # The reference uses this exact command and keeps the Go events on
        # the CompletedProcess. Exercise the real exception path once.
        with patch.object(subprocess, "run", return_value=result) as run:
            try:
                trial.lifecycle.crash_checks(None, ["first", "next"])
            except AssertionError as exc:
                run.assert_called_once()
                return retained_failure(exc, trial.lifecycle, tools)
        self.fail("expected a failed recovery command")

    def test_retained_failure_is_scoped_and_sanitized(self):
        command = ["go", "test", "-json", "-count=1", "-run", "^TestProcessRecovery$", "./internal/install"]
        rows = list(self.events())
        rows[3]["Output"] = "    manager_test.go:55: Access is denied hidden path"
        rows[4]["Action"] = "fail"
        result = self.result(rows, 1)
        result.args = command
        self.assertEqual(self.retained(result),
                         "retained installer fail TestProcessRecovery/after-copy manager_test.go:55 access")
        self.assertIsNone(self.retained(result, trial.TOOLS.parent))
        with patch.object(subprocess, "run", return_value=result):
            try:
                trial.lifecycle.command(command, trial.TOOLS)
            except AssertionError as exc:
                self.assertIsNone(retained_failure(exc, trial.lifecycle, trial.TOOLS))
            else:
                self.fail("the same command outside crash_checks must still fail")
        result.args = command + ["extra"]
        self.assertIsNone(self.retained(result))

    def test_retained_bad_events_cannot_become_success_or_expose_output(self):
        command = ["go", "test", "-json", "-count=1", "-run", "^TestProcessRecovery$", "./internal/install"]
        rows = list(self.events())
        rows[4]["Test"] = "TestProcessRecovery/hidden"
        for body, expected in [
            (self.result(rows, 1).stdout, "unexpected installer test identity"),
            (self.result(self.events(), 1).stdout, "installer test did not complete"),
            (b"hidden child output", "invalid installer test event"),
            (b"?" * (2**20 + 1), "installer failed without a usable event stream"),
        ]:
            result = subprocess.CompletedProcess(command, 1, body, b"hidden stderr")
            self.assertEqual(self.retained(result), "retained " + expected)

    def test_wait_and_prior_message_are_not_failure_sites(self):
        rows = list(self.events())
        rows[3]["Output"] = "    manager_test.go:55: publish-root-access"
        rows[4]["Action"] = "fail"
        with self.assertRaisesRegex(ValueError, "after-copy unknown unknown$"):
            trial.check_processes(self.result(rows, 1))
        rows[3:4] = [dict(rows[3], Output=line) for line in (
            "    manager_test.go:55: publish installation: Access is denied",
            "    manager_test.go:61: a different failure",
        )]
        with self.assertRaisesRegex(ValueError, "after-copy manager_test.go:61 unknown$"):
            trial.check_processes(self.result(rows, 1))

    def test_no_retry_after_failure(self):
        ok = self.result(self.events())
        failed = self.result(self.events(), 1)
        with tempfile.TemporaryDirectory() as tmp:
            pair = [Path(tmp) / n for n in ("old", "new")]
            for path in pair:
                path.write_text(path.name)
            pins = list(map(trial.sha, pair))
            with patch.object(subprocess, "run", return_value=ok) as run, patch("builtins.print"):
                self.assertEqual(trial.interruptions({}, [], pair, pins), trial.CUTS)
                self.assertEqual(run.call_count, 1)
                self.assertEqual(trial.interruptions({"FONS_F43_REPEAT_INSTALL": "1"}, [], pair, pins), trial.CUTS)
                self.assertEqual(run.call_count, 17)
            with patch.object(subprocess, "run", side_effect=[ok, failed, ok]) as run:
                with self.assertRaisesRegex(ValueError, "round 2 of 16"):
                    trial.interruptions({"FONS_F43_REPEAT_INSTALL": "1"}, [], pair, pins)
                self.assertEqual(run.call_count, 2)
            with patch.object(subprocess, "run", side_effect=subprocess.TimeoutExpired("private", 360)):
                with self.assertRaisesRegex(ValueError, "^installer round 1 timed out$"):
                    trial.interruptions({}, [], pair, pins)

            def change(*args, **kwargs):
                pair[0].write_text("changed")
                return ok

            with patch.object(subprocess, "run", side_effect=change):
                with self.assertRaisesRegex(ValueError, "packages changed"):
                    trial.interruptions({}, [], pair, pins)
            with patch.object(subprocess, "run") as run:
                with self.assertRaisesRegex(ValueError, "changed before"):
                    trial.interruptions({}, [], pair, pins)
                run.assert_not_called()
