# YimeCore：本机产品与主流 x64 / ARM64 试验范围

本页说明设备和试验入口的适用范围。2026-09-04 恢复的主流 x64 与 ARM64 平台试验继续独立进行。机器配置、运维复审和旧阶段状态只约束所涉操作。普通产品开发遵循[项目约束](../../AGENTS.md)。

按 2027-01-01 [键盘开发合约](KEYBOARD_X86_SCOPE.zh-CN.md)，下文 WOW64 x86 开发与验收只适用于标准键盘及其对应触摸键盘。机器配置中的架构列表不扩大具体产品的支持范围。

## 两条独立执行路线

- 本机试验入口使用 MYCOMPUTER 原生 x64 Runtime/Broker，标准键盘系列维护 x64 与 WOW64 x86 TSF。`local.11` 的 L5 日用和 L6 封存是历史安排。当前安装版本和实测进度须按实物核对。
- 平台试验：白名单仅列 `mainstream_x64`、`arm64`，使用 `run-platform-experiment.ps1`，不以 L6 完成为启动前置条件。可在本开发机源码构建，实机阶段需指定可用目标。
- 不自动采购、租用或创建云机器。硬件配额模拟与额外高端实体机分支不在本次批准范围。
- 正式发布前始终使用[开发自签名](../YIME_RELEASE_AND_SIGNING.md)，不等待正式证书审批。公开发行及生产替换仍需另行授权。

## 入口与保护

`Get-YimeCoreDevelopmentScope` 仍保护 MYCOMPUTER 本机安装/编排路线；不能把本机包直接装到新目标。`Get-YimeCoreExperimentTarget` 校验独立试验白名单，目标架构必须与 Go/CMake 映射一致。

`run-platform-experiment.ps1 -Target mainstream_x64` 或 `-Target arm64` 默认为只读 Plan；加 `-Action Build` 才在 `.tmp/yimecore-platform-experiments` 的新子目录从当前身份源码构建 TSF 与 Go 工具，记录源码/PE 哈希并验证机器类型，不安装、不注册、不执行目标二进制。旧身份 x86/ARM64 载荷保持只读，不能重命名或当作新产物。

对应平台的验收顺序为源码构建 → 目标原生隔离契约 → 目标完整包/升级回退 → 安装态 registered-host → 实机常用应用 → 日常使用与封存。每级单独留证，交叉编译不等于原生运行，本机高配测量不等于主流实机测量。具体见 [恢复计划](YIMECORE_PLATFORM_RESUMPTION_2026-09-04.md)。

默认性能脚本仍仅测 `development_host_x64`，自然调度、无 CPU 配额或亲和性强制；`experiment_profiles` 描述主流 x64/ARM64 的实机测量，历史模拟不复制成新证据。E7 的 `resumed_target_checks` 明确列活动但待目标证据的项目，不再列为冻结；它们与本机就绪分开，公开切换仍为 false。

保护不变：不改默认输入法、生产 Rime/PIME、真实用户学习/词库；不覆盖当前安装或原始恢复介质。安装/备份/恢复仍须 Explorer 启动的非打包维护上下文，原子 staging、同 SID、系统注册表独立核验及回退规则不能弱化。

## 回归

`test-development-scope.ps1` 验证本机编排边界、目标白名单、目标映射、标准键盘系列的 x86 路线、E7 未测不误报通过，以及自然调度性能入口。测试夹具不是实机验收。
