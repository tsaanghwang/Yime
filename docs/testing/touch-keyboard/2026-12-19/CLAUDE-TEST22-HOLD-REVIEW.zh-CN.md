# 请复核 test.21 的编辑键接口能否支持 test.22 长按连删

2026-12-20 · MYCOMPUTER · Windows x64 · 音元拼音（56键触摸盘）· VS Code 正文

请先回答一个问题。你在 test.21 中实现的带标记按键通道，能否在同一个输入区、同一次持续触摸期间，按约 40 毫秒的目标间隔，串行交付多次独立的 Backspace 或 Delete？每次均有独立的按下、抬起、请求序号和按键标记，上一笔回执明确后才发下一笔。请说明第一笔成功后，哪些状态应保留，哪些状态必须重新建立。

## 请对照实际制包源码

- test.21 基线为 `150b11c7`，设计见[十个编辑键记录](edit-keys-test21.zh-CN.md)第 3 节。用户已手测 VS Code 六区单次编辑正常。
- test.22 源码在 `.worktrees\test22-pack`，分支 `codex/test22-hold-repeat`。初版为 `a61b948f`，**本次安装的是加入浮动 Del、Esc 和双指组合后的 `ec3f8b2c`**。可在该工作树查看 `git diff 150b11c7 ec3f8b2c`。只看主工作树或初版会漏掉改动。
- 已核对安装文件与重制包 `.generated\test22b` 一致。键盘进程运行，VS Code 已加载对应 DLL。连接记录有 `auto-bound`，没有本次逐键回执或触点轨迹。

## 手测现象

三行初始文字相同，行号后为三组 1234567890 和 A 至 Z。要求每次从最后一个 0 与 A 之间开始，无选区、无组码。已预置第 1 行第 34 列，未逐次观察操作者后续定位。

| 操作 | 设计行为 | 用户反馈 |
| --- | --- | --- |
| 原位按住退格 | 约 460 毫秒弹出 Del，再等约 400 毫秒开始连续删左侧 | 只删一个 |
| 按住退格，上滑至浮动 Del 高亮处并保持 | 停留约 300 毫秒开始连续删右侧 | 只删一个 |
| 一指持续按住盘面 Shift，另一指按住退格 | 约 460 毫秒开始连续删右侧，应用只收到普通 Delete | Shift 弹起，无法保持，也只删一次 |

操作后直接核对的 VS Code 正文如下，最后光标在第 2 行第 33 列。

```text
01 123456789012345678901234567890BCDEFGHIJKLMNOPQRSTUVWXYZ
02 12345678901234567890123456789BCDEFGHIJKLMNOPQRSTUVWXYZ
03 123456789012345678901234567890ABCDEFGHIJKLMNOPQRSTUVWXYZ
```

第 1 行少 A，第 2 行少末尾的 0 和 A，第 3 行完整。不能按行号反推每个动作的实际落点。还不清楚唯一一次删除发生在按住期间还是松手时，也未确认 Shift 的两个触点是否同时存续。暂不能判断松手停删和反向误删。

隐藏窗口使用真实 Windows 计时器、模拟触点和替代会话，按住 1.5 秒，三组分别收到 13、11、19 次请求，松手观察 120 毫秒均无新增。先松 Shift 再按退格则是普通退格。该对照未经过真实触屏、安装版管道和 VS Code。记录在 `.generated\key22\repeat-inspect\VSCode-test22-result.zh-CN.md`。

## 请沿这三段查代码

1. **触点与计时。** 在 `go-backend/cmd/yime-touch-keyboard/` 查看 `platform_windows.go`、`native_cn_windows.go`、`four_float_windows.go` 和 `four_repeat_windows.go`。从 `nativeDown → armHold → tickHold → sendHeldKey` 追到下次定时。哪些触点移动、鼠标兼容消息、捕获变化或焦点撤销会提前结束本轮？哪些路径仍能在松手时执行单次动作？请区分按住 Shift 和点亮后松手的一次性 Shift。
2. **逐次交付。** 查看 `go-backend/internal/tsffrontend/client.go` 的 `HeldKey` 和 `YimeTextServiceExperiment/TouchFrontendEndpoint.cpp` 的 `dispatch`、`decideHostKey`、`hostKeyEvent`、`tick`。同一轮复用 `holdWindow / hold / holdStart`，每次重做状态校验并发送新的 key 请求。请核对首次回执后标记、会话代次、租约、序号和取键时限能否支持下一次。10 毫秒从 TIP 登记本次按键算起。请区分宿主放行与正文实际改变。
3. **新增停删条件。** 查 `observeHostPress`、`liveContact`、`Yime18u.ActiveHold.v1`。真实输入线程的观察器、窗口属性或触摸消息是否可能让首次或第二次请求被拒？内存测试替代了哪些关键检查？请指出可以证实或排除各假设的观测点。

请分别给出 test.21 原接口能力、test.22 接入是否正确、最可能的中断位置及证据。若静态代码不足以定因，请设计一次最小诊断，能区分松手单击、首次定时请求被拒、首次成功后停发、宿主已放行但正文未变。只记录必要的相对时间、状态、计数和回执原因，不收集正文。

本轮只请评审，可在同目录写 `CLAUDE-TEST22-HOLD-RESPONSE.zh-CN.md`。请保留通用 TSF 焦点跟随和撤销保护，不按应用或编辑区分流，不重放结果不明的操作。暂不修改产品代码、安装版、输入法设置或测试现场，不提交、不推送。
