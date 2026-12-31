"""重算 E1 的三組考題，只輸出彙總，不輸出對話。"""
import json
import re
import sys
from collections import Counter, defaultdict
from pathlib import Path

RUN = re.compile(r"exam-run-(vbug|vfeature|vsvcalert|vhostalert|vroundtimer|vroundoom)-(map|none|a|b)-")
WRITE = re.compile(r"apply_patch|Begin Patch|write_text|\.write\(|sed -i|cat\s*>>?\s*[^/]|gofmt -w|tee .*\.go")
CHECK = re.compile(r"go (test|vet|build)|golangci|cta check|write_stdin|gofmt -l|git (diff|add|status)")
READ = re.compile(r"\b(cat|head|tail|sed|nl|awk|less|more)\b|read_text|\.read\(")
SEARCH = re.compile(r"\b(rg|grep|ls|find)\b")


def category(code):
    if WRITE.search(code):
        return "edit"
    if READ.search(code):
        return "mixed" if SEARCH.search(code) else "read"
    if SEARCH.search(code):
        return "search"
    return "check" if CHECK.search(code) else "other"


def measure(records):
    calls, inputs = [], []
    for item in records:
        if item.get("type") == "custom_tool_call" and item["name"] == "exec":
            calls.append(item["input"])
        if item.get("type") == "token_count" and item.get("info"):
            inputs.append(item["info"]["last_token_usage"]["input_tokens"])
    if len(inputs) != len(calls) + 1 or inputs != sorted(inputs):
        raise ValueError("輪次無法對齊或輸入縮短")
    result = Counter(runs=1, calls=len(calls), total=inputs[-1] - inputs[0])
    edited = False
    early = []
    for code, start, end in zip(calls, inputs[:-1], inputs[1:], strict=True):
        kind = category(code)
        edited |= kind == "edit"
        delta = end - start
        if not edited:
            result["before"] += delta
            if "cta-arch-task" in code:
                kind = "task"
            else:
                early.append(delta)
        result[("post_" if edited else "pre_") + kind] += delta
    if not edited:
        raise ValueError("未辨識到改檔")
    result["majority"] = int(result["before"] * 2 > result["total"])
    result["top_two"] = sum(sorted(early)[-2:])
    return result


def main(root):
    groups = defaultdict(Counter)
    for path in root.glob("2026/12/2[78]/*.jsonl"):
        with path.open() as stream:
            meta = json.loads(next(stream))["payload"]
            match = RUN.match(Path(meta.get("cwd", "")).name)
            if match:
                groups[match.groups()].update(measure(json.loads(line)["payload"] for line in stream))
    if len(groups) != 12 or any(g["runs"] != 5 for g in groups.values()):
        raise ValueError("考卷不齊或有重複，預期 12 組各 5 份")
    for key, counts in sorted(groups.items()):
        print(*key, dict(counts))
    print("all", dict(sum(groups.values(), Counter())))


if __name__ == "__main__":
    main(Path(sys.argv[1]) if len(sys.argv) > 1 else Path.home() / ".codex/sessions")
