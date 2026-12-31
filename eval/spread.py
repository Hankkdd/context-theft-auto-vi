#!/usr/bin/env python3
"""從 git 歷史算每次改動跨幾個資料夾、哪些檔案常常一起改。用法：spread.py <repo> [天數]"""
import collections, itertools, os, subprocess, sys

# 說明和鎖定檔跟著誰改都正常，算進去會讓每次改動看起來都很分散。
SKIP = (".md", ".lock", ".sum", "-lock.json", "-lock.yaml", ".baseline")

repo, days = sys.argv[1], int((sys.argv[2:] or ["60"])[0])
if subprocess.run(["git", "-C", repo, "rev-parse", "--verify", "HEAD"],
                  capture_output=True).returncode != 0:
    sys.exit("這段時間沒有改到程式的 commit")
log = subprocess.run(
    ["git", "-C", repo, "-c", "core.quotepath=false", "log", "--no-merges", f"--since={days} days ago", "--format=%x00", "--name-only"],
    capture_output=True, text=True, check=True,
).stdout
changes = [[f for f in c.split("\n") if f and not f.endswith(SKIP)] for c in log.split("\0")]
changes = [c for c in changes if c]
if not changes:
    sys.exit("這段時間沒有改到程式的 commit")

folders = sorted(len({os.path.dirname(f) for f in c}) for c in changes)
wide = sum(n >= 3 for n in folders)
print(f"commits={len(changes)} 資料夾數中位={folders[len(folders) // 2]} 跨3個以上={wide / len(changes):.0%}")

times, pairs = collections.Counter(), collections.Counter()
for files in changes:
    times.update(files)
    if len(files) <= 30:  # 大搬家會讓所有檔案看起來都互相綁住
        pairs.update(itertools.combinations(sorted(files), 2))
found = [(n, n / min(times[a], times[b]), a, b) for (a, b), n in pairs.items() if n >= 3 and os.path.dirname(a) != os.path.dirname(b)]
for n, share, a, b in sorted(found, reverse=True)[:10]:
    print(f"一起改 {n} 次（{share:.0%}） {a} ↔ {b}")

def is_test(path):
    parts = path.lower().split("/")
    name = parts[-1]
    return (any(part in ("test", "tests", "__tests__") for part in parts[:-1])
            or name.startswith(("test_", "test-"))
            or any(mark in name for mark in ("_test.", "-test.", ".test.", ".spec.")))

hot_times, local_pairs = collections.Counter(), collections.Counter()
for files in changes:
    eligible = [f for f in files if not is_test(f)]
    hot_times.update(eligible)
    if len(files) <= 30:
        local_pairs.update((a, b) for a, b in itertools.combinations(sorted(eligible), 2)
                           if os.path.dirname(a) == os.path.dirname(b))

print("熱點檔")
hotspots = []
for path, count in hot_times.items():
    try:
        with open(os.path.join(repo, path), "rb") as f:
            lines = sum(1 for _ in f)
    except (OSError, ValueError):
        continue
    hotspots.append((count, path, lines))
for count, path, lines in sorted(hotspots, key=lambda item: (-item[0], item[1]))[:10]:
    print(f"熱點 {count} 次（{count / len(changes):.0%}） {lines} 行 {path}")

print("同資料夾一起改")
local_found = [(n, n / min(hot_times[a], hot_times[b]), a, b)
               for (a, b), n in local_pairs.items() if n >= 3]
for n, share, a, b in sorted(local_found, reverse=True)[:10]:
    print(f"一起改 {n} 次（{share:.0%}） {a} ↔ {b}")
