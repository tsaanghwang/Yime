# YimeCore test.32 R2 即时回执与焦点撤销

本地分支 `codex/test32r2-word01-paste` 基于签名已核对的 `0040834a2f086cacf2309fd379a3aabd82afbf3b`。只移植 `f91bcec4` 中保留已知结果的行为，遵循 [R2 交付合同](delivery32.zh-CN.md)。

## 版本核对

- test.30 原提交 `3dbbfdf8` 与 test.31 R4 `7ab355f4` 的客户端接受旧按键 delivered。原代次回复成功后，dispatch 本地票据失效仍会暂停并计入待核对。旧按键交接不能证明宿主完成。test.31 R4 另有终止凭证，不能据此推断 Word 当时是哪一个按键、哪一条回调造成了暂停。
- test.32 `245f1bbf` 及旁支 `2570fe4f` 改用按编号的直接 TSF 操作。R2 与该旁支共同基于 `245f1bbf`。R2 进一步区分完成与执行终止但效果不明，绑定端点，并检查已结算记录的释放条件。各版本都保留了发送成功后本地失焦进入待核对的判断。旧版本只读核查，修改与运行结果仅属 R2。

## 修复边界

四盘预留并记录原目标、编号和端点后，Ctrl+V 转为 PasteText。仅在原宿主按键范围内，受保护的即时 edit32r2 完整匹配 done32r2 后，本地焦点变化撤销旧票据，保留确认结果和历史计数。长按回执不再降为旧按键交接。未改变普通文字路径、旧通道、未执行分支或协议解析。

继续按 P → R → C 结算。写 R 失败仍停机。原目标不匹配或释放确认丢失时，保留 R，沿用既有原端点确认或符合条件的原进程退出凭证。不得再次执行编辑。closed、busy、丢回执、编号或代次错误及旧 delivered 仍保留 P。进入待核对后，后续查询不能借本次修复自动放行。

## 本地隔离验证

Go 1.26.4，使用 js/wasm 与 Go 自带 wasm_exec_node.js。夹具经过真实 Go 协议客户端和交付逻辑，模拟传输、焦点和记录存储。未访问真实剪贴板或日常版记录。

1. 原始 R2 直接加粘贴测试后，done 错误停在 P，Ctrl+V 计数从 2 增至 3。扩展测试用进程内 Go overlay 还原基线 delivery.go，并将原 Windows 长按结果判断原样提取为同签名函数。10 个场景中 done 和 held 失败，后者误增一次 Backspace 待核对计数。
2. 修复后 TestR2ReceiptThenFocusChange 的 10 个子项均通过，含明确未执行、效果不明、在途、丢失、错编号、错代次、旧式回执及模拟写 R 失败。验证异目标不得释放、释放确认丢失保留 R、返回原目标只释放、旧票据不得重放。
3. tsffrontend 27 项、touchkeyboard 9 项、前端专项 12 项通过，无跳过。前端筛选表达式为 `TestR2Receipt|TestDelivery|TestNoNested|TestWholeBoard|TestHost|TestOutcome|TestDiagnosticRejects|TestDeleteBoundary`。按顶层测试计数。
4. 三个包 Windows amd64 测试编译和 go vet 通过。系统应用控制拦截本机原生测试执行，未变更策略。未上传源码、运行 Actions、实测 Windows 消息泵、持久化文件、原生 TSF 或 Word。未安装、注册或改变日常版。
