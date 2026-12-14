"""Offline checks of this capture. No application or live profile access."""
import json
from pathlib import Path


def require(condition, case):
    if not condition:
        raise ValueError(case)


def read(file):
    lines = Path(__file__).with_name(file).read_text(encoding="utf8").splitlines()
    return [json.loads(line) for line in lines]


def verify_mapping(row):
    # The captured inputs only use BMP characters and simple selections.
    a, b = row["prev"]
    x, y = row["range"]
    s, e = row["next"]
    value, buffer = row["text"], row["buf"]
    left, right = max(0, a - x), max(0, y - b)
    delta = s - x - len(value) if s == e and a == b else 0
    text = buffer[a:x] + value + buffer[y:b]
    if left or right or delta:
        calls = [["compositionType", text, left, right, delta]]
    else:
        calls = [["type", text]]
        if text:
            calls.append(["model.type", text])
    require(calls == row["calls"], row["id"])
    return calls


def main():
    rows = read("events.jsonl")
    names = {"caret", "selected", "direct", "plain", "plainReset", "plainSelected",
             "off", "search-on", "search-off"}
    require(len(rows) == len(names) and {r["mode"] for r in rows} == names, "coverage")
    dom = {}
    for row in rows:
        name = row["mode"]
        for step in row["steps"]:
            edit = step["edit"]
            require(all(edit[k] == 0 for k in ("request", "callback", "write", "select")), name)
            require(step["after"]["dom"]["focused"] and step["after"]["read"]["callback"] == 0, name)
            if step["op"] == "back" and name != "off":
                require(edit["target"]["sample"] == "last" and edit["target"]["units"] == 1, name)
        dom[name] = [s["after"]["dom"] for s in row["steps"]]
        if name == "search-off":
            after = row["steps"][0]["after"]
            require(after["read"]["store"]["units"] == 12 and not after["dom"]["events"], name)
            require(after["dom"]["line"] == "@installed 测试", name)

    for name, end in (("plain", 2), ("plainReset", 2), ("caret", 2), ("search-on", 13)):
        events = dom[name][0]["events"]
        updates = [e for e in events if e["type"] == "textupdate"]
        require(updates[0]["next"] == [end - 1, end] and updates[0]["range"] == [0, 0], name)
        reset = [e for e in events if e["type"] == "updateSelection"]
        if name == "plain":
            require(not reset and updates[1]["range"] == [1, 2] and dom[name][0]["buf"] == "测", name)
        else:
            require(reset[0]["sel"] == [end - 1, end] and reset[0]["args"][:2] == [end, end], name)
            require(updates[1]["range"] == [end, end] and dom[name][0]["buf"].endswith("测试"), name)

    deletion, new = dom["selected"]
    require(deletion["buf"] == "测" and deletion["line"] == "测试", "selected delete")
    require(dom["direct"][0]["line"] == "测新" and new["line"] == "测新新", "duplicate")
    require(dom["caret"][1]["line"] == "测试新" and dom["caret"][1]["buf"] == "测试新新", "buffer")
    require(dom["off"][0]["line"] == "测试" and dom["off"][0]["buf"] == "", "textarea")
    calls = {r["id"]: verify_mapping(r) for r in read("mapping.jsonl")}
    require(len(calls) == 6 and calls["selected-delete"] == [["type", ""]], "empty type")
    require(calls["after-delete"][-1] == ["model.type", "新新"], "misaligned")
    require(calls["direct"] == calls["aligned-counterfactual"] == [["type", "新"], ["model.type", "新"]],
            "aligned")
    print("Verified 9 control observations and 6 isolated method cases. Historical evidence only.")


if __name__ == "__main__":
    main()
