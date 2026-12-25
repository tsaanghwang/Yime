# test.32 离线原生构建方案（待批准）

## 可用条件与阻断

2026-12-26 在 MyComputer 核实 C 盘约余 260.6 GiB，存在 MSVC 14.44.35207 的 Hostx64/x64 和 Hostx64/arm64 编译器、MSBuild、CMake、10.0.26100.0 的 msctf.h，以及独立 OS.vhdx。仅检查文件存在。此前来宾约余 92 GiB，不能用动态 VHDX 的文件大小推算当前剩余空间。主机 CIM 查询被拒绝，实时网卡、检查点及会话隔离待核实。

此前主机两次原生构建被自动审批拦截，原因是 Visual Studio 相关的未授权遥测外发。未确认具体组件及数据。停止主机原生编译，不换壳重试，不放宽审批，不要求用户在联网环境重跑。

## 获得单独批准后的步骤

1. 在受控的准备环境使用微软官方 VS 2022 Build Tools 17.14 引导程序制作最小离线布局，锁定签名、渠道、实际包版本及 SHA-256，运行布局验证。组件包括 VCTools 工作负载、MSBuild、VC.Tools.x86.x64、VC.Tools.ARM64、Windows11SDK.26100 和 VC.CMake.Project。核对实际 MSVC 14.44.35207、SDK 10.0.26100.0 与仓库要求。若官方布局不再提供相同修订，先提交差异，不静默替换。离线准备和下载也要事先获准。
2. 检查来宾实际空间，计入布局、安装器预计占用、源码、独立构建缓存和日志。空间不足先停。单独获准后让固定来宾脱离所有网络交换机，执行主机预检和来宾人工检查。检查点及自动检查点均禁用，使用基本会话，无重定向、共享盘、OneDrive 同步及外部正文。关闭 Word 等应用，保留登录。未经授权不联网更新许可。
3. 将核验过的工具布局通过另行审核的只读介质带入，显式使用 --noWeb 安装。缺包、缺证书、网络请求、审批拒绝或需要重启时保留原始错误立即停止。网络隔离是独立条件。不要禁用系统安全防护。工具布局和源码介质不得冒充 dev32.py 的产品数据盘。
4. 主机从干净的 R4 提交 7ab355f4d67f755000932156dcd3b5baf88c526f 导出受版本控制的原生源码、CMake 文件、两份产品描述及实际构建依赖。以逐文件白名单核验，排除 .git、个人目录、生成缓存、凭据和交付记录。通过只读介质传入，按主机另存的清单哈希复核，使用来宾独立源码目录和分架构构建目录。
5. 对照 .github/workflows/installed-18u-compile.yml 和 tools/yimecore/build_installed_18u_arm64.py。使用 Visual Studio 17 2022、Release，源目录 YimeTextServiceExperiment。四项开关 YIME_TOUCH_PRODUCT、YIME_TOUCH_FRONTEND、YIME_TOUCH_REGISTERED_FORMAL_HOST 和 YIME_18U_PRODUCT_REGISTRATION 均为 ON。禁用其他验收身份，核对 CMakeCache。先 -A x64 构建 YimeTextService18u、YimeTouchFrontendEditTests、Yime18uProductRegistration、YimeTouchRegisteredFormalHostTests。仅运行内存测试 YimeTouchFrontendEditTests.exe，要求退出码 0 且出现 PASS frontend edits。注册工具和真实宿主测试均不执行。
6. x64 通过后才在另一目录用 -A ARM64 编译同一来源的 DLL、注册工具和正式宿主测试目标。检查 PE32+、AMD64 0x8664 / ARM64 0xAA64、描述符架构及 v2 协议标记。真实 ARM64 运行留给 ASUS。编译成功不等于安装或宿主验收通过。
7. 源码清单、工具版本、参数、日志、测试结果和产物 SHA-256 存在来宾专用输出目录。后续单独审批通过 PowerShell Direct 限定路径取回，禁用宿主目录共享，逐文件核对后放入主机全新隔离目录，不直接执行。来源确认后才能设计原生与 Go 同提交的联合入口，不得把新 DLL 塞进 R4 复用入口。原生变更、交付证据和协议改动须联合构建和复审，不通过快照回滚清除未结算状态。

## 官方资料

- [离线布局与安装](https://learn.microsoft.com/en-us/visualstudio/install/create-an-offline-installation-of-visual-studio?view=vs-2022)
- [Build Tools 组件清单](https://learn.microsoft.com/en-us/visualstudio/install/workload-component-id-vs-build-tools?view=vs-2022)
- [Hyper-V 会话与资源共享](https://learn.microsoft.com/en-us/windows-server/virtualization/hyper-v/enhanced-session-mode)
