# 独立工具开发指南

本文档说明如何为 Yime 添加新的独立工具（如词库管理器、反查编码等）。

## 架构概览

Yime 的工具以独立 Win32 GUI 进程运行，不在 TSF 回调中嵌入 UI。工具通过工具箱（tool-hub.exe）统一启动，工具箱读取 manifest JSON 决定显示哪些工具。

启动链路：桌面语言栏“工具中心”或任务栏“设置 → 工具中心” → server.exe → tool-hub.exe → 具体工具.exe

## 添加新工具的步骤

### 1. 创建工具可执行文件

在 `go-backend/cmd/<tool-name>/main.go` 创建入口：

```go
//go:build windows

package main

import (
    "fmt"
    "os"
)

var version = "dev"

func main() {
    // 解析命令行参数
    // 构建并显示 Win32 窗口
    // 处理用户交互
}
```

工具通过命令行参数接收目录路径：

| 参数 | 说明 |
|------|------|
| `-SharedDir` | 共享数据目录（含 dict.yaml、TSV 等） |
| `-UserDir` | 用户数据目录（%APPDATA%\PIME\Rime） |
| `-Mode` | 当前编码方案（variable/full/shorthand） |
| `-HelpDir` | 帮助文档目录 |
| `-LogDir` | 日志目录 |

### 2. 注册到工具目录

编辑 `go-backend/input_methods/yime/yime_tool_catalog.go`，在 `buildToolHubManifest` 函数的 `Tools` 切片中添加条目：

```go
{
    ID:               "my-tool",
    Label:            "我的工具",
    Description:      "工具说明（可选，显示为 tooltip）",
    ActionType:       toolActionRunExecutable,
    TargetPath:       myToolPath,
    Arguments:        []string{"-SharedDir", sharedDir, "-UserDir", userDir},
    CloseAfterLaunch: true,
},
```

`ActionType` 两种选择：
- `toolActionRunExecutable`：启动可执行文件
- `toolActionOpenPath`：在资源管理器中打开路径

### 3. 添加路径解析

在 `go-backend/input_methods/yime/yime_tool_hub_windows.go` 中：

1. 添加 `IME.myToolPath()` 方法，返回工具 exe 的完整路径
2. 在 `ensureToolHubManifest()` 中调用该方法获取路径
3. 添加 `os.Stat` 检查确保文件存在

### 4. 集成到构建脚本

在 `go-backend/build.bat` 的 Step 3 中添加构建步骤：

```batch
echo [INFO] Generating Windows VERSIONINFO resources for my-tool ...
"%GO_WINRES%" simply --arch amd64 --product-version "%APP_VERSION%" --file-version "%APP_VERSION%" --product-name "YIME" --file-description "My Tool Description" --original-filename "my-tool.exe" --manifest gui --out cmd\my-tool\rsrc_mytool
if errorlevel 1 (
    echo [ERROR] go-winres failed for my-tool.exe.
    if exist cmd\my-tool\rsrc_mytool_windows_amd64.syso del cmd\my-tool\rsrc_mytool_windows_amd64.syso
    popd
    exit /b 1
)

echo [INFO] Building my-tool.exe ...
go build %GO_REPRO_FLAGS% -ldflags "-s -w -H=windowsgui -X main.version=%APP_VERSION%" -o "%PACKAGE_DIR%\my-tool.exe" .\cmd\my-tool
if errorlevel 1 (
    echo [ERROR] Failed to build my-tool.exe
    if exist cmd\my-tool\rsrc_mytool_windows_amd64.syso del cmd\my-tool\rsrc_mytool_windows_amd64.syso
    popd
    exit /b 1
)

if exist cmd\my-tool\rsrc_mytool_windows_amd64.syso del cmd\my-tool\rsrc_mytool_windows_amd64.syso
```

