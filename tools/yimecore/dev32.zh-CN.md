# test.32 本地增量构建和虚拟机数据光盘

在 MyComputer 的独立检出 `build32` 根目录执行。日常入口仅支持已列入范围的前端改动。正式产品仍须另行审核和安装。光盘不含安装器，不能作为候选安装包使用。

```powershell
python -X utf8 tools/yimecore/test_dev32.py
python -X utf8 tools/yimecore/dev32.py build
```

- 需要带独立 .git 目录的干净提交，继承 R4，系统有 Python 3.12+、Go、Git、PowerShell 7、Windows tar 和 IMAPI。主机当前检出通过 Git alternates 读取本地历史对象，请保留原仓库。Go 使用独立缓存和已有模块，构建时禁用模块下载。
- 保留上级 test31-R4 目录的原 ZIP，完整 SHA-256 为 `0a8a808780951545c3f77ba5ce7da42a20684e8d0c6705ac1040eec62f299ff6`。初次准备的四个词典资源来自该包的 payload/data，放在本检出 .generated/touch-keyboard-resources。构建时重新核对资源锁。
- 仅复用该固定包的三个原生 PE。涉及 TSF、IPC、宿主、资源、安装器或范围以外的改动会停止。原生重编译及其内存回归须单独完成，不能放宽白名单代替。安装版四盘、Runtime、Broker 都从当前提交构建。独立清单由原组装和 Build-Package 流程产生，Setup 不运行、不写入光盘。
- 产物为 .generated/test32/test32.iso 和 receipt.json。保留最新一组。失败后勿用历史回执冒充新结果。每次构建都单独记下终端输出的提交、ISO 和 TAR 哈希。光盘生成时间会影响 ISO 哈希。校验值只能证明字节一致，未经发布者签名认证。

## 验证和转入

替换下方占位符，使用从本次构建独立记录的 ISO 哈希。verify 只读回介质，不连接虚拟机。

```powershell
python -X utf8 tools/yimecore/dev32.py verify --sha256 <ISO哈希>
```

后续获准挂载时，在有本机 Hyper-V 管理权限的终端使用 `python -X utf8 tools/yimecore/dev32.py attach --sha256 <ISO哈希>`。入口只允许固定 ID 的 Yime-Dev-x64、单一指定系统盘、无检查点且唯一光驱为空。若失败，保留状态，勿强制替换、扩权共享或重启。只向光驱挂载只读数据，不启动虚拟机、不复制到安装位置、不运行来宾程序。

来宾光盘只有 TEST32.TAR。先用来宾系统的文件哈希工具计算该文件的 SHA-256，与主机独立记录的 tarSHA256 比对。归档中有 origins.json、product-package.json 及 payload。禁止从介质启动、手工覆盖 DLL 或以预览盘替代安装验收。仅在虚拟机正常弹出光盘后重新构建。

本流程不批准注册、真实输入或安装。后续验收须确认旧前端和测试宿主正常退出、DLL 已释放、交付记录完整且可结算。未确认或身份不明立即暂停，保留实例和证据，不做回滚、删除或重放。测试文档只在来宾 C:\YimeTest32 内使用。
