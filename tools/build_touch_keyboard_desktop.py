"""Build the complete isolated CN134 Chinese desktop portable package (18u)."""
from pathlib import Path
import argparse
import json
import os
import shutil
import subprocess

from touch_keyboard_resources import ROOT, LOCK, NAMES, digest, generated, verify
from touch_keyboard_build_environment import build_environment

ASSETS = (
    'prototypes/touch-terminal/data/physical-layout.json',
    'prototypes/touch-terminal/encoding/manual_key_layout.resolved.json',
    'prototypes/touch-terminal/encoding/yime_yinyuan_layout.json',
    'go-backend/input_methods/yime/data/fonts/YinYuan-Regular.ttf',
    'internal_data/yime_syllable_decomposition.tsv',
)
PROFILE = 'prototypes/touch-terminal/desktop/profiles/'
NATIVE_CN_MATRIX = (
    'docs/testing/touch-keyboard/2026-12-13/yime-touch-keyboard-layout-cn-custom-matrix.json',
    'docs/testing/touch-keyboard/2026-12-13/yime-touch-keyboard-cn-phase1-contract.json',
)
TRAY_LAYOUTS = tuple('go-backend/cmd/yime-touch-keyboard/fourboards/' + name + '.json'
                     for name in ('CN55-13-punctuation-swipe', 'EN55-14A-56-keys',
                                  'Compact-01-48-keys', 'Compact-05-shared-symbols', 'popup'))
LAUNCHERS = {
    'Start Keyboard.cmd': '',
    'Start Main Area.cmd': '',
    'Start Preview.cmd': ' --preview',
    'Start Touch Screen Keyboard.cmd': ' --touch-ui --theme dark --key-sound click',
    'Start Touch Screen Preview.cmd': ' --preview --touch-ui --theme dark --key-sound click',
    'Start English Only.cmd': ' --english-only',
    'Start Full Keyboard.cmd': ' --profile '+PROFILE+'full-size.json',
    'Start Left Area.cmd': ' --numeric-zones left --remove-gutters',
    'Start Right Area.cmd': ' --numeric-zones right --remove-gutters',
    # Frozen candidates retain their existing English-only behavior.
    'Start 17u Main Area.cmd': ' --english-only --profile '+PROFILE+'main-17u.json',
    'Start 23u Keyboard.cmd': ' --english-only --profile '+PROFILE+'full-23u.json',
}


