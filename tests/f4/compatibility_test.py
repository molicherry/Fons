"""Failure cases for compatibility policy and historical API comparison."""

from copy import deepcopy
import json
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "f3"))

import compatibility as sdk
import preview


class SDKTests(unittest.TestCase):
    def test_historical_contract(self):
        current = preview.LOCK.read_bytes()
        previous = json.loads(current.replace(b"go/preview.2", b"go/preview.1"))
        previous[sdk.WEB] = []
        encode = lambda d: (json.dumps(d, indent=2) + "\n").encode()
        old = encode(previous)
        delta = sdk.api_delta(old, current, current)
        self.assertEqual(delta["previous_sha256"], sdk.policy()["go"]["previous_api_sha256"])
        for package in (sdk.HOST, sdk.GO, sdk.WEB):
            changed = deepcopy(previous)
            changed[package].append("unreviewed")
            with self.assertRaises(ValueError):
                sdk.api_delta(encode(changed), current, current)
        with self.assertRaises(ValueError):
            sdk.api_delta(old, current, current.replace(b"go/preview.2", b"go/preview.3"))

    def test_no_silent_admission(self):
        app = preview.read(preview.EVIDENCE / "linux/application.json")
        p = sdk.policy()
        changed = deepcopy(p)
        changed["go"]["transitions"]["41"] = "accepted"
        with self.assertRaisesRegex(ValueError, "application matrix"):
            sdk.transitions(changed, app)
        app["builds"]["41"]["startup"] = "reopened"
        with self.assertRaisesRegex(ValueError, "compatibility matrix"):
            sdk.transitions(p, app)

    def test_plugin_scope(self):
        for key in ("web", "processor"):
            for field in ("build_tag", "version"):
                p = sdk.policy()
                p[key][field] = "unexpected"
                with self.assertRaises(ValueError):
                    sdk.plugins(p)
