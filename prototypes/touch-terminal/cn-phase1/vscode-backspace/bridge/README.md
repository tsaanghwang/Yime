# YimeCore 5.5u × VS Code 1.150.0 隔离测试版

仅供 Windows x64 本机开发。只在从这里启动的新扩展开发宿主中使用合成数据。需要 Node.js（实测 24.15.0）和用户目录下的稳定版 `%LOCALAPPDATA%\Programs\Microsoft VS Code\Code.exe`，固定构建 `c1c08d4bc39acf595a956a93846b9cd257d466af`。无需 npm、扩展安装、输入法注册或切换。请勿用管理员权限运行。

## 解压后运行

在包含本文件和 `cn55-driver.exe` 的目录中，每次运行一条命令。保持新开的编辑器在前台。自动用例结束后，启动器只退出本次宿主。不要直接运行 Go 测试程序。

```text
node launch.cjs . . linked on crlf data
node launch.cjs . . linked off lf data
```

`linked` 启动 18 × 5.5u 原生窗口与实验三模式词典。绑定完成后，窗口线程调用盘面退格命令，再从确认文本入口提交一次「新」。预期三行依次为「甲新乙」「新」「戊新」。终端应出现 BOUND、PASS，目录中生成对应 JSON。两次运行相互独立。若在等待期间切换焦点，视为本次未完成。不会重发任何编辑。

需要单独观察真实前端时，可在新一轮中运行 `node launch.cjs . . ui on crlf data` 或将 on 改成 off。初始正文为「测试」。等到 BOUND 并确认隔离正文仍聚焦、5.5u 窗口就绪且处在所需的中文模式，再操作该窗口。仅限合成样本。失焦、断开或约 90 秒到期会结束本轮，期间不要打开个人文件。正常退出只在包目录写入 `ui-开关-时间戳.json`，包含请求类别、会话与前端时序，不记录提交内容。UI 绑定成功不代表完成了真人验收。

## 另行回归

```text
node --test bridge.test.cjs
node suite.cjs . . caret-on-crlf selected-off-lf lines-on-lf span-off-crlf multi-on-crlf middle-off-lf first-on-crlf
node suite.cjs . . document-on-crlf selection-off-lf input-on-lf late-off-crlf
node suite.cjs . . series-on-crlf lost-off-lf
```

这些用例使用同一进程间通道、真实编辑器和 Go 前端，词典由内存测试夹具提供，不显示键盘。每项支持 on/off 和 lf/crlf。document、selection 测试切走又切回，input 在状态检查时打开 Quick Input，late 在状态检查通过后才打开。series 连续七次各自确认，lost 仅在第七次正文已变后丢弃回执，检查后续交付被封停。输出中的 PASS 表示观察符合该场景的预期，包括主动拒绝和故障注入。合成回归会覆盖本目录的同名结果文件。

## 实现范围

- 启动器为每轮在系统临时目录创建独立用户目录、空扩展目录和临时开发扩展，不使用现用配置。临时目录可能保留合成样本。只在可信本机运行，测试期间会打开随机本机回环调试端口，用于核对实例、观察渲染焦点与可见行、关闭自有宿主。该接口有调试权限，不能用于日用连接或外部服务。
- 校验版本、构建、应用根、用户目录、开发扩展路径、单窗口、PID、程序路径、前台窗口及焦点线程。编辑元素必须位于正文区，实际 EditContext 状态须匹配。扩展只持有自己创建的 untitled Markdown 文档，核对同一编辑器、文档对象、URI、版本、正文、方向和选区顺序。每次请求前后核对焦点，失焦即撤销。焦点观察和扩展写入之间仍有竞态，若写后失去确认，只停止交付，不回滚或补写。
- 子进程通过继承的标准流连接启动器，启动器与扩展用单连接 Windows 命名管道。每次启动生成随机管道名和进程环境密钥。帧带长度、方向、计数和 HMAC-SHA256，最多 64 KiB。v2 请求串行检查操作、序号、激活令牌与代次。超时、身份变化、回读不符均终止本次连接。同一用户下可调试进程的本机程序不在此隔离边界内。
- 一个动作只发起一次 TextEditor.edit。退格删除选区或光标前一个 Unicode 标量，CRLF 整对删除。支持最多 128 个选区和 1,048,576 个 UTF-16 单元。文首空退格无修改。重叠或会合并光标的删除拒绝执行。确认文本仅支持折叠光标及单行文本。未实现组合字素簇、任意工作区、搜索框或普通输入框的编辑路由。失败时没有 TSF 备用写入、模拟按键或重试。

## 从源码构建

在仓库内本文件所在目录运行，以下大写参数换成各自的绝对路径。使用 Windows x64、Go 1.26.4、Python 3.11+ 和与本实验布局一致的三模式生成目录。BUILD 是单独的构建目录，KIT 必须尚不存在。只将 Go overlay 注入一次测试构建。生产源码、用户词典和全局 GOFLAGS 不变。

```text
python build.py REPO BUILD
python kit.py REPO BUILD LAB_DATA KIT
```

打包脚本会按实验清单核验三份词典，复制必要布局、专用字体、脚本与测试二进制，生成 SHA256SUMS。仅作本地测试，勿作为安装包分发。
