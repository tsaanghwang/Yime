"""Verify the frozen, synthetic readbacks only. Never launch an editor."""
import json
from pathlib import Path


def check(ok, label):
    if not ok:
        raise ValueError(label)


def rows(file):
    for line in Path(__file__).with_name(file).read_text(encoding="utf8").splitlines():
        yield json.loads(line)


def verify(row):
    field, mode, case = key = row["surface"], row["mode"], row["scenario"]
    prefix = "@installed " if field == "search" else ""
    n = 7 if case == "series" else 1
    text = "测试" * (4 if n == 7 else 1)
    check(row["versions"] == ["browser", "43.8.13", "1.150.0"] and row["confirmed"], key)
    check(row["route"] == {"input":"tsf", "markdown":"document", "search":"embedded"}[field], key)
    changes = []

    def observe(value, sample, selected=False):
        dom, model, tsf = sample["dom"], sample["model"], sample["store"]
        check(dom["focus"] and dom["visible"] == prefix + value, key)
        check(dom["ec"] == (mode == "on") and dom["monaco"] == (field != "input"), key)
        check(not any(e[0] in ("keydown", "keyup") for e in dom["events"]), key)
        check(tsf["callback"] == tsf["request"] == 0, key)
        end = len(value)
        start = end - int(selected)
        if field != "search":
            check(model["text"] == value, key)
        if field == "markdown":
            check([model["start"], model["end"]] == [start, end], key)
            check(model["changes"] == changes and model["version"] == 1 + len(changes), key)
        if field == "input" or dom["ec"]:
            check(dom["buffer"] == prefix + value, key)
            check(dom["selection"] == [len(prefix) + start, len(prefix) + end], key)
            check(tsf["selection"]["acp"] == dom["selection"], key)
            check(tsf["store"]["units"] == len(prefix + value), key)
        else:
            check(dom["buffer"] == "" and tsf["store"]["units"] == 0, key)

    observe(text, row["before"], case == "selected")
    check(len(row["deletes"]) == n, key)
    for i, step in enumerate(row["deletes"]):
        check(step["sequence"] == 3 + i * 2, key)
        receipt = step["deletion"]
        if field == "input":
            check(receipt["target"]["acp"] == [1, 2] and receipt["write"] == 0, key)
        if field == "markdown":
            check(receipt == dict(start=len(text)-1, end=len(text), result=text[:-1], writes=1), key)
        if field == "search":
            check(receipt == {"commands": 1}, key)
        text = text[:-1]
        changes.append([2+i, len(text), 1, 0])
        observe(text, step["after"])
    check(text == "测" and row["insert"]["sequence"] == 3 + 2*n, key)
    changes.append([2+n, 1, 0, 1])
    observe("测新", row["after"])
    observe("测新", row["settled"])
    trace = row["trace"]
    check([r[1] for r in trace] == list(range(3, 4 + 2*n, 2)), key)
    check(len({r[0] for r in trace}) == n+1, key)
    check([r[2] for r in trace] == ["backspace"] * n + ["insert"], key)
    return key


def main():
    expected = {(f, m, c) for f in ("markdown", "search", "input")
                for m in ("on", "off") if f != "input" or m == "off"
                for c in ("caret", "selected")}
    expected.update(("markdown", m, "series") for m in ("on", "off"))
    keys = [verify(row) for row in rows("cases.jsonl")]
    check(set(keys) == expected and len(keys) == len(expected), "coverage")
    mixed = list(rows("mixed.jsonl"))
    check(len(mixed) == 8, "mixed coverage")
    for row in mixed:
        dom = row["settled"]["dom"]
        check(dom["visible"].endswith("测新"), "mixed view")
        if dom["ec"]:
            check(dom["buffer"].endswith("测新新"), "mixed buffer")
    print("Verified 12 final cases, 24 deletions, 12 fresh inserts and 8 mixed-route controls.")


if __name__ == "__main__":
    main()
