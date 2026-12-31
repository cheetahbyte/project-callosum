import argparse
import collections
import hashlib
import io
import json
from pathlib import Path
import re
import subprocess
import tokenize


BASELINE = Path('scripts/comments.lock')
SQL = re.compile(r'''(?:'(?:''|[^'])*'|"(?:""|[^"])*"|`[^`]*`|\[[^\]]*\])|(--[^\n]*|/\*.*?\*/)''', re.S)
SHELL = re.compile(r'''\\.|'(?:[^']*)'|"(?:\\.|[^"\\])*"|(?<!\S)(#[^\n]*)''')


def comments(path, source):
    if path.endswith('.py'):
        for t in tokenize.generate_tokens(io.StringIO(source).readline):
            if t.type == tokenize.COMMENT and not (t.start == (1, 0) and t.string.startswith('#!')):
                yield t.start[0], t.string
        return
    sql = path.endswith('.sql')
    for match in (SQL if sql else SHELL).finditer(source):
        value = match[1]
        if not value or value.startswith(('#!', '-- name: ')):
            continue
        yield source.count('\n', 0, match.start()) + 1, value


def inventory():
    files = subprocess.check_output(['git', 'ls-files', '-co', '--exclude-standard', '-z']).decode().split('\0')
    paths = [p for p in files if p and Path(p).is_file()]
    go = [p for p in paths if p.endswith('.go')]
    result = subprocess.check_output(['go', 'run', './scripts/commentlint', *go])
    for line in result.splitlines():
        yield json.loads(line)
    for path in paths:
        if path.endswith(('.py', '.sql', '.sh')) or path.startswith('.githooks/'):
            for number, value in comments(path, Path(path).read_text()):
                yield path, number, value


def save(current):
    groups = collections.defaultdict(list)
    for path, digest in sorted(current.elements()):
        groups[path].append(digest)
    BASELINE.write_text(json.dumps(groups, separators=(', ', ': ')).replace('], ', '],\n') + '\n')


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--shrink', action='store_true')
    parser.add_argument('--list', action='store_true')
    args = parser.parse_args()
    allowed = collections.Counter((p, h) for p, hashes in json.loads(BASELINE.read_text()).items() for h in hashes)
    current = collections.Counter()
    for path, number, value in inventory():
        key = path, hashlib.sha256(value.encode()).hexdigest()[:20]
        current[key] += 1
        if args.list or current[key] > allowed[key]:
            print(f'{path}:{number}: {value}')
    if current - allowed:
        raise SystemExit('New comments: remove prose or record the decision in docs/adr/.')
    if allowed - current:
        if not args.shrink:
            raise SystemExit('Retire removed comments: python3 scripts/check_comments.py --shrink')
        save(current)


if __name__ == '__main__':
    main()
