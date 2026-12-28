# YimeCore test.26 单指 Ctrl+V 的回执与连接撤销

基线为 fcdc4262a737fdf335f5aa4f28eea5127df0e77e。主工作树同目录的 test26-summary.zh-CN.md 是现场记录，未随该基线提交。Word 01 用户报告粘贴后提示恢复。只读核对见 01b「甲H乙」、01c「收H」，光标在 H 后。缺少当次按键回调、回执与焦点变化顺序，无法确认现场触发原因，也不能认定与 Ctrl+C 同因。

## 已复现的前端误判

CtrlV 走已绑定会话的 Key。TouchFrontendEndpoint.cpp 的 hostKeyEvent、decideHostKey 和 tick 判断按键交付。Ctrl+C 的 observeCopy 证据不适用于粘贴。仅观察到快捷键、没有可放行的有效按下回调时，仍不能推断 CtrlV 已交付。delivered 也不证明应用粘贴了什么。

若目标代次变化已反映在有效按键回执中，tsffrontend.Client.call 已能返回 KeySettledError。若回执仍为原代次，直到 deliveryGate.deliver 发送后复核才发现目标不同，旧逻辑会把已交付和明确未发送都锁为结果不明。隔离夹具在发送返回前切换模拟焦点，两个分支均复现误停。

修复仅对安装版经验证的宿主按键回执沿用已结算分支。撤销旧票据，结束旧连接，允许重新发现。已交付不会再记成未发送。焦点复核、按键放行和请求消费顺序不变。传输失败、未知或不匹配回执仍停机。普通文本与便携路径不享受该例外。新连接不补发旧操作。

## 隔离验证

- 在 go-backend 下用 GOOS=js、GOARCH=wasm 的 go test -c 与 Node、Go 自带 wasm_exec_node.js 运行。internal/tsffrontend 全套通过。cmd/yime-touch-keyboard 按 TestDelivery|TestDiagnosticRejects|TestDeleteBoundary|TestHost 筛选通过。TestDeliveryPasteFocusAfterReceipt 修复前 delivered、not-sent 失败，修复后通过，另覆盖回执丢失、不匹配、未验证路径、焦点返回与旧票据拒绝。
- WebAssembly 前端全套未全绿。按 Git 基线文件做进程内 Go overlay 对照，两边均有相同 7 项失败，涉及可执行路径、安装清单身份、布局和临时路径读取。
- Windows 应用控制阻止原生 Go 测试程序执行（4551）。Windows 前端 go test -c 编译通过。新增 TestFourPasteReceiptThenFocusChange 覆盖单指 Ctrl、V、连接撤销、恢复及新输入，未在 Windows 执行。未放宽系统策略，未安装、注册、切换输入法或操作 Word。未验证实际断连时序、Word 正文及光标复测或物理触摸。
