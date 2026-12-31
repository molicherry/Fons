from copy import deepcopy
import json
from pathlib import Path
import tempfile
import unittest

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

    def test_wrong_file(self):
        with tempfile.TemporaryDirectory() as work:
            p = Path(work) / "observations"
            p.write_bytes(n.encode({"samples": []}))
            with self.assertRaisesRegex(ValueError, "wrong application digest"):
                n.verify(p, {"notebook_sha256": "0" * 64})
            with self.assertRaisesRegex(ValueError, "oversized"):
                n.encode({"unexpected": "z" * (128 * 1024)})
