import copy
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import ci_volume as v


def sample(profile="smoke", count=None):
    doc = v.shape(profile, "linux", "ext4")
    n = count or doc["limit"]
    rows = [[i*max(1, doc["period_ms"])*v.NS, 31000, [[100, 3000] for _ in range(v.WRITES)]]
            for i in range(n)]
    elapsed = v.SECONDS*1000*v.NS if doc["period_ms"] else n*v.NS
    return dict(doc, bursts=rows, elapsed_ns=elapsed, summary=v.summarize(rows, doc["limit"]))


class VolumeTest(unittest.TestCase):
    def test_thresholds(self):
        doc = sample()
        self.assertFalse(v.validate(doc)["review_required"])
        doc["bursts"][-1][1] = 1000*v.NS
        doc["elapsed_ns"] += 1000*v.NS
        doc["summary"] = v.summarize(doc["bursts"], doc["limit"])
        summary = v.validate(doc)
        self.assertTrue(summary["review_required"])
        self.assertEqual(summary["bursts_ge_ms"], {"100": 1, "250": 1, "1000": 1, "3000": 0})
        self.assertTrue(v.validate(sample("cycle", 854))["review_required"])
        self.assertFalse(v.validate(sample("pressure"))["review_required"])

    def test_invalid(self):
        doc = sample("cycle")
        for change in (
            lambda d: d.update(scope="approved"),
            lambda d: d.update(elapsed_ns=60000000000),
            lambda d: d.update(filesystem="tmpfs"),
            lambda d: d.update(budget_sha256="0"*64),
            lambda d: d["summary"]["burst_ns"].update(max=0),
            lambda d: d["bursts"][0][2].pop(),
            lambda d: d["bursts"][0][2][2].__setitem__(0, -4),
            lambda d: d["bursts"][0].__setitem__(1, 3000*v.NS),
            lambda d: d["bursts"][1].__setitem__(0, 1),
            lambda d: d["bursts"][0][2][2].__setitem__(0, False),
        ):
            altered = copy.deepcopy(doc)
            change(altered)
            with self.assertRaises(ValueError):
                v.validate(altered)
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "bad"
            path.write_text('{"scope":"x","scope":"y"}')
            with self.assertRaises(ValueError):
                v.read(path)
            path.write_text(json.dumps(doc))
            length = path.stat().st_size
            with self.assertRaisesRegex(ValueError, "report size"):
                v.read(path, limit=length - 1)
            self.assertEqual(v.read(path, limit=length), doc)
            self.assertEqual(v.validate(v.read(path)), doc["summary"])

    def test_cleanup_on_failure(self):
        with tempfile.TemporaryDirectory() as tmp:
            parent = Path(tmp)
            sentinel = parent / "existing"
            sentinel.write_bytes(b"preserve")
            with patch.object(v, "volume", return_value=("windows", "NTFS")), \
                    patch.object(v.os, "fsync", side_effect=OSError("failed")), \
                    patch.object(v, "SIZE", 1 << 20):
                with self.assertRaises(OSError):
                    v.measure(parent, "smoke")
            self.assertEqual(list(parent.iterdir()), [sentinel])
            self.assertEqual(sentinel.read_bytes(), b"preserve")


if __name__ == "__main__":
    unittest.main()
