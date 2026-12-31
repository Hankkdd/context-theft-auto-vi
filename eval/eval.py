#!/usr/bin/env python3
import argparse
import hashlib
import io
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parent.parent
BASE = '60ef9e8478ef9fba16bc54a83d0ad26034760042'
TASKS = {
    'feature': ('internal/check/check.go', '\tif s.Forbid.Regexp != nil {\n\t\tif n := len(matching(s.Forbid, out.String())); n > 0 {\n\t\t\treturn fmt.Sprintf("指令有過，但有 %d 行不該出現的輸出", n)\n\t\t}\n\t}\n', ''),
    'bug': ('internal/quota/quota.go', 'return Window{Length: length, Used: min(*used, 100), Reset: reset}, nil', 'return Window{Length: length, Used: *used, Reset: reset}, nil'),
    'change': ('internal/project/project.go', 'const defaultTimeout = 10 * time.Minute', 'const defaultTimeout = 5 * time.Minute'),
}

def make(dest, task, reference=False):
    data = subprocess.check_output(['git', '-C', str(ROOT), 'archive', BASE])
    dest.mkdir()
    with tarfile.open(fileobj=io.BytesIO(data)) as archive:
        archive.extractall(dest, filter='data')
    for p in dest.rglob('*_test.go'):
        p.unlink()
    # 不把答案或此評分工具帶進考生素材。
    shutil.rmtree(dest / 'eval', ignore_errors=True)
    for p in [dest / 'README.md', dest / 'docs', dest / 'AGENTS.md']:
        if p.is_dir():
            shutil.rmtree(p)
        elif p.exists():
            p.unlink()
    path, old, new = TASKS[task]
    if not reference:
        p = dest / path
        text = p.read_text()
        if text.count(old) != 1:
            raise ValueError('固定版本與題目補丁不符')
        text = text.replace(old, new)
        if task == 'bug':
            text = text.replace('\t// 超用時可能回報超過 100%，不能當成讀不到，不然用完的帳號會被當正常\n', '')
        p.write_text(text)
    (dest / 'TASK.md').write_text((ROOT / 'eval' / (task + '.md')).read_text())

def files(root):
    result = {}
    for p in root.rglob('*'):
        if p.is_symlink():
            raise ValueError('不接受符號連結')
        if p.is_file():
            result[str(p.relative_to(root))] = hashlib.sha256(p.read_bytes()).hexdigest()
    return result

def grade(candidate, task):
    with tempfile.TemporaryDirectory(prefix='cta-eval-') as tmp:
        tmp = Path(tmp)
        starter = tmp / 'starter'
        make(starter, task)
        expected, actual = files(starter), files(candidate)
        allowed = TASKS[task][0]
        differences = sorted(k for k in expected.keys() | actual.keys() if k != allowed and expected.get(k) != actual.get(k))
        if differences or allowed not in actual:
            print('範圍不符：' + ', '.join(differences or [allowed + ' 不存在']))
            return 2
        work = tmp / 'work'
        shutil.copytree(candidate, work)
        hidden = ROOT / 'eval' / 'hidden' / (task + '_test.txt')
        shutil.copyfile(hidden, work / Path(allowed).parent / 'eval_hidden_test.go')
        result = subprocess.run(['go', 'test', '-count=1', './...'], cwd=work)
        print('評分：' + ('通過' if result.returncode == 0 else '未通過'), flush=True)
        return 0 if result.returncode == 0 else 1

parser = argparse.ArgumentParser()
parser.add_argument('action', choices=['prepare', 'grade', 'reference'])
parser.add_argument('task', choices=TASKS)
parser.add_argument('directory', type=Path)
args = parser.parse_args()
if args.action == 'grade':
    raise SystemExit(grade(args.directory.resolve(), args.task))
make(args.directory.resolve(), args.task, args.action == 'reference')