def stage_resources(output, data):
    verify(data)
    for name in ASSETS:
        dest = output / name
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(ROOT / name, dest)
    shutil.copytree(ROOT / PROFILE, output / PROFILE)
    (output / 'data').mkdir()
    for name in NAMES:
        shutil.copyfile(data / name, output / 'data' / name)
    shutil.copyfile(LOCK, output / 'resources.lock.json')
    shutil.copyfile(ROOT / 'prototypes/touch-terminal/desktop/USER_GUIDE.zh-CN.md', output / 'USER_GUIDE.zh-CN.md')
    for name, args in LAUNCHERS.items():
        body = '@echo off\r\nstart "" /d "%~dp0" "%~dp0YimeTouchKeyboard.exe"'+args+'\r\n'
        (output/name).write_bytes(body.encode('ascii'))
    (output/'Check Package.cmd').write_bytes(b'@echo off\r\n"%~dp0YimeTouchKeyboard.exe" --check-package --data-report "%~dp0package-check.json"\r\nif errorlevel 1 (echo Package check FAILED) else (echo Package check PASSED - see package-check.json)\r\npause\r\n')
    (output/'README.txt').write_text('''音元桌面触摸键盘：18u 完整中文便携实验包

完整解压后双击 Start Keyboard.cmd（或 YimeTouchKeyboard.exe）。
主区为 18u / 100 键 / 342.90 mm。先在目标文本区放置光标，
再点键盘“绑定目标”。组合只在键盘内显示，明确确认后才发送。
先阅读 USER_GUIDE.zh-CN.md。无需源码、Go、Python、网络或已安装输入法。

Start Preview.cmd：只写窗口内文本，不向宿主发送。
Start Touch Screen Keyboard.cmd / Start Touch Screen Preview.cmd：新增触屏试用视图。
18u宽，主体84键纵向为原设计80%，加18个等宽同高控制键，共102键；设置、帮助、
编辑和退出替换原功能行；顶部文字和翻页区随盘面校准尺寸调整。不会自动改变宿主窗口尺寸。
省略 --touch-ui 仍是原完整100键视图。两种视图的测试记录不能互相继承。
Start English Only.cmd：保留旧版英文输入路径。
Start Full Keyboard.cmd：原 24.75u 全盘；Left/Right 保留一侧数字区。
17u / 23u 为冻结候选，仍为旧英文路径，不开展另一条开发或验收路线。
未实施“缩短 1 毫米”。

Check Package.cmd：检查资源及三模式中文内存选词，生成 package-check.json。
该检查不打开键盘窗口、不向应用发送输入；失败时不得沿用旧报告。
程序启动时核对编译绑定的 resources.json 及所有资源 SHA-256。
资源缺失/修改/混包时失败，请完整解压同一包到新目录。
不要手工编辑包内 profile、字体或词典；可用命令行调整屏幕毫米和标尺校准。
manifest.json 记录源码、架构、资源与文件身份；SHA-256 不是数字签名。

完整词典每次启动生成独立临时索引，正常关闭后清理。没有用户词库、学习
迁移或已安装产品回退。字体仅在本进程私有加载，不安装到系统。
首次加载需等待，不要连续重复启动。最小化后点任务栏恢复；Ctrl+Alt+K 切换最小化/恢复。

失焦、最小化、帮助或发送结果不明后停止，核对正文后重新绑定；不自动重放。
SendInput 不能原子绑定窗口，发送计数不是宿主接受结论。
手指、触控笔、真实应用与 ARM64 原生验收均须另行观察。
ARM64 包仅交叉构建。未修改已安装输入法、默认输入法或用户数据。
''', encoding='utf-8', newline='\n')


