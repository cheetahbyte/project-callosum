import argparse
import collections
import hashlib
import io
import json
from pathlib import Path
import re
import subprocess
import tokenize


BASELINES = {
    'apps/axon/': Path('scripts/axon-comments.lock'),
    '': Path('scripts/comments.lock'),
}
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


def scope(path):
    return next(prefix for prefix in BASELINES if path.startswith(prefix))


def load(prefix):
    groups = json.loads(BASELINES[prefix].read_text())
    misplaced = [path for path in groups if scope(path) != prefix]
    if misplaced:
        raise SystemExit(f'{BASELINES[prefix]}: paths belong in another baseline: {", ".join(misplaced)}')
    return collections.Counter((path, digest) for path, hashes in groups.items() for digest in hashes)


def save(baseline, current):
    groups = collections.defaultdict(list)
    for path, digest in sorted(current.elements()):
        groups[path].append(digest)
    baseline.write_text(json.dumps(groups, separators=(', ', ': ')).replace('], ', '],\n') + '\n')


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--shrink', action='store_true')
    parser.add_argument('--list', action='store_true')
    args = parser.parse_args()
    allowed = {prefix: load(prefix) for prefix in BASELINES}
    current = {prefix: collections.Counter() for prefix in BASELINES}
    for path, number, value in inventory():
        prefix = scope(path)
        key = path, hashlib.sha256(value.encode()).hexdigest()[:20]
        current[prefix][key] += 1
        if args.list or current[prefix][key] > allowed[prefix][key]:
            print(f'{path}:{number}: {value}')
    if any(current[prefix] - allowed[prefix] for prefix in BASELINES):
        raise SystemExit('New comments: remove prose or record the decision in docs/adr/.')
    retired = [prefix for prefix in BASELINES if allowed[prefix] - current[prefix]]
    if retired and not args.shrink:
        raise SystemExit('Retire removed comments: python3 scripts/check_comments.py --shrink')
    for prefix in retired:
        save(BASELINES[prefix], current[prefix])


if __name__ == '__main__':
    main()
