"""The two GitHub triggers test different commits and share no release authority."""

import unittest

import ci_mainline as ci


class MainlineTests(unittest.TestCase):
    revision = "1" * 40
    parents = ["2" * 40, "3" * 40]

    def setUp(self):
        self.env = dict(GITHUB_REPOSITORY="molicherry/Fons", GITHUB_SHA=self.revision,
                        GITHUB_RUN_ID="17", GITHUB_RUN_ATTEMPT="2", GITHUB_EVENT_NAME="pull_request",
                        GITHUB_BASE_REF="main", GITHUB_REF="refs/pull/19/merge")
        self.pr = dict(number=19, pull_request=dict(base=dict(sha=self.parents[0], ref="main"),
                                                    head=dict(sha=self.parents[1])))

    def test_proposed_merge_has_both_event_parents(self):
        event = ci.event_identity(self.env, self.pr, self.revision, self.parents)
        self.assertEqual((event["run"], event["attempt"]), (17, 2))
        for parents in (self.parents[::-1], self.parents[:1], [self.parents[0], "4" * 40]):
            with self.assertRaises(ValueError):
                ci.event_identity(self.env, self.pr, self.revision, parents)

    def test_unrelated_refs_and_events(self):
        for k, v in dict(GITHUB_REPOSITORY="fork/Fons", GITHUB_BASE_REF="other", GITHUB_SHA=self.parents[1],
                         GITHUB_REF="refs/pull/19/head", GITHUB_RUN_ATTEMPT="0",
                         GITHUB_EVENT_NAME="pull_request_target").items():
            with self.subTest(field=k), self.assertRaises(ValueError):
                ci.event_identity(dict(self.env, **{k: v}), self.pr, self.revision, self.parents)

    def test_main_uses_pushed_commit(self):
        env = dict(self.env, GITHUB_EVENT_NAME="push", GITHUB_REF="refs/heads/main")
        payload = dict(ref=env["GITHUB_REF"], after=self.revision)
        self.assertEqual(ci.event_identity(env, payload, self.revision, self.parents)["ref"], env["GITHUB_REF"])
        for changed in (dict(payload, after=self.parents[1]), dict(payload, ref="refs/heads/other")):
            with self.assertRaises(ValueError):
                ci.event_identity(env, changed, self.revision, self.parents)

    def test_application_run_and_bytes_are_bound(self):
        for system in ("windows", "ubuntu"):
            report = ci.read(ci.verify_rc.EVIDENCE / (system + ".json"))
            event = dict(report["ci"], revision=report["source"])
            self.assertEqual(ci.check_kits(report, system, event), report["candidate"])
            for key in ("run", "attempt"):
                with self.assertRaises(ValueError):
                    ci.check_kits(report, system, dict(event, **{key: event[key] + 1}))
            report["candidate"]["products"]["runtime"]["sha256"] = "0" * 64
            with self.assertRaisesRegex(ValueError, "kit bytes changed"):
                ci.check_kits(report, system, event)


if __name__ == "__main__":
    unittest.main()
