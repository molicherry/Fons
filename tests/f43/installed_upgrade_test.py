import tempfile
from pathlib import Path
import unittest
import zipfile

import installed_upgrade as trial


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
