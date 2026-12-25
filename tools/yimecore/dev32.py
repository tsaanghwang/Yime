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
# Pin this exact UI and maintenance delta. Never accept arbitrary changes to
# delivery, host, installer or even UI code based on the filename alone.
UI_BASE = 'c7aa6ba2a0865d84446048aa2a61f48685a9fe58'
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
        if re.fullmatch(r'go-backend/cmd/yime-touch-keyboard/[a-z0-9_]+_test\.go', name):
            continue
        raise ValueError('Outside reviewed frontend-only scope; fresh native/protocol review required: ' + name)


def check_scope(head):
    git('merge-base', '--is-ancestor', UI_BASE, head)
    check_changes(git('diff', '--no-renames', '--name-only', UI_BASE, head).splitlines())


def native_inputs(tmp, head):
    # Only immutable inputs from the reviewed release. Never use the installed
    # DLL, another checkout's intermediate outputs, or a mutable compiler cache.
    check_scope(head)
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
               GOCACHE=str(OUT / 'go-cache'), GOPROXY='off', PYTHONUTF8='1', YIME_TEST_LIVE_TRAY='0',
               YIME_TEST_FOUR_DATA=str(DATA), YIME_TEST_FOUR_RENDER=str(tmp))
    release = native_inputs(tmp, head)
    go = ROOT / 'go-backend'
    print('Synthetic migration fixtures + Go TSF, tray and recovery tests', flush=True)
    require('PASS read-only migration' in run([sys.executable, 'tools/powershell/run_checked.py',
            '--edition', 'ps5', '--script', 'installer/simple/tests/Test-31DeliveryMigration.ps1']),
            'Missing installer guard test marker')
    tests = run(['go', 'test', '-json', '-count=1', '-run',
                 '^Test(Tray|Candidate31|Guard|RunGuard|Review|Delivery|NoNested|AutoFocus|Four|'
                 'LostEdit|V2|HostKey|Status|TransportLoss|CommitRequires|IdentityAndReply|WholeBoard|EditPreDispatch)',
                 './internal/tsffrontend', './cmd/yime-touch-keyboard'], env, go)
    events = [json.loads(line) for line in tests.splitlines()]
    passed = {e['Test'] for e in events if e.get('Test') and e['Action'] == 'pass'}
    require({'TestFourGridDictionary', 'TestFourGridRender',
             'TestReviewInstalledFourNoBand', 'TestFourReviewAndSettingsShareProtection',
             'TestTrayQuickHideBeforeFirstVisit', 'TestTrayFocusDoesNotExpireManualHide',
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
    return release, front, dict(goPassed=len(passed), skipped=skipped, nativeMemory='not-run', migrationPS5='pass')


def check_inventory(product, simple, files):
    for manifest in (product, simple):
        require(all(set(r) == {'path', 'bytes', 'sha256'} and type(r['bytes']) is int
                    for r in manifest['files']), 'Invalid manifest rows')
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
    return tar, files


GO_FILES = {'payload/bin/Yime18uInstalledRuntime.exe': 'yimecore-trial-runtime',
            'payload/bin/YimeBroker18u.exe': 'yimebroker-18u',
            'payload/frontend/YimeTouchKeyboard.exe': 'yime-touch-keyboard'}
DESCRIPTOR = 'payload/installed-18u-product.json'
FRONT = 'payload/frontend/manifest.json'
RESOURCES = 'payload/frontend/resources.json'
SIMPLE = 'product-package.json'


def inspect_go(path, head, command):
    env = build_environment('amd64')
    env.update(GOPROXY='off', GOCACHE=str(OUT / 'go-cache'))
    info = json.loads(run(['go', 'version', '-m', '-json', path], env, timeout=30))
    settings = {e['Key']: e['Value'] for e in info['Settings']}
    required = {'vcs.revision': head, 'vcs.modified': 'false', 'GOARCH': 'amd64',
                'GOOS': 'windows', 'CGO_ENABLED': '0', '-trimpath': 'true'}
    require(info['Path'] == 'github.com/tsaanghwang/Yime/go-backend/cmd/' + command
            and required.items() <= settings.items() and len(settings) == len(info['Settings']),
            'Wrong embedded Go provenance: ' + command)


def check_origins(origins, head):
    require(origins == dict(nativeCommit=BASE, nativeArchiveSHA256=R4_SHA, goCommit=head,
                            version=VERSION), 'Wrong internal origins or old ISO')


def audit_tar(tar, tmp, head, receipt):
    # Exact filenames come from the independently pinned R4 inventory, never
    # from an archive path supplied to an extraction primitive.
    with R4.open('rb') as source:
        require(hashlib.file_digest(source, 'sha256').hexdigest() == R4_SHA, 'R4 archive changed')
        source.seek(0)
        with zipfile.ZipFile(source) as z:
            locked = json.loads(z.read('package-evidence.json'))['files']
            reference = json.loads(z.read(DESCRIPTOR))
            reference_front = json.loads(z.read(FRONT))
            reference_resources = json.loads(z.read(RESOURCES))
    names = {k for k in locked if k.startswith('payload/')} | {SIMPLE, 'origins.json'}
    require(len(names) == 46, 'Wrong reference inventory')
    docs = {'payload/frontend/' + s for s in ('README.txt', 'USER_GUIDE.zh-CN.md')}
    dll = 'payload/x64/YimeTextService18u.dll'
    copies = set(GO_FILES) | {dll, DESCRIPTOR, FRONT, RESOURCES, SIMPLE, 'origins.json'}
    files = {}
    # make_tar writes canonical USTAR: reject duplicate, extra, linked, aliased,
    # reordered, extended and trailing entries, including a second archive.
    with tar.open('rb') as stream:
        for name in sorted(names):
            header = stream.read(512)
            row = tarfile.TarInfo.frombuf(header, 'utf-8', 'strict')
            expected = tarfile.TarInfo(name)
            expected.size = row.size
            require(0 <= row.size <= 300 * 1024 * 1024 and
                    header == expected.tobuf(tarfile.USTAR_FORMAT), 'Noncanonical TAR member: ' + name)
            raw = stream.read(row.size)
            pad = -row.size % 512
            require(len(raw) == row.size and stream.read(pad) == bytes(pad), 'Truncated member')
            record = dict(bytes=row.size, sha256=hashlib.sha256(raw).hexdigest())
            if name in copies:
                (tmp / Path(name).name).write_bytes(raw)
            if name == 'origins.json':
                check_origins(assembly.load_json(tmp / name), head)
            if name in docs:
                require(record == assembly.digest(ROOT / 'prototypes/touch-terminal/desktop/INSTALLED_FOUR.zh-CN.md'),
                        'Wrong four-board guide')
            elif name not in GO_FILES and name not in (DESCRIPTOR, FRONT, RESOURCES, SIMPLE, 'origins.json'):
                require(record == locked[name], 'Foreign native or resource file: ' + name)
            files[name] = record
            del raw
        tail = 1024 + (-(stream.tell() + 1024) % tarfile.RECORDSIZE)
        require(stream.read(tail + 1) == bytes(tail), 'Unexpected TAR trailer')
    files.pop('origins.json')
    product = assembly.load_json(tmp / Path(DESCRIPTOR).name)
    reference.update(sourceCommit=head, files=product['files'])
    require(product == reference, 'Wrong product identity or source commit')
    check_inventory(product, assembly.load_json(tmp / SIMPLE), files)
    require(files[SIMPLE] == receipt['manifest'] and files[DESCRIPTOR] == receipt['descriptor'],
            'Receipt disagrees with optical manifests')
    front = assembly.load_json(tmp / 'manifest.json')
    reference_resources.update(sourceCommit=head, files={
        k.removeprefix('payload/frontend/'): r['sha256'] for k, r in files.items()
        if k.startswith('payload/frontend/') and k not in (FRONT, RESOURCES) and k not in GO_FILES})
    resource_hash = files[RESOURCES]['sha256']
    require(assembly.load_json(tmp / 'resources.json') == reference_resources
            and resource_hash.encode('ascii') in (tmp / 'YimeTouchKeyboard.exe').read_bytes(),
            'Incorrect resources or missing executable binding')
    reference_front.update(sourceCommit=head, goVersion=front['goVersion'], portableResourcesSHA256=resource_hash,
                           files={k.removeprefix('payload/frontend/'): r['sha256'] for k, r in files.items()
                                  if k.startswith('payload/frontend/') and k != FRONT})
    require(front == reference_front and front['sourceChanges'] is False
            and front['externalInput'] is True and front['sendInputFallback'] is False,
            'Wrong installed four-board identity or files')
    assembly.frontend_protocol(front, tmp / 'YimeTouchKeyboard.exe', tmp / Path(dll).name)
    for name, command in GO_FILES.items():
        path = tmp / Path(name).name
        assembly.check_pe(path)
        inspect_go(path, head, command)


def read_disc(iso, head, receipt):
    require(run([TAR, '-tf', iso]).splitlines() == ['.', 'TEST32.TAR'], 'Unexpected optical media')
    with tempfile.TemporaryDirectory(dir=OUT) as folder:
        tmp = Path(folder)
        tar = tmp / 'TEST32.TAR'
        with tar.open('xb') as stream:
            subprocess.run([TAR, '-xOf', iso, 'TEST32.TAR'], stdout=stream, check=True, timeout=90)
        require(digest(tar) == receipt['tarSHA256'], 'Optical readback mismatch')
        audit_tar(tar, tmp, head, receipt)


def media_dir(pin):
    require(re.fullmatch('[0-9a-f]{64}', pin), 'Invalid media pin')
    path = OUT / 'media' / pin
    for p in (path.parent, path, path / 'receipt.json', path / 'test32.iso'):
        require(not p.is_symlink() and not p.is_junction(), 'Linked media path')
    return path


def publish(tmp, receipt):
    # Never replace a path that Hyper-V might still have mounted.
    target = media_dir(receipt['isoSHA256'])
    target.parent.mkdir(exist_ok=True)
    staging = tmp / 'publish'
    staging.mkdir()
    (tmp / 'test32.iso').rename(staging / 'test32.iso')
    (staging / 'receipt.json').write_text(json.dumps(receipt, indent=2) + '\n', encoding='utf-8')
    require(not target.exists(), 'Media already published; no replacement permitted')
    staging.rename(target)
    print(target)


def build(tmp, head):
    verify(DATA)
    require(digest(ROOT / 'internal_data/yime_syllable_decomposition.tsv') ==
            'ad4beb24cef782e0d4b8ce5767b45bfdb7e76ec7ea0456f3605405cc897f3f94',
            'Use the checked-in LF bytes for yime_syllable_decomposition.tsv (see dev32.zh-CN.md)')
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
    read_disc(iso, head, receipt)
    require(clean_head() == head, 'Source changed during build')
    publish(tmp, receipt)
    return receipt


def verify_media(head, pin):
    folder = media_dir(pin)
    receipt = assembly.load_json(folder / 'receipt.json')
    require(receipt['schema'] == 'yime-dev32-data-v1' and receipt['sourceCommit'] == head
            and receipt['version'] == VERSION, 'Stale media')
    iso = folder / 'test32.iso'
    require(digest(iso) == receipt['isoSHA256'] == pin, 'ISO does not match the independent pin')
    require(receipt['nativeCommit'] == BASE and receipt['nativeArchiveSHA256'] == R4_SHA
            and receipt['installed'] is False and receipt['registered'] is False, 'Invalid receipt')
    check_scope(head)
    read_disc(iso, head, receipt)
    require(clean_head() == head and digest(iso) == pin, 'Source or media changed during verification')
    return receipt


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=['build', 'verify', 'preflight', 'attach'])
    parser.add_argument('--sha256', help='independently recorded ISO SHA-256 for verify or attach')
    parser.add_argument('--expect-commit', help='additional full commit pin for the mount-time check')
    args = parser.parse_args()
    if args.action == 'preflight':
        print(ps(HERE / 'dev32-dvd.ps1'))
        return
    if args.action != 'build' and not re.fullmatch('[0-9a-fA-F]{64}', args.sha256 or ''):
        parser.error('verify and attach require --sha256')
    require(not any(os.getenv(k) for k in ('GIT_DIR', 'GIT_WORK_TREE', 'GIT_INDEX_FILE')), 'Foreign Git selection')
    require((ROOT / '.git').is_dir(), 'Use an independent checkout for Go revision stamps')
    for path in [ROOT / '.generated', DATA, OUT, OUT / 'go-cache', OUT / 'build.lock',
                 OUT / 'test32.iso', OUT / 'receipt.json']:
        require(not path.is_symlink() and not path.is_junction(), 'Linked work path')
    if args.action == 'attach':
        head, pin = clean_head(), args.sha256.lower()
        verify_media(head, pin)
        print(ps(HERE / 'dev32-dvd.ps1'))
        require(sys.stdin.isatty(), 'Interactive guest checks required before attachment')
        answer = input('仅在本次来宾检查全部通过后输入光盘哈希前 12 位。'
                       '确认基本会话、无共享盘和剪贴板重定向、仅使用 C:\\YimeTest32 下两份本地合成样本，'
                       '且没有打开个人文档。否则直接回车停止。\n')
        require(answer == pin[:12], 'Guest isolation not confirmed')
        print(ps(HERE / 'dev32-dvd.ps1', Action='Attach', Sha256=pin, Commit=head, GuestCheck=answer))
        return
    OUT.mkdir(parents=True, exist_ok=True)
    with (OUT / 'build.lock').open('a+b') as lock:
        msvcrt.locking(lock.fileno(), msvcrt.LK_NBLCK, 1)
        head = clean_head()
        if args.action == 'build':
            with tempfile.TemporaryDirectory(dir=OUT) as tmp:
                receipt = build(Path(tmp), head)
        else:
            require(not args.expect_commit or args.expect_commit == head, 'Commit changed before attachment')
            receipt = verify_media(head, args.sha256.lower())
        print(json.dumps(receipt, indent=2))


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as error:
        raise SystemExit('STOP: ' + str(error)) from None
