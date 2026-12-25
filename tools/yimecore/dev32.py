"""Local, offline test.32 build and read-only transfer. Never run Setup or the product."""
import argparse
import hashlib
import json
import msvcrt
import os
from pathlib import Path
import re
import subprocess
import sys
import tarfile
import tempfile
import zipfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
sys.path.insert(0, str(ROOT / 'tools'))
import assemble_installed_18u as assembly
import build_touch_keyboard_desktop as desktop
import package_installed_18u as package
from touch_keyboard_build_environment import build_environment
from touch_keyboard_resources import digest, verify

BASE = '7ab355f4d67f755000932156dcd3b5baf88c526f'
VERSION = '0.1.0-18u-test.32-dev'
OUT = ROOT / '.generated/test32'
DATA = ROOT / '.generated/touch-keyboard-resources'
R4_SHA = '0a8a808780951545c3f77ba5ce7da42a20684e8d0c6705ac1040eec62f299ff6'
R4 = ROOT.parent / 'test31-R4/YimeCore-18u-0.1.0-18u-test.31-windows-amd64.zip'
PS = [sys.executable, 'tools/powershell/run_checked.py', '--edition', 'ps7']
TAR = Path(os.environ['SystemRoot']) / 'System32/tar.exe'


def require(condition, message):
    if not condition:
        raise ValueError(message)


def run(cmd, env=None, cwd=ROOT, timeout=900):
    p = subprocess.run(cmd, cwd=cwd, env=env, timeout=timeout, stdout=subprocess.PIPE,
                       stderr=subprocess.STDOUT, text=True, encoding='utf-8', errors='replace')
    if p.returncode:
        raise RuntimeError(f'{cmd[0]} failed ({p.returncode})\n{p.stdout[-3500:]}')
    return p.stdout.strip()


def git(*args):
    return run(['git', '--no-lazy-fetch', '-c', 'core.fsmonitor=false', *args])


def clean_head():
    head = git('rev-parse', 'HEAD')
    git('merge-base', '--is-ancestor', BASE, head)
    require(not git('status', '--porcelain', '--untracked-files=normal'), 'Commit changes before building')
    return head


def ps(script, **params):
    return run([*PS, '--script', script, '--params', json.dumps(params, default=str)])


def check_changes(paths):
    for name in paths:
        if re.fullmatch(r'tools/yimecore/(dev32[^/]*|test_dev32[^/]*)\.(py|ps1|md)', name):
            continue
        if re.fullmatch(r'go-backend/cmd/yime-touch-keyboard/(delivery|review_guard_windows|'
                        r'tray(_activation|_follow)?_windows|auto_focus_windows|four_windows|'
                        r'[a-z0-9_]+_test)\.go', name):
            continue
        raise ValueError('Outside reviewed frontend-only scope; fresh native/protocol review required: ' + name)


def native_inputs(tmp, head):
    # Only immutable inputs from the reviewed release. Never use the installed
    # DLL, another checkout's intermediate outputs, or a mutable compiler cache.
    check_changes(git('diff', '--no-renames', '--name-only', BASE, head).splitlines())
    native = tmp / 'pinned'
    native.mkdir()
    with R4.open('rb') as stream:
        require(hashlib.file_digest(stream, 'sha256').hexdigest() == R4_SHA, 'Wrong R4 archive')
        stream.seek(0)
        with zipfile.ZipFile(stream) as z:
            evidence = json.loads(z.read('package-evidence.json'))
            require(evidence['sourceCommit'] == BASE and evidence['architecture'] == 'native-x64',
                    'Wrong native provenance')
            for dest, (kind, filename) in assembly.binary_map('x64').items():
                if kind == 'native':
                    name = 'payload/' + dest
                    (native / filename).write_bytes(z.read(name))
                    require(assembly.digest(native / filename) == evidence['files'][name], 'Wrong native bytes')
    return native


