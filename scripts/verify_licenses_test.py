"""Offline checks for the reviewed inventory and artifact boundaries."""
import copy
import json
from pathlib import Path
import runpy
from tempfile import TemporaryDirectory
import unittest

review = runpy.run_path(str(Path(__file__).with_name('verify-licenses.py')))
baseline = review['read'](review['BASELINE'])


class InventoryTest(unittest.TestCase):
    def test_reviewed_inputs(self):
        verify = review['verify']
        verify(copy.deepcopy(baseline), baseline)
        for area, part, name, key in (
            ('go', 'components', 'modernc.org/sqlite', 'version'),
            ('go', 'components', 'github.com/tetratelabs/wazero', 'files'),
            ('go', 'profiles', 'linux/default', 'packages_sha256'),
            ('npm', 'components', 'react', 'integrity'),
            ('npm', 'profiles', 'examples/web/editor', 'components'),
        ):
            with self.subTest(name=name):
                changed = copy.deepcopy(baseline)
                changed[area][part][name][key] = 'unreviewed'
                with self.assertRaisesRegex(ValueError, 'changed'):
                    verify(changed, baseline)
        changed = copy.deepcopy(baseline)
        del changed['locks']['go.sum']
        with self.assertRaisesRegex(ValueError, 'lock'):
            verify(changed, baseline)

    def test_missing_or_linked_notice(self):
        with TemporaryDirectory() as folder:
            root = Path(folder)
            license_file = root / 'LICENSE'
            license_file.write_bytes(b'license')
            notice = root / 'NOTICE'
            texts = {}
            legal = review['legal']
            with self.assertRaisesRegex(ValueError, 'missing NOTICE'):
                legal(root, texts, ['NOTICE'])
            notice.symlink_to(license_file)
            with self.assertRaisesRegex(ValueError, 'missing NOTICE'):
                legal(root, texts)
            notice.unlink()
            notice.write_bytes(b'')
            with self.assertRaisesRegex(ValueError, 'empty NOTICE'):
                legal(root, texts)
            notice.write_bytes(b'notice')
            result = legal(root, texts)
            self.assertEqual(texts[result['NOTICE']], b'notice')

    def test_runtime_bytes(self):
        digest, inputs = review['digest'], review['release_inputs']
        with TemporaryDirectory() as folder:
            base = Path(folder)
            dist = base / 'dist'
            payloads = {'graph.json': b'{"inputs":["file.js"]}', 'file.js': b'good'}
            entries = {k: dict(size=str(len(data)), sha256=digest(data)) for k, data in payloads.items()}
            index = json.dumps(dict(files=entries)).encode()
            pin = 'sha256:' + digest(index)
            release = dist / pin[7:]
            release.mkdir(parents=True)
            (dist / 'pin.json').write_text(json.dumps(dict(release=pin)))
            (release / 'integrity.json').write_bytes(index)
            for name, data in payloads.items():
                (release / name).write_bytes(data)
            self.assertEqual(inputs(base, pin), ['file.js'])
            (release / 'file.js').write_bytes(b'evil')
            with self.assertRaisesRegex(ValueError, 'Web release file file.js'):
                inputs(base, pin)
            (release / 'other.js').write_bytes(b'extra')
            with self.assertRaisesRegex(ValueError, 'file set'):
                inputs(base, pin)

    def test_duplicate_fields(self):
        with TemporaryDirectory() as folder:
            path = Path(folder) / 'index.json'
            path.write_bytes(b'{"module":{"version":"1","version":"2"}}')
            with self.assertRaisesRegex(ValueError, 'duplicate field'):
                review['read'](path)


if __name__ == '__main__':
    unittest.main()
