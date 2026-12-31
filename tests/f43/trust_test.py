import unittest

import trust


class TrustTest(unittest.TestCase):
    def test_exercise(self):
        observed = trust.exercise(dict(channel="private-amd64", public_release=False, subject="fixture"))
        self.assertEqual(observed["sequence"], 3)
        self.assertTrue(observed["recovered_without_signer"])
        self.assertTrue(observed["replica_replayed"])
        self.assertEqual(observed["concurrent_winners"], 1)
        self.assertFalse(observed["public_release"])
        self.assertEqual(len(observed["refusals"]), len(set(observed["refusals"])))
        self.assertTrue({"old-replica", "changed-receipt", "role-reuse", "retired-signers",
                         "revoked-builder", "revoked-reviewer"} <= set(observed["refusals"]))

    def test_reject_public(self):
        with self.assertRaisesRegex(ValueError, "review only"):
            trust.exercise(dict(channel="production", public_release=True))


if __name__ == "__main__":
    unittest.main()