def compile_all(tmp, head):
    env = build_environment('amd64')
    env.update(GIT_DIR=git('rev-parse', '--absolute-git-dir'), GIT_WORK_TREE=str(ROOT),
               GOCACHE=str(OUT / 'go-cache'), GOPROXY='off', PYTHONUTF8='1', YIME_TEST_LIVE_TRAY='0')
    release = native_inputs(tmp, head)
    go = ROOT / 'go-backend'
    print('Go TSF, tray and recovery tests', flush=True)
    tests = run(['go', 'test', '-json', '-count=1', '-run',
                 '^Test(Tray|Candidate31|Guard|RunGuard|Review|Delivery|NoNested|AutoFocus|FourReviewedBoards|'
                 'LostEdit|V2|HostKey|Status|TransportLoss|CommitRequires|IdentityAndReply|WholeBoard|EditPreDispatch)',
                 './internal/tsffrontend', './cmd/yime-touch-keyboard'], env, go)
    events = [json.loads(line) for line in tests.splitlines()]
    passed = {e['Test'] for e in events if e.get('Test') and e['Action'] == 'pass'}
    require({'TestTrayQuickHideBeforeFirstVisit', 'TestTrayFocusDoesNotExpireManualHide',
             'TestGuardCrash', 'TestCandidate31RestartAndReview', 'TestWholeBoardPreDispatchProof',
             'TestLostEditReceiptCannotBeRecoveredByStatus'} <= passed, 'Missing regression coverage')
    skipped = [e['Test'] for e in events if e.get('Test') and e['Action'] == 'skip']
    require(set(skipped) <= {'TestTrayInteractiveShell'}, 'Unexpected skipped tests: ' + str(skipped))
    print('Build runtime, broker and installed four-board TSF frontend', flush=True)
    runtime, broker = tmp / 'Yime18uInstalledRuntime.exe', tmp / 'YimeBroker18u.exe'
    front = tmp / 'frontend'
    run(['go', 'build', '-trimpath', '-ldflags=-X main.installed18uOnly=1', '-o', runtime,
         './cmd/yimecore-trial-runtime'], env, go)
    run(['go', 'build', '-trimpath', '-o', broker, './cmd/yimebroker-18u'], env, go)
    run([sys.executable, 'tools/build_touch_keyboard_desktop.py', '--installed-tsf', '--installed-four',
         '--arch', 'amd64', '--data-dir', DATA, '--output-dir', front], env)
    for exe in (runtime, broker, front / 'YimeTouchKeyboard.exe'):
        stamp = run(['go', 'version', '-m', exe], env)
        require('vcs.revision=' + head in stamp and 'vcs.modified=false' in stamp,
                'Missing clean provenance for ' + exe.name)
    info = assembly.load_json(front / 'manifest.json')
    require(info.get('externalInput') is True and info.get('trayIcon') is True
            and info.get('layouts') == list(desktop.TRAY_LAYOUTS[:4])
            and info.get('popupMap') == desktop.TRAY_LAYOUTS[4], 'Four-board identity mismatch')
    for layout in desktop.TRAY_LAYOUTS:
        require(digest(front / layout) == digest(ROOT / layout), 'Layout mismatch')
    return release, front, dict(goPassed=len(passed), skipped=skipped, nativeMemory='not-run')


def check_inventory(product, simple, files):
    rows = product['files']
    expected = {'payload/' + r['path']: {'bytes': r['bytes'], 'sha256': r['sha256']} for r in rows}
    require(len(rows) == len(expected) == 43, 'Product count or duplicate')
    descriptor = 'payload/installed-18u-product.json'
    expected[descriptor] = files[descriptor]
    require(len(simple['files']) == 44 and
            {'payload/' + r['path']: {'bytes': r['bytes'], 'sha256': r['sha256']}
             for r in simple['files']} == expected, 'Installation inventory mismatch')
    require({k: v for k, v in simple.items() if k != 'files'} == dict(
        format='yime-simple-package-18u-1', product='yimecore-18u', version=VERSION,
        target='windows-amd64', host_architecture='amd64', tsf64_architecture='x64'), 'Wrong target')
    require(files == {**expected, 'product-package.json': files['product-package.json']},
            'Payload changed or unexpected files')


def make_tar(tmp, head, release, front):
    payload, stage = tmp / 'assembled', tmp / 'stage'
    product = assembly.assemble(ROOT, release, tmp, DATA, payload, head, front, 'x64')
    ps(ROOT / 'installer/simple/Build-Package.ps1', Product='yimecore-18u', PayloadRoot=payload,
       OutputRoot=stage, Version=VERSION, Target='windows-amd64')
    files = package.inventory(stage)
    for name in package.INSTALLER:
        require(files.pop(name) == assembly.digest(ROOT / 'installer/simple' / name), 'Installer mismatch')
    check_inventory(product, assembly.load_json(stage / 'product-package.json'), files)
    require(files['payload/installed-18u-product.json'] == assembly.digest(payload / 'installed-18u-product.json'),
            'Product descriptor changed')
    disc = tmp / 'disc'
    disc.mkdir()
    tar = disc / 'TEST32.TAR'
    provenance = tmp / 'origins.json'
    provenance.write_text(json.dumps(dict(nativeCommit=BASE, nativeArchiveSHA256=R4_SHA,
                               goCommit=head, version=VERSION), indent=2), encoding='utf-8')
    files[provenance.name] = assembly.digest(provenance)
    with tarfile.open(tar, 'x', format=tarfile.USTAR_FORMAT) as out:
        for name in sorted(files):
            row = tarfile.TarInfo(name)
            row.size = files[name]['bytes']
            with (provenance if name == provenance.name else stage / name).open('rb') as stream:
                out.addfile(row, stream)
    with tarfile.open(tar, 'r:') as archive:
        require(archive.getnames() == sorted(files), 'Archive inventory')
        for member in archive:
            record = files[member.name]
            with archive.extractfile(member) as stream:
                require(member.isfile() and member.size == record['bytes'] and
                        hashlib.file_digest(stream, 'sha256').hexdigest() == record['sha256'], 'Archive mismatch')
    return tar, files


