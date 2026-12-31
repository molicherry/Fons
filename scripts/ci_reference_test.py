"""Live event, archived source and package identities cannot be interchanged."""

import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import ci_reference as ref


class ReferenceTest(unittest.TestCase):
    def test_live_tree(self):
        checks = []

        def observe(path, *args):
            checks.append(args)
            if args[0] == "rev-parse":
                self.assertEqual(args[1], head + ":tooling")
                return ref.INSTALLER_TREE
            return "tooling/internal/format/lock_review.go" if args[0] == "diff" else ""

        head = "1" * 40
        with patch.object(ref, "git", side_effect=observe), patch.object(ref, "clean", return_value=head), \
                patch.dict(os.environ, GITHUB_ACTIONS="true", GITHUB_SHA=head):
            self.assertEqual(ref.live(), head)
            self.assertEqual(checks[0], ("merge-base", "--is-ancestor", ref.REFERENCE, head))
            self.assertEqual(checks[1][:5], ("diff", "--name-only", ref.REFERENCE, head, "--"))
            for item in ("tooling", "sdk", "tests/qualification", "tests/f4", "docs/contracts", "go.sum"):
                self.assertIn(item, checks[1][5:])
            with patch.dict(os.environ, GITHUB_SHA=ref.REFERENCE), self.assertRaises(ValueError):
                ref.live()
        with patch.object(ref, "git", side_effect=["", "scripts/review-f4.py"]), \
                patch.object(ref, "clean", return_value=head), self.assertRaises(ValueError):
            ref.live()

    def test_tooling_cannot_admit_other_inputs(self):
        for changes in ("", "tooling/internal/format/identity.go", "tooling/ok\nsdk/changed",
                        "tooling.extra/unknown", "tooling"):
            with self.subTest(changes=changes), patch.object(ref, "clean", return_value="1" * 40), \
                    patch.object(ref, "git", side_effect=["", changes, "0" * 40]) as calls, self.assertRaises(ValueError):
                ref.live()
            self.assertEqual(calls.call_count, 3 if changes in ("", "tooling/internal/format/identity.go") else 2)

    def test_exportable_checkout(self):
        with tempfile.TemporaryDirectory() as tmp:
            parent = Path(tmp).resolve()
            source, dest = parent / "repository", parent / "pinned"
            source.mkdir()
            ref.git(source, "init", "--quiet", "-b", "main")

            def commit(message):
                ref.git(source, "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                        "commit", "--no-gpg-sign", "--quiet", "--allow-empty", "-m", message)
                return ref.clean(source)

            held, head = commit("held"), commit("live")
            with patch.object(ref, "ROOT", source), patch.object(ref, "REFERENCE", held):
                ref.checkout(dest)
                self.assertTrue((dest / ".git").is_dir())
                self.assertEqual(ref.clean(dest), held)
                self.assertEqual(ref.clean(source), head)
                with self.assertRaises(ValueError):
                    ref.checkout(dest)

    def test_application_checks_have_a_fresh_interpreter(self):
        # Both retained verifiers import a different module named native.
        # A failed child must stop the run before SDK verification or upload.
        with tempfile.TemporaryDirectory() as tmp:
            base = Path(tmp).resolve() / "reference"
            (base / ".git").mkdir(parents=True)
            out = base.parent / "reports"
            out.mkdir()
            failure = subprocess.CalledProcessError(1, "application")
            with patch.object(ref, "clean", return_value=ref.REFERENCE), \
                    patch.object(ref.subprocess, "run", side_effect=failure) as child, \
                    self.assertRaises(subprocess.CalledProcessError):
                ref.stage(base, out)
            child.assert_called_once_with([sys.executable, "-B", Path(ref.__file__).resolve(),
                                           "--applications", base, "--out", out],
                                          cwd=ref.ROOT, check=True, timeout=1800)
            self.assertEqual(list(out.iterdir()), [])

    def test_refuse_unrelated_tree(self):
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp).resolve()
            with patch.object(ref, "git") as git:
                for dest in (folder, ref.ROOT / "reference"):
                    with self.assertRaises(ValueError):
                        ref.checkout(dest)
                git.assert_not_called()
            with patch.object(ref, "clean", return_value="9" * 40), self.assertRaises(ValueError):
                ref.stage(folder, folder.parent)
            with patch.object(ref, "clean", return_value=ref.REFERENCE), self.assertRaises(ValueError):
                ref.stage(folder, folder)


if __name__ == "__main__":
    unittest.main()
