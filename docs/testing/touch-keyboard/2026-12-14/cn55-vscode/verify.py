"""Check frozen evidence only. No VS Code, IME or live device access."""
import json
from pathlib import Path


def check(ok, name):
    if not ok:
        raise ValueError(name)


def verify(row):
    name = row["id"]
    field, test, *_ = name.split("-")
    ec = field == "on" or name.endswith("-ec1")
    tag = "DIV" if ec else "INPUT" if field == "input" else "TEXTAREA"
    check(row["control"] == tag and row["editContext"] is ec, name)
    prev = row["before"]
    check(prev["actual"] == "测试", name)
    ops = row["actions"]
    count = {"pair": 2, "seven": 7}.get(test, 1)
    check([a["op"] for a in ops] == ["back"] * count + ["new"], name)
    if field in ("extensions", "markdown"):
        check(row["initial"]["actual"] == "", name)
        check(prev["tsf"][1] == (13 if field == "extensions" else 2) * (1 + ec), name)
    else:
        selection = [1, 2] if test == "selected" else [2, 2]
        check((prev["selection"] or prev["bufferSel"]) == selection, name)
    last_ms = -1
    for i, op in enumerate(ops):
        check(op["ms"] > last_ms and op["hr"] == [0, 0, 0, 0], name)
        last_ms = op["ms"]
        check(op["pre"] == prev["tsf"], name)
        prev = op["after"]
        if op["op"] == "new":
            break
        target = [12, 13, "试"] if field == "extensions" else [1, 2, "试"]
        if field == "off" or (field == "markdown" and not ec and i >= 2):
            target = [0, 0, ""]
        elif i == 1 and (field == "input" or (field == "markdown" and not ec)):
            target = [0, 1, "测"]
        check(op["target"] == target, name)
        if field == "input":
            check(prev["actual"] == ("测" if i == 0 else ""), name)
            check(any(e.get("input") == "deleteContentBackward" for e in prev["events"]), name)
            continue
        check(prev["actual"] == "测试", name)
        if ec and test == "selected":
            check(prev["buffer"] == prev["tsf"][0] == "测" and prev["selection"] == [1, 2], name)
        elif ec:
            updates = [e["range"] for e in prev["events"] if e["type"] == "textupdate"]
            check(updates == [[0, 0], [target[1], target[1]]], name)
        else:
            check(not prev["events"] and prev["buffer"] == "", name)
    final = {"input-caret": "测新", "input-selected": "测新", "input-pair": "新",
             "on-selected": "测新新", "off-selected": "测新"}.get(name, "测试新")
    check(prev["actual"] == row["settled"]["actual"] == final, name)
    if name == "extensions-seed-ec0":
        check(ops[0]["after"]["tsf"][0] == "@installed 测", name)
    if name == "markdown-seven-ec0":
        check([a["after"]["tsf"][0] for a in ops[:2]] == ["测", ""], name)


def main():
    lines = Path(__file__).with_name("trials.jsonl").read_text(encoding="utf-8").splitlines()
    rows = [json.loads(line) for line in lines]
    expected = {f"{field}-{test}" for field in ("input", "on", "off")
                for test in ("caret", "selected", "pair")}
    expected.update({"extensions-seed-ec0", "extensions-seed-ec1", "extensions-seven-ec1",
                     "markdown-seven-ec0", "markdown-seven-ec1"})
    check(len(rows) == len(expected) and {r["id"] for r in rows} == expected, "case matrix")
    for row in rows:
        verify(row)
    print("14 isolated observations, 35 Backspaces and 14 follow-up inserts verified (historical evidence only)")


if __name__ == "__main__":
    main()
