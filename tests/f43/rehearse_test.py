from copy import deepcopy
import unittest

import rehearse as r


class ScopeTest(unittest.TestCase):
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
