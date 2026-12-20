# 十个编辑键改为带标记按键：test.21 记录

日期：2026-12-19。机器：MYCOMPUTER，Windows x64。产品：音元拼音（56键触摸盘），YimeCore 18u。分支：`codex/touch-tray-20261217`。

本文只记录源码改动、自动检查和用户口头反馈。test.21 尚未制包、未安装，没有任何已安装宿主的验收结论。制包步骤见同目录的 `PACKAGE-TEST21.zh-CN.md`。

## 1. 起因

test.20 的退格、删除和方向键经 TSF 改选区或删字。在 VS Code、Codex 等 Chromium 宿主中，这些 TSF 操作返回成功但不生效。依据见 `../2026-12-17/tsf-navigation/` 中的 `CLAUDE-REVIEW-RESPONSE.zh-CN.md`。

用户于 2026-12-19 决定：

- 验收标准为“不差于实体键盘和 Windows 触摸键盘”。
- 批准一项试验性例外：十个编辑键可以用带标记的键盘事件交付，确认的文字仍只走 TSF。
- 交付方式为升级到 test.21，保留 test.20 包用于回退。只在本地提交，不推送。

`docs/project/TOUCH_INPUT_ARCHITECTURE.zh-CN.md` 未修改。该文档“不合成按键”的条款对这十个键是否长期放宽，待手测后由用户决定。

## 2. 第一步手测（用户反馈，非直接观察）

工具：旧 SendInput 路线的英文键盘 `.generated\edit-key-handtest\YimeLegacyKeys.exe`（粉色盘面）。它不是产品，只用来确认“按键事件在这些宿主里有效”。

| 项目 | 用户反馈 |
| --- | --- |
| VS Code 五个输入区、Codex 对话框、本对话框，十个键 | 正常 |
| 首轮 ↑ ↓ 在 VS Code 不换行 | 实体键盘同样不行，与触摸键盘无关 |

↑ ↓ 的原因是用户 VS Code `keybindings.json` 中三条以方向键开头的组合键（`down down`、`down left`、`up up`）。经用户同意已删除，备份在 `.generated\edit-key-handtest\keybindings.backup-20261219.json`。删除后用户确认 ↑ ↓ 恢复。

因此此前所有“VS Code 中 ↑ ↓ 无效”的记录都混入了这一因素，不能用来评价产品，需在 test.21 上重测。

## 3. test.21 的做法

十个键：← → ↑ ↓、行首、行尾、Page Up、Page Down、退格、向右删除。只在没有组码且未按 Shift 扩选时走新途径。

1. 前端发送 `key` 请求，只带键名和当前会话身份。前端自己不发按键。
2. 配套 TIP 在宿主输入线程上核对会话后登记一个标记，立即调用 `SendInput` 发出按下和抬起。标记写在 `dwExtraInfo`，高 32 位固定，低 32 位每次不同。
3. 宿主线程取走按键时，TIP 在按键回调里读取标记并只判定一次。以下情况拦下按键：会话已失效或代次已变、从登记到取走超过 10 毫秒、实体修饰键被按住、当前输入区核对不通过。带本产品标记但不是当前登记的按键一律拦下。
4. TIP 回执：

| 回执 | 含义 | 前端处理 |
| --- | --- | --- |
| `delivered` | 宿主线程取走了按键并放行 | 继续 |
| `key-expired`、`key-modifier-held`、`key-not-sent` | 按键未到达应用 | 提示，会话保留，不重发 |
| `key-rejected` 加原因 | 输入区已变，按键被拦下 | 结束会话并重新连接，不进入核对暂停 |
| `unknown` | 无法判断按键去向 | 核对暂停，用户核对正文后继续 |

与提案的一处差别：按键由 TIP 发出，不由前端发出。原因是 10 毫秒这个数值是在“同一进程内登记后立即发送”的条件下测得的，跨进程往返会占用这段时间。

文字、回车、Tab、成对标点、全选、Shift 扩选、文档首尾仍走 TSF `edit`。一个动作失败后不会改走另一条途径。

## 4. 自动检查（本机，直接观察）

| 检查 | 结果 |
| --- | --- |
| `YimeTouchFrontendEditTests`（内存 TSF，含新增三组按键用例） | 通过 |
| 变异检查：把时限判断由 `>` 改成 `>=` | 用例按预期失败，已改回 |
| 全部原生目标 Release 构建（含非触摸版 `YimeTextServiceExperiment`） | 通过，无警告 |
| CTest 其余项 | 5 项通过；`YimeRegistrationQueryTests` 在沙箱内无法创建隔离注册表而失败，与本次改动无关 |
| `go vet`、`go test ./internal/tsffrontend ./cmd/yime-touch-keyboard`，默认与 `-tags yime_cn55_acceptance` | 通过；4 个私有字体用例在沙箱内无法加载字体而失败，与本次改动无关 |
| `go build ./...`，ARM64 `go vet` | 通过 |
| 制包工具单元测试 | 35 项通过；1 项因沙箱无创建符号链接的权限而报错 |

这些用例把 `SendInput`、标记读取、修饰键和时钟替换成了假实现，没有发出真实按键，不能证明任何真实宿主的行为。

原生构建没有走 `cmake --build`：沙箱不允许读取 Visual Studio 实例信息，CMake 找不到生成器。改为直接用 MSBuild 构建 `.generated\host56-enter-check` 中已生成的工程。

## 5. 尚未验证

- 已安装的前台按键回调在各宿主中是否都被调用，以及能否读到标记。若都不能，每个键都会得到 `unknown` 并暂停。已加一个只读的按键跟踪回调作为第二观察点。
- 10 毫秒在日常使用中会不会作废过多的有效按键。
- 受限容器内的宿主（如部分系统应用）是否允许 TIP 调用 `SendInput`。不允许时表现为 `key-not-sent`。
- Chromium 的 TSF 焦点通知可能晚于按键到达。此时“已离开原输入区的按键必须作废”做不到，按键会落在应用当前的输入区，与实体键盘一致。这是已接受的验收标准的一部分。

## 6. 手测计划（安装 test.21 之后）

按 `docs/testing/INTERACTIVE_ACCEPTANCE_CONVENTION.zh-CN.md` 执行：每次只测一组，结果三选一（符合预期、遇到异常已停止、未完成或不确定），不预选。每次从聊天窗口回到被测应用后，先确认已选中“音元拼音（56键触摸盘）”且顶栏显示已连接。

1. VS Code 正文：十个键各按若干次，含连续按。
2. VS Code 对话框和搜索框：同上。
3. Codex 对话框：同上。
4. 记事本和 Word：十个键回归。
5. 退格后立即输入并确认一个词，文字应落在退格后的位置。
6. 移动光标后立即确认一个词，文字应落在新位置。
7. 在 A 区按键后立刻点到 B 区再按键，记录顶栏提示和两处正文。
8. 记录出现“应用暂时没有响应，按键未送达”和“结果未确认”的次数与场景。

## 7. 回退

test.20 完整包：`.generated\host56-2e4b4727\output\YimeCore-18u-0.1.0-18u-test.20-windows-amd64.zip`，SHA-256 `f4a2492bcd3b97044a9ef7c3b65b98d8e0d81e9b61189ebc2aa50dcfccaccc93`。
