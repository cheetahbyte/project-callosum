#!/usr/bin/env python3
"""Exercise an explicit Markdown upgrade against an actual pre-0042 CLI."""

import argparse
from pathlib import Path
import re
import subprocess
import tempfile


def require(ok, message):
    if not ok:
        raise SystemExit('FAIL ' + message)


def check(old, new, root):
    vault = root / 'Example Vault' / 'Assistant notes'
    env = {'HOME': str(root), 'CALLOSUM_HOME': str(root / 'data'),
           'CALLOSUM_MEMORY_DIR': str(vault)}

    def cli(binary, *args, refused=False):
        proc = subprocess.run([binary, 'assistant', *args], env=env, cwd=root,
                              stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=15)
        if refused:
            require(proc.returncode != 0 and not proc.stdout, 'expected refusal: ' + args[0])
        else:
            require(proc.returncode == 0, f'{args[0]} exited {proc.returncode}: {proc.stderr[:200]}')
        return proc.stdout

    def identifier(s, key):
        match = re.search(rf'\b{key}=([a-zA-Z0-9_-]+)', s)
        require(match, 'missing ' + key)
        return match[1]

    aid = identifier(cli(old, 'create', 'scout'), 'assistant')
    rid = identifier(cli(old, 'assign', 'scout', 'Review the checkout'), 'responsibility')
    general = identifier(cli(old, 'remember', 'scout', 'Use **Fish**'), 'memory')
    scoped = identifier(cli(old, 'remember', '--responsibility', rid, 'scout', 'Run tests'), 'memory')
    forgotten = identifier(cli(old, 'remember', 'scout', 'Do not restore this'), 'memory')
    cli(old, 'forget', forgotten)
    require(not vault.exists(), 'legacy binary already created a vault')
    require('Use **Fish**' in cli(new, 'status', 'scout'), 'legacy entry unavailable before upgrade')
    note = vault / aid / (general + '.md')
    other = vault / aid / 'responsibilities' / rid / (scoped + '.md')
    note.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    note.write_text('Unrelated user content', encoding='utf-8')
    cli(new, 'migrate-memory', refused=True)
    require(note.read_text() == 'Unrelated user content', 'overwrote a conflicting note')
    note.rename(root / 'original.md')
    require(cli(new, 'migrate-memory') == 'migrated=2\n', 'unexpected migration count')
    for key, path, body in [(general, note, 'Use **Fish**'), (scoped, other, 'Run tests')]:
        require(cli(new, 'memory-path', key) == str(path) + '\n', 'entry ID or scope changed')
        require(path.read_text() == body, 'entry text changed')
    require(not list(vault.rglob(forgotten + '.md')), 'forgotten entry resurrected')
    note.write_text('Edited after migration', encoding='utf-8')
    require(cli(new, 'migrate-memory') == 'migrated=0\n', 'migration was not idempotent')
    status = cli(new, 'status', 'scout')
    require('Edited after migration' in status and 'Use **Fish**' not in status and
            'Do not restore this' not in status, 'stale memory after reopening')
    print('PASS memory upgrade: conflict, scope, edit, tombstone, idempotency')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('old', type=Path)
    parser.add_argument('new', type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as tmp:
        check(args.old.resolve(strict=True), args.new.resolve(strict=True), Path(tmp).resolve())
