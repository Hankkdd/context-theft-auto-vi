"""E1.1：用起始版本定位考卷裡實際回傳的原始碼。"""
import io
import json
import re
import subprocess
import sys
import tarfile
from collections import Counter, defaultdict
from functools import lru_cache
from pathlib import Path

from phases import RUN, WRITE, measure


def git(*args):
    return subprocess.check_output(["git", "-C", sys.argv[1], *args])


@lru_cache(maxsize=8)
def source(base):
    files, unique = {}, {}
    with tarfile.open(fileobj=io.BytesIO(git("archive", base))) as archive:
        for entry in archive:
            if not entry.isfile() or not entry.name.endswith((".go", ".md")):
                continue
            lines = archive.extractfile(entry).read().decode().splitlines()
            files[entry.name] = lines
            for i, line in enumerate(lines):
                unique[line] = None if line in unique else (entry.name, i)
    return files, unique


def strings(obj):
    if isinstance(obj, str):
        yield obj
    elif isinstance(obj, list):
        for child in obj:
            yield from strings(child)
    elif isinstance(obj, dict):
        yield from strings(list(obj.values()))


def outputs(item):
    for part in item["output"]:
        text = part["text"]
        try:
            yield from strings(json.loads(text))
        except ValueError:
            # 外層截斷後只解碼還看得見的完整行，兩端不相接。
            if "truncated output" in text and any(
                s.startswith(("{", "[")) and r"\n" in s for s in text.splitlines()
            ):
                for segment in text.splitlines():
                    decoded = []
                    for line in segment.split(r"\n"):
                        try:
                            decoded.append(json.loads('"' + line + '"'))
                        except ValueError:
                            decoded.append("")
                    yield "\n".join(decoded)
            else:
                yield text


def locate(text, files, unique):
    # 先用唯一行定位，再沿連續相同的上下文補回括號等重複行。
    lines = [re.sub(r"^(?:[\w./-]+[:-])?\s*\d+[:\t-]", "", s)
             for s in text.splitlines()]
    matched = {}
    for j, line in enumerate(lines):
        anchor = unique.get(line)
        if not anchor or j in matched or len(line.strip()) < 6:
            continue
        name, i = anchor
        for step in (1, -1):
            k, pos = j, i
            while (0 <= k < len(lines) and 0 <= pos < len(files[name])
                   and lines[k] == files[name][pos]):
                if lines[k].strip():
                    matched[k] = (name, pos)
                k += step
                pos += step
    return set(matched.values())


def changes(base, branch):
    git("merge-base", "--is-ancestor", base, branch)
    diff = git("diff", "--no-renames", "-U0", base, branch, "--", "*.go", "*.md").decode()
    changed, removed, inserted = set(), set(), set()
    for line in diff.splitlines():
        if line.startswith("--- a/"):
            name = line[6:]
            changed.add(name)
        if match := re.match(r"@@ -(\d+)(?:,(\d+))? ", line):
            start, count = int(match[1]) - 1, int(match[2] or 1)
            if not count:
                inserted.add((name, start))
            removed.update((name, i) for i in range(start, start + count))
    return changed, removed, inserted


def analyze(meta, records, frequency, kinds=None):
    base, branch = meta["git"]["commit_hash"], meta["git"]["branch"]
    files, unique = source(base)
    changed, removed, inserted = changes(base, branch)
    calls = [x for x in records if x.get("type") == "custom_tool_call"]
    results = {x["call_id"]: x for x in records if x.get("type") == "custom_tool_call_output"}
    inputs = [x["info"]["last_token_usage"]["input_tokens"] for x in records
              if x.get("type") == "token_count" and x.get("info")]
    first = next(i for i, x in enumerate(calls) if WRITE.search(x["input"]))
    early = [i for i in range(first) if "cta-arch-task" not in calls[i]["input"]]
    top = sorted(early, key=lambda i: inputs[i] - inputs[i+1])[:2]
    total = sum(inputs[i+1] - inputs[i] for i in top)
    if len(top) != 2 or total != measure(records)["top_two"]:
        raise ValueError("與 E1 不符")
    stats = Counter(tokens=total, runs=1)
    selected, later, before = set(), set(), set()
    for i, call in enumerate(calls):
        if i not in top and (i < min(top) or WRITE.search(call["input"])):
            continue
        texts = list(outputs(results[call["call_id"]]))
        hits = set().union(*(locate(t, files, unique) for t in texts))
        later.update(hits & selected)
        if i < first:
            before.update(hits & selected)
        if i in top:
            stats["truncated"] += any(
                "truncated output" in p["text"] for p in results[call["call_id"]]["output"]
            )
            stats["located"] += bool(hits)

            stats["both"] += len(selected & hits)
            for name, count in Counter(f for f, _ in hits).items():
                size = sum(bool(s.strip()) for s in files[name])
                stats["files"] += 1
                stats["full"] += count == size
                stats["file_lines"] += count
                if count == size:
                    stats["full_lines"] += count
                    stats["full_changed"] += name in changed
                    stats["full_touched"] += count if name in changed else 0
                stats["near"] += count >= size * .9
                stats["small"] += count < size * .25
            selected.update(hits)
    if kinds is not None:
        classify(base, branch, selected, changed, removed, inserted, kinds)
    names = {f for f, _ in selected}
    for name in names:
        frequency[name].update(runs=1, changed=int(name in changed),
                               lines=sum(f == name for f, _ in selected))
    stats.update(lines=len(selected), touched=sum(f in changed for f, _ in selected),
                 removed=len(selected & removed), reread=len(later), early=len(before),
                 paths=len(names), modified=len(names & changed))
    return stats