关键参数：
- `-H=windowsgui`：隐藏控制台窗口
- `-trimpath -buildvcs=false`：避免源码路径和每次提交的 VCS 修订号改变未修改工具的文件哈希
- `%GO_WINRES% simply --icon input_methods\yime\icon.ico`：工具由 `third_party/go-winres` 的哈希锁定源码和 vendor 依赖离线构建；所有 Go EXE 使用同一产品图标，构建不得回退到 PATH、网络下载或不存在的默认 `winres/icon.png`
- `--manifest gui`：生成 GUI 应用 manifest（非 CLI）
- `go-winres` 生成的 `.syso` 文件放在 `cmd/<tool>/` 目录下，编译后立即清理；资源生成失败必须中止构建，不得降级为缺少 VERSIONINFO 的发布文件

整个开发期沿用[开发专用自签名证书](YIME_RELEASE_AND_SIGNING.md)，不依赖正式签名配置。

发布构建必须使用受信任提供商签发的 RSA 代码签名证书。设置 `YIME_SIGN_CERT_SHA1` 后，`build.bat` 会用 `signtool.exe` 对全部 Go 可执行文件签名；可通过 `YIME_SIGNTOOL_EXE` 和 `YIME_TIMESTAMP_URL` 指定工具及时间戳服务。VERSIONINFO 只能提供文件身份信息，不能替代 Smart App Control 所要求的可信签名。

### 5. 添加测试

在 `yime_test.go` 中添加测试验证：
- 工具目录中包含新工具的条目
- manifest 验证通过（ID 唯一、Label 非空、TargetPath 非空）

## PowerShell 脚本工具（旧方式，已废弃）

早期工具使用嵌入 Go 字符串常量的 PowerShell 脚本，通过 `tool-launcher.exe` 启动。所有运行时 PowerShell 依赖已迁移到原生 Win32：

| 旧实现 | 新实现 |
|--------|--------|
| `showUserMessage` → PowerShell `MessageBox` | Win32 `MessageBoxW` syscall |
| `copyTextToClipboard` → PowerShell `Set-Clipboard` | Win32 clipboard API (`OpenClipboard`/`SetClipboardData`) |
| `userLexiconAddScript` → PowerShell WinForms 对话框 | `lexicon-manager.exe -Add` |
| `ActionRunPowerShell` → toolhub manifest 类型 | 已删除，所有工具使用 `ActionRunExecutable` |

运行时工具不得再通过 Go 启动或嵌入 PowerShell。新增界面使用原生 Win32 控件，工具入口使用 `ActionRunExecutable`，文件和系统操作优先使用 Go 标准库或明确的 Win32 API。

PowerShell 仅保留在开发、测试、构建、安装和维护脚本中，不得进入语言栏回调、输入法服务或用户工具运行路径。审查时可用 `rg` 检查 Go 源码中的 `powershell`、`pwsh`、`-EncodedCommand` 和 `ActionRunPowerShell`。

## 已注册工具列表

| ID | 标签 | 类型 | 可执行文件 |
|----|------|------|-----------|
| advanced-layout-designer | 高级布局 | run_executable | yime-layout-designer.exe |
| lexicon-manager | 词库管理 | run_executable | lexicon-manager.exe |
| reverse-lookup-tool | 反查编码 | run_executable | reverse-lookup.exe |
| system-lexicon-audit | 系统词库审查 | run_executable | system-lexicon-audit.exe |
| user-blocklist-manager | 用户屏蔽词表 | run_executable | blocklist-manager.exe |
| settings-tool | 设置工具 | run_executable | settings-tool.exe |
| diagnostics-tool | 诊断工具 | run_executable | diagnostics-tool.exe |
| settings-data | 用户数据目录 | open_path | — |
| shared-data | 共享数据目录 | open_path | — |
| help-readme | 查看帮助 | open_path | — |
| help-trial-feedback | 反馈说明 | open_path | — |

工具箱窗口按两列等宽排列条目，窗口缩放时按钮随客户区扩展并保持网格居中。清单只在窗口启动时读取；运行期间不重新映射按钮索引，避免清单变化造成按钮文字与启动目标错位。

设置工具的用户数据备份由 `input_methods/yime/userbackup` 实现。快照必须带格式版本、用途、相对路径、大小和 SHA-256；恢复必须先完整校验并创建恢复前安全快照。不得直接复制运行中锁定的 `*.userdb` LevelDB，也不得强删被活动 Rime 会话占用的 `build` 文件。
