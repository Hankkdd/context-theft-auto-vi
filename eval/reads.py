#!/usr/bin/env python3
"""從 Claude Code 對話紀錄估算重讀比例。用法：reads.py [--sample N] <專案資料夾名片段>..."""
import collections, glob, json, os, random, re, sys

# agent 多半用 shell 讀寫檔，只看 Read／Edit 會漏掉大部分，所以要拆指令。
PATH = re.compile(r"(?<![\w/.*$~-])((?:~/|/|\.{1,2}/)?(?:[\w@.\[\]-]+/)*[\w@\[\]-][\w@.\[\]-]*\.[A-Za-z]{1,5})(?![\w/*])")
READ = re.compile(r"^\s*(?:cat|sed\s+-n|head|tail|nl|awk)\s")
WRITE = re.compile(r"^\s*(?:sed\s+-i|perl\s+-\w*i|tee)\s")
REDIRECT = re.compile(r"(?<![0-9&])>>?\s*([\w@./~\[\]-]+\.[A-Za-z]{1,5})\b")


def split(cmd):
    """依引號外的 ; | & 換行切開；heredoc 的內文不是指令，丟掉。"""
    cmd = re.sub(r"<<-?\s*['\"]?(\w+)['\"]?([^\n]*)\n.*?\n\s*\1\b", r" \2", cmd, flags=re.S)
    out, buf, quote = [], "", ""
    for ch in cmd:
        if quote:
            quote = "" if ch == quote else quote
        elif ch in "'\"":
            quote = ch
        elif ch in ";|&\n":
            out.append(buf)
            buf = ""
            continue
        buf += ch
    return out + [buf]


def lines(text, args):
    """這次讀了哪幾行；看不出來就當整個檔。"""
    if args.get("offset") or args.get("limit"):
        start = int(args.get("offset") or 1)
        return start, start + int(args.get("limit") or 2000)
    found = re.search(r"sed\s+-n\s+['\"]?(\d+)(?:,(\d+))?p", text)
    if found:
        return int(found[1]), int(found[2] or found[1])
    found = re.match(r"\s*head\s+(?:-n\s*|-)(\d+)", text)
    return (1, int(found[1])) if found else (1, 10**6)


def touched(name, args, cwd):
    """回傳 [(讀或寫, 絕對路徑, 行範圍, 判斷依據)]。"""
    if name in ("Read", "Edit", "Write"):
        path = args.get("file_path", "")
        return [("R" if name == "Read" else "W", path, lines("", args), name)]
    out = []
    for part in split(args.get("command", "")) if name == "Bash" else []:
        moved = re.match(r"\s*cd\s+([^\s'\"$]+)\s*$", part)
        if moved:
            cwd = os.path.join(cwd, os.path.expanduser(moved[1]))
        bare = re.sub(r"'[^']*'|\"[^\"]*\"", " ", REDIRECT.sub(" ", part))
        found = [("W", p) for p in REDIRECT.findall(part)]
        if READ.match(part):
            found += [("R", p) for p in PATH.findall(bare)]
        elif WRITE.match(part):
            found += [("W", p) for p in PATH.findall(bare)]
        out += [(kind, os.path.join(cwd, os.path.expanduser(p)), lines(part, {}), part) for kind, p in found]
    return out


def scan(log):
    seen, state, count, compact, picks = set(), {}, collections.Counter(), 0, []
    for line in open(log, errors="replace"):
        if '"isCompactSummary":true' in line:
            compact += 1
        if '"tool_use"' not in line:
            continue
        try:
            row = json.loads(line)
        except ValueError:
            continue
        if row.get("type") != "assistant" or row.get("isSidechain"):
            continue
        for block in row["message"].get("content", []):
            if block.get("type") != "tool_use" or block["id"] in seen:
                continue
            seen.add(block["id"])
            for kind, path, (start, end), why in touched(block["name"], block["input"], row.get("cwd", "/")):
                path = os.path.normpath(path)
                if path.startswith(("/tmp/", os.path.expanduser("~/.claude"))):
                    continue
                picks.append((kind, path, start, end, why))
                if kind == "W":
                    state[path] = ("after_edit", compact, [])
                    continue
                reason, stretch, ranges = state.get(path, ("new", compact, []))
                if stretch != compact:
                    reason, ranges = "after_compact", []
                # 分段讀同一個檔不算重讀，和讀過的範圍重疊一半以上才算。
                overlap = max((min(end, e) - max(start, s) + 1 for s, e in ranges), default=0)
                if overlap * 2 >= end - start + 1:
                    reason = "same_stretch"
                elif ranges:
                    reason = "new"
                count[reason] += 1
                state[path] = (reason, compact, ranges + [(start, end)])
    return count, picks


def main(args):
    sample = int(args.pop(1)) if args[:1] == ["--sample"] else 0
    names = args[1:] if sample else args
    picks = []
    for name in names:
        total, sessions = collections.Counter(), 0
        for log in glob.glob(os.path.expanduser(f"~/.claude*/projects/*{name}*/*.jsonl")):
            count, found = scan(log)
            picks += found
            if sum(count.values()) >= 5:
                total += count
                sessions += 1
        reads = sum(total.values()) or 1
        print(name, f"sessions={sessions} reads={reads}", *(f"{k}={total[k] / reads:.0%}" for k in ("new", "same_stretch", "after_edit", "after_compact")))
    random.seed(1)
    for kind, path, start, end, why in random.sample(picks, min(sample, len(picks))):
        print(kind, path, f"{start}-{end}", "|", why.strip()[:160].replace("\n", " ⏎ "))


main(sys.argv[1:])
