"""Negative tests on disposable inputs; no real Hyper-V calls."""
import json
import os
from pathlib import Path
import shutil
import tempfile
import unittest
from unittest import mock

if os.name == 'nt':
    import dev32 as dev


@unittest.skipUnless(os.name == 'nt', 'Windows optical data and shell tests')
class DevTests(unittest.TestCase):
    def test_native_and_protocol_changes_blocked(self):
        dev.check_changes(['go-backend/cmd/yime-touch-keyboard/delivery_test.go'])
        for path in ('go-backend/cmd/yime-touch-keyboard/delivery.go',
                     'go-backend/cmd/yime-touch-keyboard/review_guard_windows.go',
                     'YimeTextServiceExperiment/TouchFrontendEndpoint.cpp',
                     'go-backend/internal/tsffrontend/client.go',
                     'go-backend/cmd/yime-touch-keyboard/host_windows.go',
                     'installer/simple/Product.psm1'):
            with self.assertRaises(ValueError):
                dev.check_changes([path])

    def test_inventory(self):
        rows = [dict(path=str(i), bytes=i, sha256='a' * 64) for i in range(43)]
        descriptor = dict(path='installed-18u-product.json', bytes=16, sha256='d' * 64)
        product = dict(files=rows)
        simple = dict(files=rows + [descriptor], format='yime-simple-package-18u-1',
                      product='yimecore-18u', version=dev.VERSION, target='windows-amd64',
                      host_architecture='amd64', tsf64_architecture='x64')
        files = {'payload/' + r['path']: dict(bytes=r['bytes'], sha256=r['sha256']) for r in simple['files']}
        files['product-package.json'] = {}
        dev.check_inventory(product, simple, files)
        for change in ({'Setup.cmd': {}}, {'payload/4': {}}, {'payload/installed-18u-product.json': {}}):
            with self.assertRaises(ValueError):
                dev.check_inventory(product, simple, {**files, **change})
        with self.assertRaises(ValueError):
            dev.check_inventory(product, dict(simple, files=rows + [rows[0]]), files)

    def test_pins_and_mocked_hyperv(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            pin = dev.hashlib.sha256(b'not an ISO').hexdigest()
            base = root / '.generated/test32'
            out = base / 'media' / pin
            out.mkdir(parents=True)
            script = root / 'tools/yimecore/dev32-dvd.ps1'
            script.parent.mkdir(parents=True)
            shutil.copyfile(dev.HERE / script.name, script)
            iso = out / 'test32.iso'
            iso.write_bytes(b'not an ISO')
            pin = dev.digest(iso)
            head = 'a' * 40
            (out / 'receipt.json').write_text(json.dumps(dict(schema='yime-dev32-data-v1',
                version=dev.VERSION, isoSHA256=pin, sourceCommit=head)), encoding='utf-8')
            with mock.patch.object(dev, 'OUT', base):
                with mock.patch.object(dev, 'media_dir', return_value=out), \
                        self.assertRaisesRegex(ValueError, 'independent pin'):
                    dev.verify_media(head, 'b' * 64)
                with self.assertRaisesRegex(ValueError, 'Stale'):
                    dev.verify_media('c' * 40, pin)
                tmp = root / 'attempt'
                tmp.mkdir()
                (tmp / 'test32.iso').write_bytes(b'other')
                with self.assertRaisesRegex(ValueError, 'already published'):
                    dev.publish(tmp, dict(isoSHA256=pin))
                self.assertEqual(iso.read_bytes(), b'not an ISO')
            self.assertIn('PASS mocked DVD guards', dev.ps(dev.HERE / 'test_dev32_dvd.ps1', Fixture=root))

    def test_wrong_go_revision_and_binary_role(self):
        head = 'a' * 40
        fields = {'vcs.revision': head, 'vcs.modified': 'false', 'GOARCH': 'amd64',
                  'GOOS': 'windows', 'CGO_ENABLED': '0', '-trimpath': 'true'}
        stamp = dict(Path='github.com/tsaanghwang/Yime/go-backend/cmd/yime-touch-keyboard',
                     Settings=[dict(Key=k, Value=v) for k, v in fields.items()])
        with mock.patch.object(dev, 'run', return_value=json.dumps(stamp)):
            dev.inspect_go('fixture.exe', head, 'yime-touch-keyboard')
            for revision, role in [('b'*40, 'yime-touch-keyboard'), (head, 'yimebroker-18u')]:
                with self.assertRaisesRegex(ValueError, 'embedded Go'):
                    dev.inspect_go('fixture.exe', revision, role)

    def test_relabelled_old_media(self):
        old = dict(nativeCommit=dev.BASE, nativeArchiveSHA256=dev.R4_SHA,
                   version=dev.VERSION, goCommit='a'*40)
        with self.assertRaisesRegex(ValueError, 'old ISO'):
            dev.check_origins(old, 'b'*40)
        # The previously audited local ISO, if present, stays immutable.
        original = dev.OUT / 'test32.iso'
        if original.exists():
            old_pin = '1c0a74525f6ae383fd2f9aaa96328f5e1ac0f8384a2388ef888d05aef96eb6f3'
            self.assertEqual(dev.digest(original), old_pin)
            receipt = dev.assembly.load_json(dev.OUT / 'receipt.json')
            receipt['sourceCommit'] = 'b'*40
            with mock.patch.object(dev, 'media_dir', return_value=dev.OUT), \
                    mock.patch.object(dev.assembly, 'load_json', wraps=dev.assembly.load_json) as read, \
                    mock.patch.object(dev, 'check_scope'):
                real = read._mock_wraps
                read.side_effect = lambda path: receipt if path.name == 'receipt.json' else real(path)
                with self.assertRaisesRegex(ValueError, 'old ISO'):
                    dev.verify_media(receipt['sourceCommit'], old_pin)

if __name__ == '__main__':
    unittest.main()
