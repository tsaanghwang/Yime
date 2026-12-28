# 音元十个编辑键 · 研究交接

2026-12-17 至 19 日的 test.20 历史研究。文中路径相对于恢复后的实验目录，参见[归档索引](ARCHIVES.zh-CN.md)。不代表后续版本的安装状态或验收结果。

## 1　已证实的结论

- 现有问题（归档内 `RESULT.zh-CN.md`）　TSF 记录的光标位置可能与编辑器实际位置不同。VS Code 正文还出现过删除前恢复旧光标。隔离实验未完成 VS Code 正文、聊天框和 Codex 的十键验收。
- 系统触摸盘（归档内 `windows-touch/RESULT.zh-CN.md`）　在普通多行框里，四方向、退格、Delete 以按键消息到达，由宿主编辑。另四键未在该组验证。
- Chromium 双框（归档内 `chromium-tagged/RESULT.zh-CN.md`）　带标记的退格和左移后输入通过。页面换框后，TSF 焦点通知可能晚于取键。
- 两种基准键盘（归档内 `chromium-tagged/human-delete/RESULT.zh-CN.md`）　实体键盘和系统触摸盘各有 4/18 次删到 B。停顿 65 ms 后仍可删到 B，30 ms 实验键已过期。
- 中段切框（归档内 `chromium-tagged/mid40/RESULT.zh-CN.md`）　41 轮首次误删后均收到焦点通知，后续 164 次请求未入队。未证明漏通知时同样有效。

## 2　建议保留的保护

按交接决定（归档内 `STOP-AND-HANDOFF.zh-CN.md`），无组字时，四方向、Home、End、Page Up、Page Down、退格和 Delete 与实体键盘、系统触摸盘同条件比较。保留三项保护。

1. 拦住输入法已知失效或已撤销的键。
2. 拦住超龄键。10 ms 是实验值（归档内 `chromium-tagged/deadlines/RESULT.zh-CN.md`），可能同时拦住有效操作。
3. 收到焦点变化通知即终止整轮长按（归档内 `chromium-tagged/hold10/RESULT.zh-CN.md`），回到原框也不续发。

确认文字仍只走 TSF。每个动作只走一条通道，失败不换路补发。[架构约束](../../../../project/TOUCH_INPUT_ARCHITECTURE.zh-CN.md)未变，安装版未获准接入按键通道。

## 3　不纳入新验收线的实验组（chromium-tagged 下）

abadelayfine40、abadelaygrid40、abafocus40、abageo40、abageoconfirm40、abalayout40、abaoldslot40、abaoriginshift40、abapacing40、abaphase40、abareflow40、abatest40、abatext40、abawin40

bounds40、cadence40、caret40、chain40、depth256、direct40、drain40、early40、edgeyield40、entry40、event40、expand-replay40、expand40、expect40、extent40、fieldrange、freshness、gap40、held40、hint40、history40、intent40、jump40、keep40、lag40、lagmap40、lease40、local40、lookup40、matched32、middle40、mirror40、mixed40、msgqueue40、narrow40、neighbor40、origin40、overlap40、paired40、partial-replay40、partial40、phase40、postswap40、precisetime、prime40、proof40、query40、queueguard40、queuephase40、race40、recovery40、refind40、refreshcompare、replay40、repress40、reuse40、roll40、scope40、send40、silence40、stall40、stateorder、step40、tail40、triplet40、tsfrecheck40、uiaidentity40、uialocal40、uiasignal40、value40、yield40、zero40

## 4　依赖 UI Automation 的结论（仅限隔离诊断）

限定读取范围（归档内 `chromium-tagged/fieldrange/RESULT.zh-CN.md`）使稳定焦点下的越框读取从 182/252 降至 0/252。复用对象（归档内 `chromium-tagged/reuse40/RESULT.zh-CN.md`）缩短查询，仍会漏掉快速往返。实键退格（归档内 `chromium-tagged/matched32/RESULT.zh-CN.md`）首键通过的 23 轮均完成七连删，另 7 轮首键超时。这些核验不作为日用版前提。
