#!/usr/bin/env python3
"""Exercise migrate-files against a CLI from before assistant files (spec 0070)."""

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
    cli(old, 'remember', 'scout', 'Use **Fish**')
    cli(old, 'remember', '--responsibility', rid, 'scout', 'Run tests')
    forgotten = identifier(cli(old, 'remember', 'scout', 'Do not restore this'), 'memory')
    cli(old, 'forget', forgotten)
    originals = {p: p.read_bytes() for p in vault.rglob('*.md')}
    require(len(originals) == 2, 'the old binary did not write two notes')
    del env['CALLOSUM_MEMORY_DIR']  # the store remembers its notes directory
    require('migrate-files' in cli(new, 'status', 'scout'), 'status does not name the migration')
    memory = root / 'data' / 'assistant-chats' / aid / 'MEMORY.md'
    memory.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    memory.write_text('Unrelated user content', encoding='utf-8')
    cli(new, 'migrate-files', refused=True)
    require(memory.read_text() == 'Unrelated user content', 'overwrote a conflicting file')
    memory.rename(root / 'original.md')
    require(cli(new, 'migrate-files') == 'migrated=1\n', 'unexpected migration count')
    require(memory.read_text() == f'Use **Fish**\n\n## Review the checkout ({root})\n\nRun tests\n', 'memory text differs: ' + memory.read_text())
    memory.write_text('Edited after migration', encoding='utf-8')
    require(cli(new, 'migrate-files') == 'migrated=0\n', 'migration was not idempotent')
    status = cli(new, 'status', 'scout')
    require('Edited after migration' in status and 'Fish' not in status, 'stale memory after reopening')
    require(originals == {p: p.read_bytes() for p in vault.rglob('*.md')}, 'original notes changed')
    print('PASS memory upgrade: conflict, merge, edit, forgotten note, idempotency')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('old', type=Path)
    parser.add_argument('new', type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as tmp:
        check(args.old.resolve(strict=True), args.new.resolve(strict=True), Path(tmp).resolve())
