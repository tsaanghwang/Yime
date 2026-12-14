"""Stage and verify a no-publication CN55 registration cycle in one disposable hosted VM."""
import argparse
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import winreg

from assemble_installed_18u import DATA, RESOURCES, amd64, digest, load_json, regular

ROOT = Path(__file__).resolve().parents[2]
REF = 'refs/heads/validation/cn55-registration-20261214'
PRODUCT_DESCRIPTOR = '18u-cn55-acceptance-product.json'
PRODUCTION_DESCRIPTOR = '18u-touch-product.json'


def require(ok, reason):
    if not ok:
        raise RuntimeError(reason)


def json_write(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


def assert_plain(path):
    for p in (path, *path.parents):
        require(not p.is_symlink() and not p.is_junction(), f'linked path refused: {p}')


def hosted_install_root(acceptance):
    for key, want in {'GITHUB_ACTIONS': 'true', 'RUNNER_ENVIRONMENT': 'github-hosted',
                      'GITHUB_REPOSITORY': 'tsaanghwang/Yime', 'GITHUB_REF': REF}.items():
        require(os.environ.get(key) == want, 'refuse registration outside scoped hosted Windows job')
    require(sys.platform == 'win32', 'hosted native Windows required')
    raw = Path(os.environ.get('RUNNER_TEMP', ''))
    require(raw.is_absolute(), 'absolute runner temp required')
    assert_plain(raw)
    temp = raw.resolve(strict=True)
    require(temp != Path(temp.anchor), 'runner temp cannot be drive root')
    root = temp / acceptance['identity']['install_directory']
    require(root.parent == temp and root.name == 'YimeCore 18u CN55 Acceptance', 'unexpected temporary install root')
    assert_plain(root)
    return root


def stage(output, native, gobin, frontend, data, source):
    accept = load_json(ROOT / 'tools/yimecore' / PRODUCT_DESCRIPTOR)
    original = load_json(ROOT / 'tools/yimecore' / PRODUCTION_DESCRIPTOR)
    i, prod = accept['identity'], original['identity']
    require(accept['installable'] is False and accept['scope']['user_machine_execution_approved'] is False, 'preflight identity only')
    for k in ('clsid', 'profile', 'product_key', 'install_directory', 'state_directory', 'endpoint_family'):
        require(i[k].casefold() != prod[k].casefold(), 'mixed production identity')
    require(isinstance(source, str) and re.fullmatch('[0-9a-f]{40}', source), 'exact source commit required')
    require(output.name == i['install_directory'] and not output.exists(), 'create a new explicit test directory only')
    assert_plain(output)
    inputs = {}
    for name in ('YimeTextService18u.dll', 'Yime18uProductRegistration.exe', 'YimeTouchRegisteredFormalHostTests.exe'):
        inputs['x64/' + name] = native / name
    for name in ('YimeBroker18u.exe', 'Yime18uInstalledRuntime.exe'):
        inputs['bin/' + name] = gobin / name
    for target, resource in RESOURCES.items():
        if target.endswith(PRODUCTION_DESCRIPTOR):
            target = target.replace(PRODUCTION_DESCRIPTOR, PRODUCT_DESCRIPTOR)
            resource = resource.replace(PRODUCTION_DESCRIPTOR, PRODUCT_DESCRIPTOR)
        inputs[target] = ROOT / resource
    lock = load_json(inputs['source/prototypes/touch-terminal/desktop/resources.lock.json'])['files']
    for name in DATA:
        p = data / name
        require(digest(p) == lock[name], 'incorrect locked data: ' + name)
        inputs['data/' + name] = p
    m = load_json(frontend / 'manifest.json')
    require(m['scope'] == 'native-cn55-side-by-side-identity-preflight-only'
            and m['liveInstallationApproved'] is False and m['sourceCommit'] == source
            and m['sourceChanges'] is False and m['architecture'] == 'windows-amd64'
            and m['packageProduct'] == i['package_product'] and m['sendInputFallback'] is False
            and m['frontendProtocol'] == {'version': 2, 'pipePrefix': i['frontend_pipe_prefix']}
            and m['nativeCNBoard'] == {'widthU': 18, 'heightU': 5.5, 'keyCount': 88}, 'frontend identity/geometry mismatch')
    file_set = {x.relative_to(frontend).as_posix() for x in frontend.rglob('*') if x.is_file()}
    require(file_set == set(m['files']) | {'manifest.json'}, 'unexpected frontend members')
    for name in sorted(file_set):
        p = regular(frontend / name)
        require(name == 'manifest.json' or digest(p)['sha256'] == m['files'][name], 'frontend member changed')
        inputs['frontend/' + name] = p
    require('frontend/Start Installed Touch Keyboard.cmd' not in inputs, 'production launcher refused')
    new_pipe, old_pipe = i['frontend_pipe_prefix'], 'Yime18u.Frontend.v2.'
    for path, encoding in [(inputs['x64/YimeTextService18u.dll'], 'utf-16-le'), (inputs['frontend/YimeTouchKeyboard.exe'], 'ascii')]:
        raw = regular(path).read_bytes()
        require(new_pipe.encode(encoding) in raw and old_pipe.encode(encoding) not in raw, 'binary endpoint identity mismatch')
    for key, path in inputs.items():
        if key.endswith(('.dll', '.exe')):
            amd64(path)
    output.mkdir(parents=False, exist_ok=False)
    rows = []
    for name, source_path in sorted(inputs.items()):
        source_path = regular(source_path)
        before = digest(source_path)
        dest = output / name
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(source_path, dest)
        require(digest(dest) == before, 'copy verification failed: '+name)
        rows.append({'path': name, **before})
    product = i['package_product']
    desc = output/'installed-18u-product.json'
    json_write(desc, dict(schema='installed-18u-product-v1', product=product, sourceCommit=source,
        identity={'clsid':i['clsid'], 'profile':i['profile']}, architecture='native-x64',
        language='CN',mode='variable',autostart=False,files=rows))
    (output/'.setup').mkdir()
    json_write(output/'.setup/product-package.json', dict(format='yime-simple-package-18u-1',
        product=product,target='windows-amd64',version=accept['version'],host_architecture='amd64',
        tsf64_architecture='x64',files=rows+[{'path':desc.name, **digest(desc)}]))
    json_write(output/'.yime-product.json', dict(format='yime-simple-install-1', product=product,
        target='windows-amd64',version=accept['version']))
    print('PASS: clean source, 5.5u, separate profile, PE and complete anchor inventory', flush=True)


def snapshot_tree(hive, path, view, depth=0):
    require(depth < 12, 'unexpected registry depth')
    try:
        key = winreg.OpenKey(hive, path, 0, winreg.KEY_READ | view)
    except FileNotFoundError:
        return None
    with key:
        sub, values, _ = winreg.QueryInfoKey(key)
        require(sub < 256 and values < 256, 'unexpected registry size')
        out = sorted(winreg.EnumValue(key, n) for n in range(values))
        children = {name:snapshot_tree(hive, path+'\\'+name, view, depth+1)
                    for name in [winreg.EnumKey(key,n) for n in range(sub)]}
        return (out, children)


def foreign_and_default(production_clsid):
    result = []
    for hive in (winreg.HKEY_CURRENT_USER, winreg.HKEY_LOCAL_MACHINE):
        for view in (winreg.KEY_WOW64_32KEY, winreg.KEY_WOW64_64KEY):
            for prefix in (r'SOFTWARE\Classes\CLSID', r'SOFTWARE\Microsoft\CTF\TIP'):
                result.append(snapshot_tree(hive, prefix + '\\' + production_clsid, view))
    with subprocess.Popen(['pwsh','-NoProfile','-Command',
         '$ErrorActionPreference="Stop"; @(Get-WinDefaultInputMethodOverride | Select-Object InputMethodTip) | ConvertTo-Json -Compress'],
         stdout=subprocess.PIPE, stderr=subprocess.PIPE) as p:
        out, _ = p.communicate(timeout=25)
        require(p.returncode == 0, 'cannot query default input profile')
    try:
        with winreg.OpenKey(winreg.HKEY_CURRENT_USER, r'Keyboard Layout\Preload') as key:
            first = winreg.QueryValueEx(key, '1')
    except FileNotFoundError:
        first = None
    return (result, out.strip(), first)


def check_formal_host(root):
    """One installed-runtime invocation targeting only its own test document."""
    controller = regular(root / 'bin/Yime18uInstalledRuntime.exe')
    anchor = digest(regular(root / 'installed-18u-product.json'))['sha256']
    with tempfile.TemporaryDirectory(prefix='cn55-formal-', dir=root.parent) as scratch:
        evidence = Path(scratch) / 'evidence'
        r = subprocess.run([str(controller), '--installed-18u-check', '--install-root', str(root),
                            '--manifest-sha256', anchor, '--evidence-dir', str(evidence),
                            '--confirm', 'once-installed-18u-host'],
                           cwd=controller.parent, capture_output=True, timeout=190)
        report = json.loads(r.stdout.decode('utf-8'))
        print('Installed runtime: ' + json.dumps(report, ensure_ascii=True), flush=True)
        if r.returncode:
            diagnostic = evidence / 'host-stderr.jsonl'
            if diagnostic.is_file() and diagnostic.stat().st_size <= 65536:
                print(diagnostic.read_text(encoding='utf-8', errors='replace'), flush=True)
        require(r.returncode == 0 and report['status'] == 'evidence-consistent'
                and report['readbackEvidenceConsistent'] is True and report['hostExitSucceeded'] is True
                and report['brokerExitSucceeded'] is True and report['registrationMutationRequested'] is False,
                'registered formal own-document commit not verified')
        print('PASS cn55-registered-own-document-commit', flush=True)


def cycle(root, probe):
    tool = root/'x64/Yime18uProductRegistration.exe'
    dll = root/'x64/YimeTextService18u.dll'
    old = load_json(ROOT/'tools/yimecore'/PRODUCTION_DESCRIPTOR)['identity']['clsid']
    identity = load_json(ROOT/'tools/yimecore'/PRODUCT_DESCRIPTOR)['identity']
    before = foreign_and_default(old)
    def call(op, with_dll=False, allow_failure=False):
        r = subprocess.run([str(tool),op]+([str(dll)] if with_dll else []),
                           cwd=tool.parent, capture_output=True, timeout=65)
        stdout = r.stdout.decode('ascii','replace').replace('\r','')
        if r.returncode and not allow_failure:
            print(r.stderr.decode('ascii','replace'))
            raise RuntimeError(f'{op} failed: exit {r.returncode}')
        return r.returncode, stdout
    require('profile_count=0' in call('verify-absent')[1], 'candidate not absent initially')
    try:
        call('register', True)
        require('owned=true' in call('check-owned', True)[1], 'new registration is not exactly owned')
        _, status = call('status')
        # The installer already required a complete persistent shape. A fresh
        # API enumeration can lag (profile_count=0); verify the exact owned leaf.
        leaf = '\\'.join((r'SOFTWARE\Microsoft\CTF\TIP', identity['clsid'],
                          'LanguageProfile', '0x00000804', identity['profile']))
        persisted_profile = snapshot_tree(winreg.HKEY_LOCAL_MACHINE, leaf, winreg.KEY_WOW64_64KEY)
        require('com_registered=true' in status and 'tip_registered=true' in status
                and persisted_profile is not None, 'registered persistent identity not visible')
        print('Registered status: ' + ' '.join(x for x in status.splitlines() if x.startswith('profile_count=')), flush=True)
        require(foreign_and_default(old)==before, 'old identity or default changed during register')
        print('PASS: new registration is owned and old identity/default are unchanged', flush=True)
        result = subprocess.run([str(regular(probe.resolve(strict=True)))], cwd=tool.parent,
                                capture_output=True, timeout=25)
        evidence = result.stdout.decode('ascii', 'replace')
        print(evidence, flush=True)
        print(f'CN55 activation probe exit={result.returncode}', flush=True)
        require(result.returncode == 0 and 'PASS cn55-process-activation' in evidence,
                'registered profile activation not verified')
        check_formal_host(root)
    finally:
        # If registration partially failed, only the existing proved-ownership
        # remover may act. Never scan for or delete any foreign registry key.
        if call('verify-absent', allow_failure=True)[0] != 0:
            _, tip = call('unregister-tip', True)
            require('tip_removal_complete=true' in tip and 'com_retained=true' in tip,
                    'first rollback phase did not attest TIP removal and COM retention')
            print('PASS: first rollback phase removed TIP and retained COM', flush=True)
            # A fresh process still enforces final API absence before deleting COM.
            call('unregister', True)
        status = call('verify-absent')[1]
        require(all(s in status for s in ('com_registered=false','tip_registered=false',
            'profile_count=0','categories_registered_count=0')), 'test state survived rollback')
        require(foreign_and_default(old)==before, 'old identity or default changed during rollback')
        require(root == hosted_install_root(load_json(ROOT/'tools/yimecore'/PRODUCT_DESCRIPTOR)), 'rollback root changed')
        require(all(not x.is_symlink() and not x.is_junction() for x in root.rglob('*')), 'recursive removal refused for reparse content')
        shutil.rmtree(root)
        require(not root.exists(), 'test directory survived rollback')
        print('PASS: registration and files removed; old identity/default unchanged', flush=True)


if __name__ == '__main__':
    p=argparse.ArgumentParser(description=__doc__)
    for name in ('native','go','frontend','data'):
        p.add_argument('--'+name,type=Path,required=True)
    p.add_argument('--source', required=True)
    p.add_argument('--lifecycle-stage-only', action='store_true')
    a=p.parse_args()
    root=hosted_install_root(load_json(ROOT/'tools/yimecore'/PRODUCT_DESCRIPTOR))
    if a.lifecycle_stage_only:
        pack = root.parent / 'cn55-lifecycle-input'
        assert_plain(pack)
        pack.mkdir(exist_ok=False)
        output = pack / root.name
        stage(output,a.native,a.go,a.frontend,a.data,a.source)
        json_write(pack/'payload-sha256.json', {
            p.relative_to(output).as_posix(): digest(p) for p in sorted(output.rglob('*')) if p.is_file()
        })
        print('PASS: verified hosted lifecycle input staged; no registration', flush=True)
        sys.exit(0)
    stage(root,a.native,a.go,a.frontend,a.data,a.source)
    cycle(root, a.native / 'YimeCN55ActivationProbe.exe')
    print('PASS cn55-vm-registration-activation-own-document-rollback; no input injection, no external app acceptance')