def build(output: Path, arch: str, data: Path, installed_tsf=False, native_cn_candidate=False,
          cn55_identity=False, tray_preview=False, installed_four=False):
    if installed_four and (not installed_tsf or native_cn_candidate or cn55_identity or tray_preview or arch!='amd64'):
        raise ValueError('Four-board installation requires the matching x64 installed TSF product')
    if tray_preview and not (installed_tsf and native_cn_candidate and cn55_identity):
        raise ValueError('Tray preview requires the isolated native CN55 resource set')
    if cn55_identity and not native_cn_candidate:
        raise ValueError('CN55 identity may only be used in a non-installable native CN preflight')
    if native_cn_candidate and (not installed_tsf or (arch != 'amd64' and not cn55_identity)):
        raise ValueError('native CN preflight requires installed-TSF; ARM64 requires the isolated CN55 identity')
    if arch not in ('amd64', 'arm64'):
        raise ValueError('desktop frontend requires amd64 or arm64')
    env = build_environment(arch)
    output = generated(output)
    if output == ROOT/'.generated' or output.exists() and any(output.iterdir()):
        raise ValueError('Choose a new empty package directory under .generated/; existing packages are preserved')
    verify(data)
    output.mkdir(parents=True, exist_ok=True)
    stage_resources(output, data)
    if installed_tsf:
        # Remove only the launchers just generated in this fresh output.
        # The installed build itself also refuses legacy SendInput entry modes.
        for name in LAUNCHERS:
            (output / name).unlink()
        (output / 'Start Installed Touch Keyboard.cmd').write_bytes(b'@echo off\r\nstart "" /d "%~dp0" "%~dp0YimeTouchKeyboard.exe" --touch-ui --theme dark --key-sound click\r\n')
        (output / 'Start Local Preview.cmd').write_bytes(b'@echo off\r\nstart "" /d "%~dp0" "%~dp0YimeTouchKeyboard.exe" --preview --touch-ui --theme dark\r\n')
        (output / 'Check Package.cmd').write_bytes(b'@echo off\r\nset "YIME18U_CHECK_REPORT=%TEMP%\\Yime18u-package-check-%RANDOM%-%RANDOM%.json"\r\n"%~dp0YimeTouchKeyboard.exe" --check-package --data-report "%YIME18U_CHECK_REPORT%"\r\nif errorlevel 1 (echo Package check FAILED) else (echo Package check PASSED)\r\necho Report: %YIME18U_CHECK_REPORT%\r\npause\r\n')
        guide = ROOT / 'prototypes/touch-terminal/desktop/INSTALLED_TSF.zh-CN.md'
        shutil.copyfile(guide, output / 'USER_GUIDE.zh-CN.md')
        (output / 'README.txt').write_text('18u installed TSF frontend candidate. Install the matching complete package first.\nStart Installed Touch Keyboard.cmd requires its own installation descriptor and active 18u profile.\nStart Local Preview.cmd stays inside the keyboard window. No SendInput fallback.\nSee USER_GUIDE.zh-CN.md. Not physical or ordinary-application acceptance evidence.\n', encoding='utf-8')
    if installed_four or native_cn_candidate:
        for path in (TRAY_LAYOUTS if tray_preview or installed_four else NATIVE_CN_MATRIX):
            dest = output / path
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(ROOT / path, dest)
    if installed_four:
        (output / 'Start Installed Touch Keyboard.cmd').write_bytes(b'@echo off\r\nstart "" /d "%~dp0" "%~dp0YimeTouchKeyboard.exe" --key-sound click\r\n')
        (output / 'Start Local Preview.cmd').write_bytes(b'@echo off\r\nstart "" /d "%~dp0" "%~dp0YimeTouchKeyboard.exe" --preview\r\n')
        guide = ROOT / 'prototypes/touch-terminal/desktop/INSTALLED_FOUR.zh-CN.md'
        for name in ('README.txt','USER_GUIDE.zh-CN.md'):
            shutil.copyfile(guide, output / name)
    if native_cn_candidate:
        # This artifact is not an installer and deliberately supplies no
        # registered launcher until a separate product identity is verified.
        (output / 'Start Installed Touch Keyboard.cmd').unlink()
        (output / 'Start Local Preview.cmd').write_bytes(b'@echo off\r\n"%~dp0YimeTouchKeyboard.exe" --preview --native-cn-phase1 --key-sound click\r\n')
        (output / 'README.txt').write_text(
            'Native CN 18u x 5.5u registered-frontend development preflight.\n'
            'No installer, registration, or approved live host entry is included.\n'
            'Never copy over a registered installation. Use the local preview or package check only.\n', encoding='utf-8')
        shutil.copyfile(output / 'README.txt', output / 'USER_GUIDE.zh-CN.md')
    if tray_preview:
        guide = (
            '音元拼音（56键触摸盘） · 双图标试用版\n\n'
            '解压整个目录后双击 YimeTouchKeyboard.exe。首次加载词典需要几秒。\n'
            '中文盘 13 / 英文盘 14A。点底行语言键切换，点右上角键盘图标进入压缩主盘 01。\n'
            '压缩盘点「符」进入共用符号盘 05，点「返回」回主盘，点底行键盘图标恢复大盘。\n'
            '点齿轮切换大盘横向扩展或压缩盘放大。默认按系统报告的尺寸估算，窄屏自动切到压缩盘。\n'
            '上方试写栏只显示本地内容。中文组码后可点候选或按空格确认，切盘保留组码。\n'
            '大盘空闲候选区可点英文字母或扩展符号。支持 Shift、上下滑、成对标点和长按滑选。\n'
            '上滑 Tab、符或返回取消组码，上滑退格向右删除。Ctrl、Alt、表情和语音为预留键。\n\n'
            'Windows 的触摸键盘按钮由系统管理。音元键盘在通知区域增加独立的绿色键盘图标，可能在隐藏图标中。\n'
            '盘面右上角退出键收起到托盘。单击绿色图标、按可用的 Ctrl+Alt+K 或再次启动可恢复。\n'
            '右击图标选择“彻底退出触摸键盘”结束进程。\n\n'
            '本包只在本地窗口内试按，不能向其他应用写入，不安装输入法，不接管系统键盘。\n'
        )
        for name in ('README.txt', 'USER_GUIDE.zh-CN.md'):
            (output / name).write_text(guide, encoding='utf-8')
    git = ['git', '-c', 'core.fsmonitor=false']
    head = subprocess.check_output(git+['rev-parse','HEAD'], cwd=ROOT, text=True).strip()
    dirty = bool(subprocess.check_output(git+['status','--porcelain'], cwd=ROOT, text=True).strip())
    if os.environ.get('GITHUB_ACTIONS') == 'true' and dirty:
        raise ValueError('CI package requires a clean source checkout')
    resources = {'schemaVersion': 1, 'scope': 'isolated-cn134-portable-resources',
                 'sourceCommit': head, 'sourceChanges': dirty, 'architecture': 'windows-'+arch,
                 'files': {p.relative_to(output).as_posix(): digest(p) for p in sorted(output.rglob('*')) if p.is_file()}}
    resource_file = output/'resources.json'
    resource_file.write_text(json.dumps(resources, ensure_ascii=False, indent=2)+'\n', encoding='utf-8', newline='\n')
    exe = output/'YimeTouchKeyboard.exe'
    extra = ' -X main.installedTSFOnly=1' if installed_tsf else ''
    if installed_four:
        extra += ' -X main.installedFourPackage=1 -X main.installedNativeCNPackage=1'
    if native_cn_candidate:
        extra += ' -X main.installedNativeCNPackage=1'
    if tray_preview:
        extra += ' -X main.trayPreviewOnly=1'
    tags = ['-tags=yime_cn55_acceptance'] if cn55_identity else []
    subprocess.run(['go','build','-trimpath',*tags,f'-ldflags=-H=windowsgui -X main.portableResourcesSHA256={digest(resource_file)}{extra}',
                    '-o',str(exe),'./cmd/yime-touch-keyboard'], cwd=ROOT/'go-backend', env=env, check=True)
    manifest = {'schemaVersion': 2, 'scope': 'uninstalled-desktop-touch-keyboard-chinese-experiment',
                'architecture': 'windows-'+arch, 'sourceCommit': head, 'sourceChanges': dirty,
                'goVersion': subprocess.check_output(['go','version'], env=env, text=True).strip(),
                'developmentBaseline': 'main-18u', 'defaultLauncher': 'Start Keyboard.cmd',
                'defaultMode': 'chinese-host-explicit-target-binding', 'defaultProfile': PROFILE+'main-only.json',
                'unitMM': 19.05, 'mainWidthU': 18, 'mainWidthMM': 342.9, 'mainKeyCount': 100,
                'touchScreenView': {'version': 'touch-screen-v2', 'flag': '--touch-ui',
                    'mainWidthU': 18, 'boardHeightU': 5.7, 'bodyKeyHeightScale': 0.8,
                    'controlHeightU': 0.8, 'controlWidthU': 1, 'controlCount': 18,
                    'reservedControlCount': 3, 'keyCount': 102,
                    'keycapStyle': {'version': 'raised-all-keys-v2',
                                    'scope': 'touch-board-and-pagers', 'hitGeometryChanged': False,
                                    'horizontalInsetU': 0.04, 'verticalInsetU': 0.03,
                                    'depthU': 0.025, 'bevelU': 0.012, 'extraCornerLegendInsetU': 0.05,
                                    'shapedKeyLabelArea': 'lower-wide-face', 'controlLabels': 'centered-face'},
                    'candidateStyle': {'version': 'raised-centered-v1',
                                       'frame': 'shared-keycap', 'text': 'plain-palette-text',
                                       'alignment': 'centered-multiline-block', 'hitGeometryChanged': False,
                                       'fontSizeChanged': False},
                    'headerSizing': {'policy': 'display-board-units', 'statusHeightU': 0.30,
                                     'candidateHeightU': 0.8, 'pagerWidthU': 1, 'pagerHeightU': 0.8,
                                     'marginU': 0.04, 'minimumPixels': {'status': 32, 'row': 1, 'pager': 1, 'margin': 6}},
                    'hardwareAcceptance': False},
                'main17Status': 'frozen-optional-candidate', 'full23Status': 'frozen-optional-candidate',
                'resourceArchiveSHA256': json.loads(LOCK.read_text())['archiveSHA256'],
                'portableResourcesSHA256': digest(resource_file), 'completeChineseResources': True,
                'hardwareAcceptance': False, 'installedProductAcceptance': False,
                'arm64NativeAcceptance': False,
                'files': {p.relative_to(output).as_posix(): digest(p) for p in sorted(output.rglob('*')) if p.is_file()}}
    if os.environ.get('GITHUB_ACTIONS') == 'true':
        manifest['ci'] = {'runURL': f"https://github.com/{os.environ['GITHUB_REPOSITORY']}/actions/runs/{os.environ['GITHUB_RUN_ID']}",
                          'event': os.environ.get('GITHUB_EVENT_NAME'),
                          'attempt': os.environ.get('GITHUB_RUN_ATTEMPT'),
                          'checkoutCommit': head}
    if installed_tsf:
        manifest.update(scope='installed-18u-tsf-frontend-candidate', defaultLauncher='Start Installed Touch Keyboard.cmd',
                        defaultMode='installed-tsf-auto-focus', sendInputFallback=False,
                        frontendProtocol={'version': 2, 'pipePrefix': 'Yime18u.Frontend.v2.'},
                        defaultWindowSizing='fit-work-area', physicalCalibrationIndependent=True)
    if native_cn_candidate:
        manifest.pop('touchScreenView')
        manifest.update(scope='native-cn-registered-frontend-preflight-only', defaultLauncher='Start Local Preview.cmd',
                        defaultMode='local-preview', defaultProfile=None, mainKeyCount=88,
                        nativeCNBoard={'widthU': 18, 'heightU': 5.5, 'keyCount': 88},
                        registrationExecuted=False, userMachineExecutionApproved=False,
                        sideBySideIdentityVerified=False)
    if cn55_identity:
        suffix = '-arm64' if arch == 'arm64' else ''
        candidate = json.loads((ROOT / f'tools/yimecore/18u-cn55-acceptance-product{suffix}.json').read_text(encoding='utf-8'))
        identity = candidate['identity']
        manifest.update(scope='native-cn55-side-by-side-identity-preflight-only',
                        frontendProtocol={'version': 2, 'pipePrefix': identity['frontend_pipe_prefix']},
                        packageProduct=identity['package_product'],
                        liveInstallationApproved=False)
    if tray_preview:
        manifest.update(scope='native-cn55-local-tray-preview', defaultLauncher='YimeTouchKeyboard.exe',
                        defaultMode='local-tray-preview')
    if tray_preview or installed_four:
        manifest.pop('touchScreenView',None)
        manifest.update(externalInput=installed_four, trayIcon=True, defaultProfile=None,
                        mainKeyCount=82, defaultWindowSizing='physical-auto',
                        nativeCNBoard={'widthU': 18, 'heightU': 5.5, 'keyCount': 82, 'characterKeys': 56},
                        compactBoard={'widthU': 10, 'heightU': 7, 'keyCount': 60, 'characterKeys': 48},
                        layouts=list(TRAY_LAYOUTS[:4]), popupMap=TRAY_LAYOUTS[4])
    (output/'manifest.json').write_text(json.dumps(manifest,ensure_ascii=False,indent=2)+'\n',encoding='utf-8',newline='\n')
    print(output)
    print('Executable SHA-256:',digest(exe))


if __name__ == '__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output-dir',type=Path,default=ROOT/'.generated/touch-keyboard-desktop')
    parser.add_argument('--arch',choices=['amd64','arm64'],default='amd64')
    parser.add_argument('--data-dir',type=Path,default=ROOT/'.generated/touch-keyboard-resources')
    parser.add_argument('--installed-tsf',action='store_true',help='build the independent installed TSF frontend, no SendInput entry')
    parser.add_argument('--native-cn-candidate',action='store_true',help='build an offline-only x64 registered-frontend preflight candidate')
    parser.add_argument('--cn55-identity',action='store_true',help='use separate compile-time CN55 identity; still no installer or registration')
    parser.add_argument('--tray-preview',action='store_true',help='standalone CN55 tray preview, never sends host input')
    parser.add_argument('--installed-four',action='store_true',help='package the four layouts for the dedicated installed x64 TSF frontend')
    args=parser.parse_args()
    build(args.output_dir,args.arch,args.data_dir,args.installed_tsf,args.native_cn_candidate,args.cn55_identity,args.tray_preview,args.installed_four)
