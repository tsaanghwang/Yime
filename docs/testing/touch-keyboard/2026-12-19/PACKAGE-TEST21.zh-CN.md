# test.21 制包说明

日期：2026-12-20。机器：MYCOMPUTER，Windows x64。产品：音元拼音（56键触摸盘），YimeCore 18u，四盘前端。

本说明只覆盖“提交、构建、制包”。不安装，不注册，不改默认输入法，不推送。改动内容和手测计划见同目录的 `edit-keys-test21.zh-CN.md`。

## 为什么要在别处制包

改动是在带沙箱的会话里完成的。沙箱挡住了三步，所以这三步没有在那边跑过：

| 步骤 | 沙箱里的现象 |
| --- | --- |
| `git commit` | 提交钩子要运行 Git 的 `sh.exe`，被拒绝 |
| `cmake` 配置和构建 | 读不到 Visual Studio 实例信息，找不到生成器 |
| 签名观察和制包 | 两处都固定启动 PowerShell 7，启动不了 |

请在没有沙箱的终端里执行本说明。需要 Git、CMake、Visual Studio 2022 生成工具（本机在 `C:\BuildTools`）、Go 1.26.4、Python 3.14 和 PowerShell 7。环境变量 `GOFLAGS` 必须为空。

## 当前状态

- 分支 `codex/touch-tray-20261217`，HEAD 为 `2e4b4727`（test.20）。
- test.21 的改动已暂存，共 24 个文件，尚未提交。
- 主工作树有三项未跟踪内容，不属于本次提交，不要加入：`Temp.md`、`docs/testing/touch-keyboard/2026-12-17/test20-feedback.zh-CN.md`、`docs/testing/touch-keyboard/2026-12-17/tsf-navigation/`。

## 步骤

### 1. 核对暂存区

```
git -C C:\dev\Yime status --short
```

应只有 24 行已暂存的改动（行首为 `M ` 或 `A `）和上面三行 `??`。若出现行首为空格加 `M` 的未暂存改动，先停下，不要提交。

### 2. 提交

```
git -C C:\dev\Yime commit -F C:\dev\Yime\.generated\key21\commit-message.txt
git -C C:\dev\Yime rev-parse HEAD
```

让提交钩子正常运行，不要加 `--no-verify`。不要 `git add -A`。不要推送。记下第二条命令输出的 40 位提交号。

### 3. 建一个干净的工作树

```
git -C C:\dev\Yime worktree add --detach C:\dev\Yime\.worktrees\test21-pack HEAD
git -C C:\dev\Yime\.worktrees\test21-pack status --porcelain
```

第二条命令应没有任何输出。

必须这样做的原因：前端构建把未跟踪文件也算作源码改动，制包工具只接受“无改动”的前端。主工作树里那三项未跟踪内容会让制包失败。

### 4. 运行制包脚本

```
python -X utf8 C:\dev\Yime\.generated\key21\package_test21.py --source C:\dev\Yime\.worktrees\test21-pack --data C:\dev\Yime\.generated\host56-2e4b4727\frontend\data
```

脚本 SHA-256：`dfe6093ce76bd322385a805f1b3d27df77354bc87da893a5538661b91a43d650`。

`--data` 指向 test.20 前端包里的四个词典资源。它们与 `resources.lock.json` 的哈希一致，脚本开始时会再核对一次。

脚本按固定顺序执行七步，命令与 `.github/workflows/installed-18u-compile.yml` 和 `tools/yimecore/build_installed_18u_arm64.py` 一致。任何一步失败就停止。

| 步骤 | 内容 | 沙箱里是否跑过 |
| --- | --- | --- |
| `native` | CMake 配置并构建输入法 DLL、注册工具、宿主测试程序和内存测试 | 没有。同一份源码用 MSBuild 直接构建通过 |
| `native-test` | 运行 `YimeTouchFrontendEditTests.exe`，输出须含 `PASS frontend edits` | 跑过，通过 |
| `go-test` | `go test ./internal/tsffrontend ./cmd/yime-touch-keyboard` | 跑过。4 个私有字体用例因沙箱失败，其余通过 |
| `go` | 构建 `Yime18uInstalledRuntime.exe` 和 `YimeBroker18u.exe` | 跑过，通过 |
| `frontend` | `build_touch_keyboard_desktop.py --installed-tsf --installed-four --arch amd64` | 跑过，通过，文件清单与 test.20 前端一致 |
| `signatures` | 用 PowerShell 7 记录六个可执行文件的签名状态 | 没有 |
| `package` | `package_installed_18u.py` 组装、调用 `Build-Package.ps1`、压缩并校验 | 没有 |

两个测试步骤不发送真实按键，不接触任何应用。`go-test` 运行期间可能短暂出现测试窗口。

### 5. 核对结果

成功时最后几行是制包回执、ZIP 路径和 `Completed: ... Not installed, not registered, not pushed.`。

输出都在 `C:\dev\Yime\.worktrees\test21-pack\.generated\test21\`：

| 路径 | 应有内容 |
| --- | --- |
| `package\YimeCore-18u-0.1.0-18u-test.21-windows-amd64.zip` | 完整安装包，大小应与 test.20 的 193 MB 相近 |
| `package\package-receipt.json` | `sourceCommit` 等于第 2 步的提交号，`zip` 为上面的文件名，并给出 ZIP 的 SHA-256 |
| `package\package\` | `Setup.cmd`、`Setup.ps1`、`Product.psm1`、`product-package.json`、`payload\`、`README.zh-CN.md`、`signatures.json`、`package-evidence.json` |
| `evidence\` | 每一步的日志和 `scope.json` |

`signatures.json` 中六个文件的状态预期都是 `NotSigned`，与 test.20 相同。

请把提交号、ZIP 路径和 SHA-256 记到 `edit-keys-test21.zh-CN.md` 的末尾，或发回原会话。

## 失败时

- 停下，不要为了通过而改源码、改工具或跳过步骤。
- 屏幕上会打印失败步骤日志的末尾，完整日志在 `evidence\<步骤名>.log`。把它发回原会话。
- 重跑时必须换一个输出目录名，例如加 `--output-name test21b`。脚本不覆盖已有输出。
- 若 `go-test` 失败的用例与 `tsffrontend`、`host`、`delivery`、`four`、`edit_trace` 无关，同样先停下并报告，由用户决定是否继续。

## 不要做的事

- 不运行 `Setup.cmd`，不安装，不注册，不切换或修改默认输入法。
- 不推送，不改写历史。
- 不删除或覆盖 test.20 包：`C:\dev\Yime\.generated\host56-2e4b4727\output\YimeCore-18u-0.1.0-18u-test.20-windows-amd64.zip`，SHA-256 `f4a2492bcd3b97044a9ef7c3b65b98d8e0d81e9b61189ebc2aa50dcfccaccc93`。
- 不改动 `docs/project/TOUCH_INPUT_ARCHITECTURE.zh-CN.md`。
- 不整理 `tsf-navigation` 目录，它还在等用户查看。
- 安装之前不要删除 `C:\dev\Yime\.worktrees\test21-pack`，安装包就在里面。

## 制包之后

安装是单独的一步，需要用户另行确认，本说明不授权。

与 test.20 不同的一点需要提前知道：test.20 只替换了 8 个文件，没有动输入法 DLL。test.21 改了 `YimeTextService18u.dll`，要用完整安装包。已经加载这个输入法的应用会占用旧 DLL，升级前大概需要先关闭它们。这一点没有验证过，安装步骤和回退步骤应在制包成功后单独写出并经用户确认。
