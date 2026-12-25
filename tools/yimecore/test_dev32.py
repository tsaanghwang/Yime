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
        dev.check_changes(['go-backend/cmd/yime-touch-keyboard/delivery.go'])
        for path in ('YimeTextServiceExperiment/TouchFrontendEndpoint.cpp',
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
            out = root / '.generated/test32'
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
            with mock.patch.object(dev, 'OUT', out):
                with self.assertRaisesRegex(ValueError, 'independent pin'):
                    dev.verify_media(head, 'b' * 64)
                with self.assertRaisesRegex(ValueError, 'Stale'):
                    dev.verify_media('c' * 40, pin)
            self.assertIn('PASS mocked DVD guards', dev.ps(dev.HERE / 'test_dev32_dvd.ps1', Fixture=root))


if __name__ == '__main__':
    unittest.main()