def read_disc(iso, expected):
    require(run([TAR, '-tf', iso]).splitlines() == ['.', 'TEST32.TAR'], 'Unexpected optical media')
    with subprocess.Popen([TAR, '-xOf', iso, 'TEST32.TAR'], stdout=subprocess.PIPE) as p:
        actual = hashlib.file_digest(p.stdout, 'sha256').hexdigest()
        require(p.wait(timeout=60) == 0 and actual == expected, 'Optical readback mismatch')


def build(tmp, head):
    verify(DATA)
    release, front, tests = compile_all(tmp, head)
    print('Verify 43 product + 44 installation records, omit Setup, read back ISO', flush=True)
    tar, files = make_tar(tmp, head, release, front)
    iso = tmp / 'test32.iso'
    ps(HERE / 'dev32-media.ps1', Directory=tar.parent, Destination=iso)
    receipt = dict(schema='yime-dev32-data-v1', version=VERSION, sourceCommit=head,
                   nativeCommit=BASE, nativeArchiveSHA256=R4_SHA,
                   isoSHA256=digest(iso), tarSHA256=digest(tar), tests=tests,
                   manifest=files['product-package.json'], descriptor=files['payload/installed-18u-product.json'],
                   publisherTrust='not-established', installed=False, registered=False)
    read_disc(iso, receipt['tarSHA256'])
    require(clean_head() == head, 'Source changed during build')
    (tmp / 'receipt.json').write_text(json.dumps(receipt, indent=2) + '\n', encoding='utf-8')
    # A failed second replace leaves an unusable pair, rejected by verify/attach.
    iso.replace(OUT / iso.name)
    (tmp / 'receipt.json').replace(OUT / 'receipt.json')
    return receipt


def verify_media(head, pin):
    receipt = assembly.load_json(OUT / 'receipt.json')
    require(receipt['schema'] == 'yime-dev32-data-v1' and receipt['sourceCommit'] == head
            and receipt['version'] == VERSION, 'Stale media')
    iso = OUT / 'test32.iso'
    require(digest(iso) == receipt['isoSHA256'] == pin, 'ISO does not match the independent pin')
    read_disc(iso, receipt['tarSHA256'])
    return receipt


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=['build', 'verify', 'attach'])
    parser.add_argument('--sha256', help='independently recorded ISO SHA-256 for verify or attach')
    args = parser.parse_args()
    if args.action != 'build' and not re.fullmatch('[0-9a-fA-F]{64}', args.sha256 or ''):
        parser.error('verify and attach require --sha256')
    require(not any(os.getenv(k) for k in ('GIT_DIR', 'GIT_WORK_TREE', 'GIT_INDEX_FILE')), 'Foreign Git selection')
    require((ROOT / '.git').is_dir(), 'Use an independent checkout for Go revision stamps')
    for path in [ROOT / '.generated', DATA, OUT, OUT / 'go-cache', OUT / 'build.lock',
                 OUT / 'test32.iso', OUT / 'receipt.json']:
        require(not path.is_symlink() and not path.is_junction(), 'Linked work path')
    OUT.mkdir(parents=True, exist_ok=True)
    with (OUT / 'build.lock').open('a+b') as lock:
        msvcrt.locking(lock.fileno(), msvcrt.LK_NBLCK, 1)
        head = clean_head()
        if args.action == 'build':
            with tempfile.TemporaryDirectory(dir=OUT) as tmp:
                receipt = build(Path(tmp), head)
        else:
            receipt = verify_media(head, args.sha256.lower())
            if args.action == 'attach':
                print(ps(HERE / 'dev32-dvd.ps1', Sha256=args.sha256.lower(), Commit=head))
        print(json.dumps(receipt, indent=2))


if __name__ == '__main__':
    main()
