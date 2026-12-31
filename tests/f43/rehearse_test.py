from copy import deepcopy
from pathlib import Path
import tempfile
import unittest

import rehearse as r


class ScopeTest(unittest.TestCase):
    def test_retrieval(self):
        with tempfile.TemporaryDirectory() as tmp:
            kit, pair = Path(tmp), Path(tmp) / "pair"
            files = []
            for root in (pair, kit / "linux", kit / "windows"):
                root.mkdir()
                for n in range(2):
                    path = root / (root.name + str(n) + ".zip")
                    path.write_bytes(path.name.encode())
                    files.append(path)
            audit = dict(sha256={p.name: r.a.sha(p.read_bytes()) for p in files},
                         bytes={p.name: p.stat().st_size for p in files}, distribution_authorized=False)
            pin = r.a.sha(r.trust.delivery.encode(audit))
            self.assertEqual(r.receive(pair, kit, audit, pin),
                             dict(archives=6, bytes=sum(audit["bytes"].values()), audit_sha256=pin))
            with self.assertRaisesRegex(ValueError, "wrong archive audit"):
                r.receive(pair, kit, dict(audit, distribution_authorized=True), pin)
            last = files[-1]
            last.write_bytes(b"x" * last.stat().st_size)
            with self.assertRaisesRegex(ValueError, "digest mismatch"):
                r.receive(pair, kit, audit, pin)
            last.rename(pair / files[2].name)
            with self.assertRaisesRegex(ValueError, "wrong archive set"):
                r.receive(pair, kit, audit, pin)

    def test_private_pair_and_kits_only(self):
        policy = r.a.read(r.POLICY)
        apps = dict(public_release=False, packages_checked=True, blockers=policy["unresolved"], confirmed=12)
        review = dict(apps, deferred=policy["deferred"], technical_review="passed", index_sha256=r.a.REVIEW,
                      sdk=dict(baseline=r.a.read(r.a.FREEZE)["baseline"], public_v1="withheld"))
        r.check_scope(review, apps, policy)
        for copy in (dict(apps, public_release=True), dict(apps, confirmed=11),
                     dict(apps, packages_checked=False), dict(apps, blockers=apps["blockers"][:-1])):
            with self.assertRaises(ValueError):
                r.check_scope(review, copy, policy)
        for key, value in (("deferred", []), ("public_release", True),
                           ("index_sha256", "0"*64), ("technical_review", "unknown")):
            with self.assertRaises(ValueError):
                r.check_scope(dict(review, **{key: value}), apps, policy)
        bad = deepcopy(review)
        bad["sdk"]["baseline"]["public_stability"] = True
        with self.assertRaises(ValueError):
            r.check_scope(bad, apps, policy)
        with self.assertRaisesRegex(ValueError, "^publication withheld: " + ", ".join(apps["blockers"]) + "$"):
            r.withhold(apps)


if __name__ == "__main__":
    unittest.main()
