"""Compile only a disposable test binary. Never modify the checkout or GOFLAGS."""
from pathlib import Path
import argparse
import json
import subprocess

here = Path(__file__).resolve().parent
cli = argparse.ArgumentParser()
cli.add_argument('repo', type=Path)
cli.add_argument('out', type=Path)
args = cli.parse_args()
base = args.repo.resolve() / 'go-backend'
package = base / 'cmd/yime-touch-keyboard'
out = args.out.resolve()
if out == package or package in out.parents:
    raise ValueError("Use a separate build directory outside the frontend sources")
out.mkdir(exist_ok=True, parents=True)
files = {}


def override(name, changes):
    source = package / name
    data = source.read_text(encoding='utf8')
    for before, after in changes:
        if data.count(before) != 1:
            raise ValueError(f'Unexpected source at {source}: {before}')
        data = data.replace(before, after)
    if (out / name).resolve() == source:
        raise ValueError("Overlay must be a separate file")
    (out / name).write_text(data, encoding='utf8')
    files[str(source)] = str(out / name)

override('host_windows.go', [
    ('tsffrontend.DialWithTrace(t.Process, t.Thread, uint64(t.Window), uint64(t.Focus), trace)', 'dialEditor(t, trace)'),
    ('"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"', ''),
])
override('auto_focus_windows.go', [
    ('if a.h == 0 {', 'if a.h == 0 || a.o.NativeCN {'),
    ('仅确认后的文字通过 TSF 提交', '仅提交到隔离编辑器'),
])
platform = (package / 'platform_windows.go').read_text(encoding='utf8')
hotkey = platform[platform.index('\tif ok, _, _ := U("RegisterHotKey")'):
                  platform.index('\tfmt.Printf("Yime desktop keyboard:')]
if hotkey.count('\n') != 5:
    raise ValueError("Unexpected hotkey block")
override('platform_windows.go', [
    ('a.pollAutoFocus(time.Now())', 'a.pollAutoFocus(time.Now())\n\t\t\teditorTick(a)'),
    ('Yime Native CN Phase 1 (registered TSF)', 'CN55 isolated editor lab'),
    ('Yime 18u 安装版触控键盘 · TSF', 'CN55 isolated editor lab'),
    (hotkey, ''),
    ('a.startEditTrace()', 'a.edits.trace = editorTrace()'),
    ('defer a.saveEditTrace()', 'defer reportEditorTrace(a)'),
    (' Ctrl+Alt+K minimizes/restores.', ''),
    ('Yime 18u 中文宿主输入实验', 'CN55 isolated editor lab'),
    ('Waiting for the dedicated 18u TSF profile in the target document', 'Waiting for the isolated editor'),
])
for name in ('adapter_windows.go', 'bridge_windows_test.go'):
    target = package / ('cn55_' + name)
    if target.exists():
        raise ValueError(f'Overlay collision at {target}')
    files[str(target)] = str(here / name)
overlay = out / 'overlay.json'
overlay.write_text(json.dumps({'Replace': files}), encoding='utf8')
subprocess.run([
    'go', 'test', '-c', '-trimpath', '-tags', 'yime_cn55_acceptance,cn55_vscode_lab',
    '-overlay=' + str(overlay), '-o', str(out / 'cn55-driver.exe'),
    './cmd/yime-touch-keyboard',
], cwd=base, check=True)
