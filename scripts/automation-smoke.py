#!/usr/bin/env python3
"""Exercise a real one-shot owner and a second offline client, without Soma."""

import argparse
from datetime import datetime, timedelta, timezone
from pathlib import Path
import re
import subprocess
import tempfile


def smoke(binary, root):
    workspace = root / 'workspace'
    workspace.mkdir()
    env = {'HOME': str(root), 'CALLOSUM_HOME': str(root / 'state'),
           'AUTOMATION_CANARY': 'must-not-inherit'}

    def invoke(*args):
        return subprocess.run([binary, *args], cwd=workspace, env=env, text=True,
                              capture_output=True, timeout=20, stdin=subprocess.DEVNULL)

    due = datetime.now(timezone.utc) + timedelta(seconds=3)
    literal = 'private-argv $(echo expanded) *'
    command = ('automation', 'run', '--request-id', 'offline-check', '--at', due.isoformat(),
               '--start-within', '10s', '--timeout', '5s', '--cwd', str(workspace), '--',
               '/bin/sh', '-c', 'test -z "$AUTOMATION_CANARY" || exit 32; '
               'printf "%s\\n" "$1" >> effects; echo private-output', 'fixture', literal)
    first = invoke(*command)
    run = re.search(r'\brun=([\w-]+)', first.stderr)
    if first.returncode or not run or first.stdout.strip() != 'private-output':
        raise SystemExit(f'FAIL first launch: exit {first.returncode}: {first.stderr}')
    resent = invoke(*command)
    if resent.returncode or f'run={run[1]}' not in resent.stderr or resent.stdout:
        raise SystemExit('FAIL resend did not report the same successful run without output')
    conflict = invoke(*command[:-1], 'different')
    if not conflict.returncode or (workspace / 'effects').read_text() != literal + '\n':
        raise SystemExit('FAIL changed request accepted or unexpected command effects')
    history = invoke('history', run[1])
    report = history.stdout + history.stderr
    if history.returncode or run[1] not in report or literal in report or 'private-output' in report:
        raise SystemExit('FAIL missing offline run history or exposed command payload')
    print('PASS one-shot command, resend, conflict and offline history')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('binary', type=Path)
    with tempfile.TemporaryDirectory() as tmp:
        smoke(parser.parse_args().binary.resolve(strict=True), Path(tmp).resolve())