@lru_cache(maxsize=8)
def syntax(base):
    files, _ = source(base)
    data = {name: "\n".join(lines) for name, lines in files.items() if name.endswith(".go")}
    helper = Path(__file__).with_name("readkind") / "main.go"
    return json.loads(subprocess.check_output(["go", "run", helper], input=json.dumps(data).encode()))


def classify(base, branch, selected, changed, removed, inserted, counts):
    rows = syntax(base)
    tests = {f for f, _ in selected if f.endswith("_test.go")}
    counts["runs_read_tests"] += bool(tests)
    diff = git("diff", "--numstat", "--no-renames", base, branch, "--", "*_test.go")
    added = {f for line in diff.decode().splitlines()
             for n, _, f in [line.split("\t")] if n.isdigit() and int(n)}
    counts["runs_add_tests"] += bool(added)
    counts["runs_read_add"] += bool(tests and added)
    counts["runs_same_test"] += bool(tests & added)
    # 純新增只有前一行的座標，前後同屬一個函式才算插在函式內。
    edited = {(f, rows[f][i]["Function"]) for f, i in removed if f in rows}
    for f, i in inserted:
        if f in rows and 0 <= i < len(rows[f]) - 1:
            fn = rows[f][i]["Function"]
            if fn == rows[f][i+1]["Function"]:
                edited.add((f, fn))
    for f, i in selected:
        if f.endswith(".md"):
            kind = "docs"
        elif f.endswith("_test.go"):
            kind = "test"
        else:
            kind = rows[f][i]["Kind"]
        counts[kind] += 1
        if f in changed:
            counts[kind + "_file"] += 1
        if (f, i) in removed:
            counts[kind + "_removed"] += 1
        if f in rows and (fn := rows[f][i]["Function"]):
            counts[kind + "_fn"] += 1
            if (f, fn) in edited:
                counts[kind + "_edited"] += 1


def main(root, breakdown=False):
    kinds = defaultdict(Counter)
    groups, frequency, branches = defaultdict(Counter), defaultdict(Counter), set()
    for path in sorted(root.glob("2026/12/2[78]/*.jsonl")):
        with path.open() as stream:
            meta = json.loads(next(stream))["payload"]
            if match := RUN.match(Path(meta.get("cwd", "")).name):
                branches.add(meta["git"]["branch"])
                records = [json.loads(s)["payload"] for s in stream]
                detail = kinds[match[1]] if breakdown else None
                groups[match[1]].update(analyze(meta, records, frequency, detail))
    total = sum(groups.values(), Counter())
    if len(branches) != 60 or total["runs"] != 60 or total["tokens"] != 594776:
        raise ValueError("考卷不齊或與 E1 不符")
    if breakdown:
        kinds["all"] = sum(kinds.values(), Counter())
        for name, counts in sorted(kinds.items()):
            lines = sum(v for k, v in counts.items() if "_" not in k)
            if lines != (total if name == "all" else groups[name])["lines"]:
                raise ValueError("分類行數不符")
            print(name, json.dumps(counts, sort_keys=True))
        return
    for name, counts in sorted(groups.items()):
        print(name, dict(sorted(counts.items())))
    print("all", dict(sorted(total.items())))
    for name in sorted(frequency, key=lambda f: (-frequency[f]["runs"], f)):
        print(name, dict(frequency[name]))


if __name__ == "__main__":
    args = [a for a in sys.argv[2:] if a != "--kinds"]
    main(Path(args[0]) if args else Path.home() / ".codex/sessions", "--kinds" in sys.argv)
