# 音元触摸键盘测试资料导航

YimeCore 18u · Windows x64 · MYCOMPUTER · 2026-12-17 至 21 日

本页按测试时的版本整理，不反映当前安装状态。先核对测试机、提交、包身份和输入设备，再引用结果。历史制包路径和回退说明仅供追溯。

- [test.26 试用记录](2026-12-21/test26-summary.zh-CN.md)记录了 Word 复制复测和粘贴后回执异常。组合键整组尚未完成。
- [test.24 试用结论](2026-12-20/test24-summary.zh-CN.md)区分手指长按反馈、独立窗口计时和焦点切换风险。此前的本机归档标识为 2026-12-20-test24。

## 四套盘面与共用配置

盘面文件位于历史提交 `150b11c7` 的 `go-backend/cmd/yime-touch-keyboard/fourboards/`。复核历史包时另行比对对应版本。

| 大屏 | 压缩 | 共用 |
|---|---|---|
| 中文 13（`CN55-13-punctuation-swipe.json`） | 主盘 01（`Compact-01-48-keys.json`） | 长按气泡（`popup.json`） |
| 英文 14A（`EN55-14A-56-keys.json`） | 符号盘 05（`Compact-05-shared-symbols.json`） | |

## 查测试和设计沿革

| 问题 | 资料 |
|---|---|
| 哪些应用用手指测过？ | [test.24 逐项记录](2026-12-20/test24-hold-feedback.zh-CN.md) · [test.23 长按与跨应用观察](2026-12-20/test23-hold-feedback.zh-CN.md) |
| 十个编辑键和长按从哪里开始？ | [test.21 实机记录](2026-12-19/edit-keys-test21.zh-CN.md) · [test.22 问题](2026-12-19/CLAUDE-TEST22-HOLD-REVIEW.zh-CN.md) · [评审回复](2026-12-19/CLAUDE-TEST22-HOLD-RESPONSE.zh-CN.md) |
| 为什么单独研究焦点和删除？ | [test.20 反馈](2026-12-17/test20-feedback.zh-CN.md) · [早期研究总结](2026-12-17/tsf-navigation/SUMMARY.zh-CN.md) · [历史归档索引](2026-12-17/tsf-navigation/ARCHIVES.zh-CN.md) |
| 早期方案适用哪个阶段？ | [CN55 基线](2026-12-13/CN55-ACCEPTANCE-BASELINE.zh-CN.md) · [VS Code 诊断](2026-12-14/cn55-vscode/RESULT.zh-CN.md) · Windows 触摸盘对照（`150b11c7 · 2026-12-17/INPUT-PANE-PROBE.zh-CN.md`） |

## 证据使用范围

保留每轮的手测反馈、现场观察和未完成项。隔离实验不能代替对应应用、设备和版本的手测。历史实验源码、分组摘要与恢复方法见[归档索引](2026-12-17/tsf-navigation/ARCHIVES.zh-CN.md)。
