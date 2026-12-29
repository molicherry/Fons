"""Small synthetic bundles. Real measured binaries are checked by the staging tools."""

from copy import deepcopy
import io
import json
from pathlib import Path
import stat
import tempfile
import unittest
import warnings
import zipfile

import delivery as d


def sample(target):
    suffix, guide = d.TARGETS[target]
    commit = "a" * 40
    version = "v0.0.0-20261227180419-" + commit[:12]
    prefix = d.PROXY + version
    files = {
        "bin/fons" + suffix: b"cli", "bin/notebook" + suffix: b"app",
        guide + ".md": b"en", guide + ".zh-CN.md": b"zh", "api.json": b"api",
        prefix + ".info": json.dumps(dict(Version=version, Time="2026-12-27T18:04:19+00:00")).encode(),
        prefix + ".mod": b"module", prefix + ".zip": b"archive",
    }
    for n in ("go.mod", "go.sum", "main.go", "journal.go", "browser.go", "local.go", "load_test.go", "notebook_test.go"):
        files["template/" + n] = n.encode()
    notice = d.sha(b"text")
    files["notices/" + notice + ".txt"] = b"text"
    files["notices/index.json"] = d.encode(dict(schema="fons.dependency-evidence/v1",
        locks={"go.mod": d.sha(b"module")}, go=dict(components={"mod": dict(files={"LICENSE": notice})}),
        npm=dict(components={})))
    pins = {k: d.sha(k.encode()) for k in ("index", "application", "linux", "windows")}
    meta = dict(schema=d.SCHEMA, platform=target, protocol="go/preview.2", go="go1.26.0", commit=commit,
                public_release=False, api_sha256=d.sha(files["api.json"]), notices=[notice],
                sdk=dict(commit=commit, version=version, zip_sha256=d.sha(b"archive")),
                locks={"go.mod": d.sha(b"go.mod"), "go.sum": d.sha(b"go.sum")},
                inventory_sha256=d.sha(files["notices/index.json"]), evidence=pins,
                builds=dict(default=d.sha(b"cli"), headless=d.sha(b"app"), web=d.sha(b"web")))
    return meta, files


class DeliveryTests(unittest.TestCase):
    def reject(self, raw, pin=None, target=None):
        with tempfile.TemporaryDirectory() as folder:
            dest = Path(folder) / "unused"
            with self.assertRaises((ValueError, zipfile.BadZipFile)):
                d.inspect(raw, pin or d.sha(raw), dest, target=target)
            self.assertFalse(dest.exists())

    def test_round_trip_and_target(self):
        for target in d.TARGETS:
            meta, files = sample(target)
            raw = d.build(meta, files)
            self.assertEqual(raw, d.build(meta, dict(reversed(list(files.items())))))
            self.reject(raw, "0" * 64)
            other, = d.TARGETS.keys() - {target}
            self.reject(raw, target=other)
            with tempfile.TemporaryDirectory() as folder:
                dest = Path(folder) / "private trial"
                actual = d.inspect(raw, d.sha(raw), dest, target=target)
                self.assertEqual(actual.pop("files"), {k: d.sha(v) for k, v in files.items()})
                self.assertEqual(meta, actual)
                for name, body in files.items():
                    self.assertEqual((dest / name).read_bytes(), body)
                with self.assertRaises(FileExistsError):
                    d.inspect(raw, d.sha(raw), dest)

    def test_member_names_and_pins(self):
        meta, files = sample("windows/amd64")
        for name in ("bin/../extra", "C:/extra", "extra:stream", "/extra", "bin/FONS.EXE", "CON", "bin/fons"):
            with self.subTest(name=name):
                self.reject(d.build(meta, {**files, name: b"extra"}))
        for name in ("api.json", "template/go.sum", "bin/notebook.exe", "notices/index.json"):
            with self.subTest(name=name):
                self.reject(d.build(meta, {**files, name: b"changed"}))
        for key in ("locks", "builds", "evidence", "sdk"):
            changed = deepcopy(meta)
            changed[key]["extra"] = "0" * 64
            self.reject(d.build(changed, files))

    def test_zip_structure(self):
        raw = d.build(*sample("windows/amd64"))
        self.reject(raw[:-8])
        self.reject(raw + b"extra")
        self.reject(b"prefix" + raw)
        self.reject(raw.replace(b"bin/fons.exe", b"bin\\fons.exe"))
        for case in ("duplicate", "symlink", "compress", "mode", "time", "directory"):
            buf = io.BytesIO()
            with zipfile.ZipFile(io.BytesIO(raw)) as z, zipfile.ZipFile(buf, "w") as out:
                for item in z.infolist():
                    data = z.read(item)
                    if item.filename == "bin/fons.exe":
                        if case == "duplicate":
                            out.writestr(deepcopy(item), data)
                        elif case == "symlink":
                            item.external_attr = (stat.S_IFLNK | 0o755) << 16
                        elif case == "compress":
                            item.compress_type = zipfile.ZIP_DEFLATED
                        elif case == "mode":
                            item.external_attr = (stat.S_IFREG | 0o644) << 16
                        elif case == "time":
                            item.date_time = (2000, 1, 1, 0, 0, 0)
                        else:
                            out.mkdir("bin")
                    with warnings.catch_warnings():
                        warnings.simplefilter("ignore", UserWarning)
                        out.writestr(item, data)
            with self.subTest(case=case):
                self.reject(buf.getvalue())
