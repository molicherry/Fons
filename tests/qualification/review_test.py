"""Offline mutations of the actual qualification, with no regeneration of earlier test evidence."""

from copy import deepcopy
import json
from pathlib import Path
import shutil
import tempfile
import unittest

import review
import builds
import drill
import matrix
import modules
import preview
import reboot

PIN = "ec50cafafd51a27d025527e53d747ea3b8cfaea69753ef6e6c7c393056851750"


class Review(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.index, cls.reports, cls.rules = review.inputs(review.EVIDENCE, PIN)
        p = review.PRIVATE
        ix, evidence = p["evidence"](p["EVIDENCE"], cls.index["preview"])
        cls.app, cls.win = preview.inputs()
        plugins = p["check_reports"](ix, evidence, cls.app, cls.win)
        cls.release = p["manifest"](ix, evidence, plugins, cls.index["preview"])

    def evaluate(self, *, records=None, policies=None, source=None):
        return review.qualify(self.index, records or self.reports, policies or self.rules,
                              source or self.release, self.app, self.win)

    def test_pinned_reports(self):
        with tempfile.TemporaryDirectory() as root:
            folder = Path(root) / "proof"
            shutil.copytree(review.EVIDENCE, folder)
            with self.assertRaisesRegex(ValueError, "untrusted"):
                review.inputs(folder, "0"*64)
            extra = folder / "extra"
            extra.touch()
            with self.assertRaisesRegex(ValueError, "expected four"):
                review.inputs(folder, PIN)
            extra.unlink()
            (folder / "ubuntu.json").write_bytes((folder / "debian.json").read_bytes())
            with self.assertRaisesRegex(ValueError, "changed reports"):
                review.inputs(folder, PIN)
            (folder / "windows.json").unlink()
            with self.assertRaisesRegex(ValueError, "expected four"):
                review.inputs(folder, PIN)

    def test_linux_builder_evidence(self):
        folder = review.EVIDENCE.with_name("amd64-builds-20261229")
        raw = review.read(folder / "index.json")
        self.assertEqual(review.delivery.sha(raw), "bb98902e33e6f2353c7a1d0625d3ad8ed95d42cf16d501a93a8998cd16ba96aa")
        index = review.canonical(raw)
        self.assertEqual(index["primary_review_sha256"], PIN)
        self.assertEqual(index["source"], preview.SOURCE)
        self.assertIs(index["control_for_release"], False)
        records = {}
        for name in ("debian", "ubuntu"):
            raw = review.read(folder / (name + ".json"))
            self.assertEqual(review.delivery.sha(raw), index["reports"][name + ".json"])
            observation = self.reports[name]
            record = records[name] = review.canonical(raw)
            self.assertEqual(record["tooling"], index["tooling"])
            self.assertEqual(record["system"], observation["system"])
            for program, expected in (("default", observation["default"]["sha256"]),
                                      ("notebook", observation["checks"]["programs"]["sparse"])):
                self.assertEqual(record["binaries"][program]["original"]["program"], expected)

        debian, ubuntu = records["debian"], records["ubuntu"]
        builds.compare(debian, ubuntu)
        with self.assertRaisesRegex(ValueError, "different inputs"):
            builds.compare(debian, dict(ubuntu, control_for_release=True))
        changed = deepcopy(ubuntu)
        changed["binaries"]["default"]["control"]["program"] = "c" * 64
        with self.assertRaisesRegex(ValueError, "different control"):
            builds.compare(debian, changed)
        changed = deepcopy(ubuntu)
        changed["binaries"]["notebook"]["original"]["independent"]["packages"] += 1
        with self.assertRaisesRegex(ValueError, "unexpected difference"):
            builds.compare(debian, changed)

    def test_cold_guest_reboot(self):
        raw = review.read(review.EVIDENCE.with_name("amd64-guest-20261229") / "reboot.json")
        self.assertEqual(review.delivery.sha(raw), "6eca580687d9edafcb3265aedab51e73cf36d74420cb36760f70f89c6b5d565e")
        guest = review.canonical(raw)
        self.assertEqual(guest["probe_sha256"], review.digest(Path(reboot.__file__)))
        self.assertEqual(guest["fixture_sha256"], review.digest(reboot.FIXTURE))
        self.assertEqual(guest["fixture_sha256"], reboot.FIXTURE_SHA)
        self.assertEqual(guest["kernel"], preview.read(reboot.FIXTURE)["kernel"].removeprefix("vmlinuz-"))
        self.assertEqual(guest["package_sha256"], self.reports["userspaces"]["package_sha256"])
        self.assertEqual(guest["builds"], self.reports["userspaces"]["builds"])
        self.assertEqual((guest["boots"], guest["clean_unmounts"], guest["replays"], guest["final_revision"]),
                         (2, 2, 1, "1"))
        self.assertIs(guest["native"], False)
        platforms = self.evaluate()["platforms"]
        with self.assertRaisesRegex(ValueError, "unqualified"):
            matrix.match(platforms, dict(platforms["package-debian"], kernel=guest["kernel"],
                                         filesystem=guest["filesystem"]))

    def test_preserve_foreign_and_measured_directories(self):
        with tempfile.TemporaryDirectory() as parent:
            base = Path(parent)
            folder = base / "release"
            folder.mkdir()
            existing = base / "retained"
            existing.write_bytes(b"old")
            review.new_output(base / "fresh", folder)
            rejected = [existing, folder / "report", review.ROOT / "extra"]
            alias = base / "alias"
            try:
                alias.symlink_to(folder, target_is_directory=True)
            except OSError:
                pass  # Some Windows accounts do not hold SeCreateSymbolicLinkPrivilege.
            else:
                rejected.append(alias / "report")
            for path in rejected:
                with self.subTest(path=path), self.assertRaisesRegex(ValueError, "outside"):
                    review.new_output(path, folder)
            self.assertEqual(existing.read_bytes(), b"old")
            self.assertEqual(list(folder.iterdir()), [])

    def test_provenance(self):
        original = self.index["ci"]
        review.provenance(original, self.reports)
        for field, value in (("run", True), ("attempt", 0), ("branch", "main"), ("conclusion", "pending")):
            with self.subTest(field=field), self.assertRaisesRegex(ValueError, "provenance"):
                review.provenance(dict(original, **{field: value}), self.reports)
        wrong = deepcopy(original)
        wrong["jobs"]["windows"]["job_id"] = wrong["jobs"]["ubuntu"]["job_id"]
        with self.assertRaisesRegex(ValueError, "duplicate job"):
            review.provenance(wrong, self.reports)
        with tempfile.TemporaryDirectory() as folder:
            (Path(folder) / "ubuntu-24.04.zip").write_bytes(b"wrong ZIP")
            (Path(folder) / "windows-2022.zip").write_bytes(b"wrong ZIP")
            with self.assertRaisesRegex(ValueError, "archive digest"):
                review.provenance(original, self.reports, Path(folder))

    def test_scope_and_version_refusals(self):
        for area, field, value in [
            ("windows", "system.product_type", 1), ("debian", "system.glibc", "2.31"),
            ("ubuntu", "preview_bytes_match", True), ("debian", "checks.tests.web", []),
            ("windows", "default.packages", 169), ("ubuntu", "ci.attempt", 2),
            ("windows", "checks.refused_replacements", 0), ("debian", "checks.rejected_checksums", []),
            ("debian", "checks.exercise_only.rollback_receipts", True), ("ubuntu", "checks.locks.go.sum", "a"*64),
            ("ubuntu", "plugins.processor.accepted_documents", 1), ("ubuntu", "binary.glibc", "2.33"),
            ("debian", "candidate.sum", "wrong"), ("windows", "checks.api_sha256", "0"*64),
            ("windows", "checks.programs.sparse", "1"*64), ("userspaces", "systems.debian.outcome", "ran"),
            ("userspaces", "systems.ubuntu.kernel", "other"), ("userspaces", "package_sha256", "0"*64),
        ]:
            changed = deepcopy(self.reports)
            node = changed[area]
            while field not in node:
                prefix, field = field.split(".", 1)
                node = node[prefix]
            node[field] = value
            with self.subTest(area=area, field=field), self.assertRaises(ValueError):
                self.evaluate(records=changed)

    def test_public_policy(self):
        report = self.evaluate()
        self.assertIs(report["public_release"], False)
        self.assertEqual(report["sdk"]["public_v1"], "withheld")
        self.assertEqual(len(report["blockers"]), 7)
        for field, changed in (("authorization", "approved"), ("unresolved", []), ("deferred", [])):
            policy = deepcopy(self.rules)
            policy["production"][field] = changed
            with self.assertRaisesRegex(ValueError, "publication policy"):
                self.evaluate(policies=policy)
        with self.assertRaisesRegex(ValueError, "release separation"):
            self.evaluate(source=dict(self.release, public_release=True))
        for key, value in (("public_stability", True), ("accepted_by_open_web", ["go/preview.1"]),
                           ("counts", [57, 20, 20]), ("change_rule", "auto")):
            policy = deepcopy(self.rules["freeze"])
            policy["baseline"][key] = value
            with self.assertRaisesRegex(ValueError, "API scope"):
                modules.check_policy(policy)

    def test_profile_matching(self):
        profiles = self.evaluate()["platforms"]
        self.assertEqual(len(profiles), 9)
        for name, row in profiles.items():
            self.assertEqual(matrix.match(profiles, row), name)
        for name, mutation in (
            ("workspace-windows", {"redis": "8.0.2"}), ("workspace-linux", {"postgres": "17.11"}),
            ("client-ubuntu", {"target": "linux/arm64"}), ("client-debian", {"glibc": "2.34"}),
            ("package-windows", {"filesystem": "FAT32"}), ("package-debian", {"kernel": "6.1"}),
            ("userspace-ubuntu", {"profile": "workspace"}), ("workspace-linux", {"chromium": "159.0.8154.59"}),
        ):
            with self.subTest(name=name, mutation=mutation), self.assertRaisesRegex(ValueError, "unqualified"):
                matrix.match(profiles, dict(profiles[name], **mutation))
        with tempfile.TemporaryDirectory() as root:
            path = Path(root) / "profile"
            path.write_text(json.dumps(profiles["workspace-linux"]))
            self.assertEqual(matrix.match(profiles, review.read_claim(path)), "workspace-linux")
            path.write_text('{"os":"one","os":"two"}')
            with self.assertRaisesRegex(ValueError, "duplicate"):
                review.read_claim(path)

    def test_service_identity(self):
        for name, field, value in (("windows", "stop", "SIGTERM"), ("windows", "redis", "8.0.2"),
                                   ("linux", "postgres", "16.0"), ("linux", "chromium", "154")):
            rules = deepcopy(self.rules)
            rules["support"]["workspace"][name][field] = value
            with self.subTest(name=name, field=field), self.assertRaises(ValueError):
                self.evaluate(policies=rules)

    def test_exercise_requires_real_pair(self):
        with self.assertRaisesRegex(ValueError, "verified private pair"):
            drill.exercise(dict(self.evaluate(), packages_checked=False))
        state = dict(sequence=3, last="ab"*32, phase="selected")
        draft = dict(subject="sample", sequence=4, channel="exercise", action="withdraw",
                     issued=1, expires=50, previous=state["last"])
        for change in (dict(sequence=True), dict(issued=False), dict(sequence=5), dict(expires=42),
                       dict(action="restore"), dict(channel="public"), dict(mark="unexpected")):
            with self.assertRaises(ValueError):
                drill.advance("sample", state, dict(draft, **change), 42, self.fail)
        self.assertEqual(state, dict(sequence=3, last="ab"*32, phase="selected"))
