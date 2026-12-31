"""E3：用本機 Claude 對話和考卷算用量、修改範圍與區間。"""
import json
import math
import random
import re
import statistics
import sys
from pathlib import Path

from phases import WRITE

PAPER = re.compile(r"/tmp/cta-e3/((?:svc|host)[abc][123])\.md")


def usage(path):
    name = None
    responses = {}
    first_edit = None
    with path.open() as stream:
        for raw in stream:
            row = json.loads(raw)
            message = row.get("message") or {}
            if row["type"] == "user" and not name:
                match = PAPER.search(str(message))
                if not match:
                    return
                name = match[1]
            if row.get("subtype") == "compact_boundary" and name:
                raise ValueError(f"{name} 壓縮過")
            if row["type"] != "assistant" or not message.get("usage") or message.get("model") == "<synthetic>":
                continue
            key = message["id"]
            responses[key] = message
            for block in message["content"]:
                if block["type"] != "tool_use" or first_edit:
                    continue
                if block["name"] in ("Edit", "Write", "MultiEdit") or WRITE.search(block["input"].get("command", "")):
                    first_edit = key
    if not name:
        return
    inputs = {}
    total = cost = 0
    for key, msg in responses.items():
        if "sonnet-5-6" not in msg["model"]:
            raise ValueError(msg["model"])
        u = msg["usage"]
        i, o = u["input_tokens"], u["output_tokens"]
        read, write = u["cache_read_input_tokens"], u["cache_creation_input_tokens"]
        inputs[key] = i + read + write
        total += inputs[key] + o
        long = (u.get("cache_creation") or {}).get("ephemeral_1h_input_tokens", 0)
        cost += (2 * (i + .05*read + 1.25*(write-long) + 2*long) + 10*o) / 1e6
    start = next(iter(inputs.values()))
    return name, [max(inputs.values())-start, total, inputs[first_edit]-start if first_edit else None, cost]


def files(root):
    return {p.relative_to(root): p.read_bytes() for p in root.rglob("*.go")
            if not p.name.endswith("_test.go")}


def compare(rows):
    rng = random.Random(20261228)
    for left, right in ("ab", "bc"):
        cells = [[math.log(rows[f"{q}{g}{i}"][0]) for i in range(1, 4)]
                 for q in ("svc", "host") for g in (left, right)]

        def effect(samples):
            a, b, c, d = [statistics.mean(x) for x in samples]
            return 100 * math.expm1((b-a+d-c)/2)

        boot = sorted(effect([rng.choices(c, k=3) for c in cells]) for _ in range(20000))
        print(right, left, effect(cells), boot[250], boot[-251])


def main(root, logs):
    rows = {}
    for path in logs:
        if result := usage(path):
            name, values = result
            if name in rows:
                raise ValueError(name)
            old, new = files(root/name[-2]), files(root/name)
            changed = sum(new.get(p) != data for p, data in old.items())
            rows[name] = values + [changed, len(new.keys()-old.keys())]
    for name in sorted(rows):
        print(name, *rows[name])
    if len(rows) == 18:
        compare(rows)


if __name__ == "__main__":
    main(Path(sys.argv[1]), map(Path, sys.argv[2:]))
