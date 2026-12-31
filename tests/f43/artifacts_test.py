from copy import deepcopy
import io
import unittest
import zipfile

import artifacts as a


class ArtifactsTest(unittest.TestCase):
    def test_member_pins(self):
        file = io.BytesIO()
        with zipfile.ZipFile(file, "w") as out:
            out.writestr("notices/x", b"signature")
            out.writestr("program", b"ignored")
        with zipfile.ZipFile(file) as z:
            a.check_members(z, "notices/", {"x": a.sha(b"signature")})
            for bad in ({}, {"x": "changed"}, {"y": a.sha(b"signature")}):
                with self.assertRaises(ValueError):
                    a.check_members(z, "notices/", bad)

    def test_info(self):
        entry = "example.org/service"
        doc = dict(GoVersion="go1.26.0", Path=entry, Main=dict(Path=entry, Version="(devel)"),
                   Settings=[dict(Key=k, Value=v) for k, v in
                             (("GOOS", "linux"), ("GOARCH", "amd64"), ("GOAMD64", "v1"),
                              ("CGO_ENABLED", "0"), ("-trimpath", "true"))],
                   Deps=[dict(Path="module", Version="v1", Sum="pinned")])

        def verify(d):
            a.check_info(d, "linux", entry, {"module": ("v1", "pinned")}, "0")

        verify(doc)
        for change in (dict(Version="v2"), dict(Sum="wrong"), dict(Replace={"Path": "local"})):
            bad = deepcopy(doc)
            bad["Deps"][0].update(change)
            with self.assertRaisesRegex(ValueError, "linked module"):
                verify(bad)
        with self.assertRaisesRegex(ValueError, "linked module"):
            verify(dict(doc, Deps=2 * doc["Deps"]))
        with self.assertRaisesRegex(ValueError, "build settings"):
            verify(dict(doc, Settings=2 * doc["Settings"]))

    def test_offline_inputs(self):
        i, p, s = a.read(a.INVENTORY), a.read(a.PROXY), a.read(a.FREEZE)["candidate"]
        self.assertEqual(len(a.notices(i)), 42)
        expected = {k: v["version"] for k, v in i["go"]["components"].items()
                    if any(path.replace("!", "").startswith(k.lower() + "/@v/") for path in p)}
        expected["fons.dev/fons"] = s["version"]
        self.assertEqual(len(a.verify_proxy(p, i, s, expected)), 14)
        with self.assertRaisesRegex(ValueError, "offline modules"):
            a.verify_proxy(p, i, dict(s, zip_sha256="changed"), expected)
        with self.assertRaisesRegex(ValueError, "offline modules"):
            a.verify_proxy(p, i, s, expected | {"unknown": "v1"})
        with self.assertRaisesRegex(ValueError, "offline modules"):
            a.verify_proxy({n: v for n, v in p.items() if not n.endswith(".mod")}, i, s, expected)


if __name__ == "__main__":
    unittest.main()
