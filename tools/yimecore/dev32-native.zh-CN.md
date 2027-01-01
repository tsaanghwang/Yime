# test.32 原生组件构建与验收范围

以下是固定 test.31 R4 来源的 test.32 原生验证要求。未记录新的执行结果。正式构建仍受原隔离与授权限制。

## 构建身份

原生基线为 7ab355f4d67f755000932156dcd3b5baf88c526f。核对受版本控制的原生源码、CMake 文件、产品描述、依赖及逐文件哈希。对照 [编译工作流](../../.github/workflows/installed-18u-compile.yml) 和 [ARM64 构建工具](build_installed_18u_arm64.py)，核实工具链版本与 CMakeCache。各架构使用独立的 Release 输出。

从 YimeTextServiceExperiment 构建。YIME_TOUCH_PRODUCT、YIME_TOUCH_FRONTEND、YIME_TOUCH_REGISTERED_FORMAL_HOST、YIME_18U_PRODUCT_REGISTRATION 四项均为 ON，排除其他验收身份。

## 结果判定

1. x64 构建 YimeTextService18u、YimeTouchFrontendEditTests、Yime18uProductRegistration、YimeTouchRegisteredFormalHostTests。该阶段只运行内存测试 YimeTouchFrontendEditTests.exe，要求退出码 0 且包含 PASS frontend edits。注册工具和正式宿主测试不运行。
2. x64 通过后，同源交叉编译 ARM64 的 DLL、注册工具和正式宿主测试。核对 PE32+、AMD64 0x8664、ARM64 0xAA64、描述符架构与 v2 协议标记。ARM64 原生执行、安装和真实宿主输入须分别验证。
3. 分架构保留源码清单、工具版本、参数、日志、退出码和产物 SHA-256。原生与 Go 组件、协议及交付证据变更应同提交联合构建和复核。禁止把新 DLL 塞入 R4 复用入口或通过回滚清除未结算状态。
