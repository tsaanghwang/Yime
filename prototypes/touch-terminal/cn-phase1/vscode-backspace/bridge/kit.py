"""Stage a self-contained x64 lab beside the checkout, never an install payload."""
import argparse
import hashlib
import json
from pathlib import Path
import shutil


def sha256(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


cli = argparse.ArgumentParser()
for name in ('repo', 'build', 'data', 'destination'):
    cli.add_argument(name, type=Path)
args = cli.parse_args()
source = Path(__file__).resolve().parent
dest = args.destination.resolve()
dest.mkdir(parents=True, exist_ok=False)
(dest / 'go-backend/cmd/yime-touch-keyboard').mkdir(parents=True)
# Keep the working directory in archives even with extractors that skip empty folders.
(dest / 'go-backend/cmd/yime-touch-keyboard/.keep').touch()
assets = (
    'prototypes/touch-terminal/data/physical-layout.json',
    'prototypes/touch-terminal/encoding/yime_yinyuan_layout.json',
    'prototypes/touch-terminal/encoding/manual_key_layout.resolved.json',
    'docs/testing/touch-keyboard/2026-12-13/yime-touch-keyboard-cn-phase1-contract.json',
    'docs/testing/touch-keyboard/2026-12-13/yime-touch-keyboard-layout-cn-custom-matrix.json',
    'go-backend/input_methods/yime/data/fonts/YinYuan-Regular.ttf',
)
for name in assets:
    (dest / name).parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(args.repo / name, dest / name)
for path in source.glob('*.cjs'):
    shutil.copyfile(path, dest / path.name)
shutil.copyfile(source / 'README.md', dest / 'README.md')
shutil.copyfile(args.build / 'cn55-driver.exe', dest / 'cn55-driver.exe')
manifest = args.data / 'ascii_keyboard_manifest.json'
info = json.loads(manifest.read_text(encoding='utf8'))
(dest / 'data').mkdir()
shutil.copyfile(manifest, dest / 'data' / manifest.name)
for mode in ('variable', 'full', 'shorthand'):
    name = f'yime_{mode}.dict.yaml'
    target = dest / 'data' / name
    shutil.copyfile(args.data / name, target)
    if sha256(target) != info['dictionary_sha256'][name]:
        raise ValueError(f'Lab dictionary mismatch: {name}')
entries = [f'{sha256(p)}  {p.relative_to(dest).as_posix()}\n'
           for p in sorted(dest.rglob('*')) if p.is_file()]
(dest / 'SHA256SUMS').write_text(''.join(entries), encoding='utf8')
print('Staged', len(entries), 'files')
