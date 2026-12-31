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

    def test_f43_is_bound_to_the_pushed_ref(self):
        ref = "refs/heads/feat/f4.3"
        env = dict(self.env, GITHUB_EVENT_NAME="push", GITHUB_REF=ref)
        payload = dict(ref=ref, after=self.revision)
        self.assertEqual(ci.event_identity(env, payload, self.revision, self.parents)["ref"], ref)
        for other in ("refs/heads/main", ref + "-other", "refs/tags/feat/f4.3"):
            with self.assertRaises(ValueError):
                ci.event_identity(env, dict(payload, ref=other), self.revision, self.parents)
        with self.assertRaises(ValueError):
            ci.event_identity(dict(env, GITHUB_REF=ref + "-other"), dict(payload, ref=ref + "-other"),
                              self.revision, self.parents)

    def test_hosted_ubuntu_preserves_the_actual_kernel_and_pins(self):
        native = ci.read(ci.EVIDENCE / "amd64-review-20261229/ubuntu.json")
        for key in ("ci", "tooling", "started_at", "finished_at"):
            del native[key]
        ci.check_native(native, "ubuntu")
        native["system"]["kernel"] = "7.0.0-1018-aws"
        ci.check_native(native, "ubuntu")
        self.assertEqual(native["system"]["kernel"], "7.0.0-1018-aws")
        for key in ("target", "release", "glibc", "kernel", "os", "filesystem"):
            with self.subTest(key=key), self.assertRaises(ValueError):
                ci.check_native(dict(native, system=dict(native["system"], **{key: "changed"})), "ubuntu")
        for key in ("default", "checks", "plugins", "binary", "go", "python", "public_release"):
            with self.subTest(key=key), self.assertRaises(ValueError):
                ci.check_native(dict(native, **{key: "changed"}), "ubuntu")
        windows = ci.read(ci.EVIDENCE / "amd64-review-20261229/windows.json")["system"]
        with self.assertRaises(ValueError):
            ci.check_machine(dict(windows, kernel="7.0.0-1018-aws"), windows)

    def windows(self):
        report = ci.read(ci.EVIDENCE / "amd64-preview-20261229/windows.json")
        report.update(tooling=self.revision, run_id=17, attempt=2)
        return report, dict(revision=self.revision, run=17, attempt=2)

    def test_windows_allows_fresh_database_copies(self):
        report, event = self.windows()
        for i, copy in enumerate(report["native"]["upgrade"]["rollbacks"], start=1):
            copy["preserved_copy_sha256"] = str(i) * 64
        self.assertEqual(ci.check_windows_report(report, event), report["sha256"])

    def test_windows_rejects_invalid_copies_and_changed_transitions(self):
        for field in ("duplicate", "malformed", "replayed", "resumed", "receipts"):
            with self.subTest(field=field):
                report, event = self.windows()
                upgrade = report["native"]["upgrade"]
                first, second, _ = upgrade["rollbacks"]
                if field == "duplicate":
                    first["preserved_copy_sha256"] = second["preserved_copy_sha256"]
                elif field == "malformed":
                    first["preserved_copy_sha256"] = "not-a-digest"
                elif field == "replayed":
                    first["replayed"] = 0
                elif field == "resumed":
                    upgrade["upgrades"][0]["resumed"] = False
                else:
                    report["native"]["legacy_handoff"]["receipts"] = 0
                with self.assertRaises(ValueError):
                    ci.check_windows_report(report, event)

    def test_windows_keeps_event_and_binary_pins(self):
        for key in ("attempt", "run_id", "tooling", "sha256", "binaries"):
            with self.subTest(field=key):
                report, event = self.windows()
                if key == "binaries":
                    report[key]["42"]["headless"] = "0" * 64
                else:
                    report[key] = "0" * 64
                with self.assertRaises(ValueError):
                    ci.check_windows_report(report, event)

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
