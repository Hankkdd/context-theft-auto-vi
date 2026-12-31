"""讀取 E2 的 Codex 考卷用量，依題目分層重抽。"""
import json
import math
import random
import re
import statistics
import sys
from pathlib import Path

from phases import WRITE

PAPER = re.compile(r"先讀 /tmp/cta-e2/((?:bug|svc)[abc][1-5])\.md")
READ = re.compile(r"outline (?:match|decl)|\.go\b|\brg\b|\bgrep\b")


def usage(path):
    name = None
    inputs, calls = [], []
    compact = resumed = False
    with path.open() as stream:
        for raw in stream:
            event = json.loads(raw)
            p = event["payload"]
            t = p.get("type", "")
            if t == "message" and p.get("role") == "user":
                if "上次執行中斷" in raw:
                    resumed = True
                if not name:
                    if "# AGENTS.md instructions" in raw:
                        continue
                    match = PAPER.search(raw)
                    if not match:
                        return
                    name = match[1]
            if "compact" in t or "compact" in event["type"]:
                compact = True
            if t == "token_count" and p.get("info"):
                info = p["info"]
                inputs.append(info["last_token_usage"]["input_tokens"])
                u = info["total_token_usage"]
            if t in ("custom_tool_call", "function_call"):
                calls.append(p.get("input") or p.get("arguments", ""))
    if not name:
        return
    if compact or not inputs:
        raise ValueError(name)
    cost = (u["input_tokens"] - .95 * u["cached_input_tokens"] + 5 * u["output_tokens"]) / 1e6
    reads = []
    outlined, reopened = set(), set()
    for code in calls:
        if WRITE.search(code):
            break
        paths = set(re.findall(r"[\w/.-]+\.go\b", code))
        if "outline " in code:
            outlined.update(paths)
        elif re.search(r"\b(cat|sed|head|tail|nl)\b", code):
            reopened.update(paths & outlined)
        if READ.search(code) and not re.search(r"rg --files", code):
            reads.append(code)
    mode = next((m[1] for s in reads if (m := re.search(r"outline (decl|match)", s))), "-")
    return name, (max(inputs) - inputs[0], cost, max(0, len(reads)-1), mode, resumed, len(reopened))


def compare(rows):
    rng = random.Random(20261228)
    for group in "bc":
        cells = [[math.log(rows[f"{q}{g}{i}"][0]) for i in range(1, 6)]
                 for q in ("bug", "svc") for g in ("a", group)]

        def effect(samples):
            a, b, c, d = [sum(x)/5 for x in samples]
            return 100 * math.expm1((b-a+d-c)/2)

        boot = sorted(effect([rng.choices(c, k=5) for c in cells]) for _ in range(20000))
        print(group, effect(cells), boot[250], boot[-251])
        for q in ("bug", "svc"):
            for include in (True, False):
                means = [statistics.geometric_mean(
                    v[0] for k, v in rows.items()
                    if k.startswith(q + g) and (include or not v[4])
                ) for g in ("a", group)]
                print(group, q, "all" if include else "uninterrupted", means, means[1]/means[0]-1)
    for group in "abc":
        sample = [v for key, v in rows.items() if key[3] == group]
        print(group, statistics.mean(v[1] for v in sample), statistics.mean(v[2] for v in sample))


if __name__ == "__main__":
    rows = {}
    for arg in sys.argv[1:]:
        if result := usage(Path(arg)):
            key, values = result
            if key in rows:
                raise ValueError(key)
            rows[key] = values
    for key in sorted(rows):
        print(key, *rows[key])
    if len(rows) == 30:
        compare(rows)
