import hashlib
import tempfile
import unittest
from pathlib import Path

from dataset_manifest import build_manifest


class DatasetManifestTest(unittest.TestCase):
    def test_split_integrity(self):
        with tempfile.TemporaryDirectory() as root:
            files = [Path(root) / str(i) for i in range(3)]
            for i, path in enumerate(files):
                path.write_bytes(b'{"id":%d}\r\n' % i)
            manifest = build_manifest(*files)
            self.assertEqual(manifest["splits"]["test"], {
                "rows": 1, "sha256": hashlib.sha256(files[2].read_bytes()).hexdigest()
            })
            for invalid in (b"", b"bad", b"[]", b'{"number":NaN}', b"{}", files[0].read_bytes()):
                with self.subTest(invalid=invalid):
                    files[2].write_bytes(invalid)
                    with self.assertRaises(ValueError):
                        build_manifest(*files)
