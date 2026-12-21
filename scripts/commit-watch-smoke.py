#!/usr/bin/env python3
"""Prove commit watching and offline decision discovery with a built CLI."""

import argparse
import json
import os
from pathlib import Path
import runpy
import signal
import subprocess
import tempfile
from threading import Event, Thread

fixture = runpy.run_path(str(Path(__file__).with_name('daily-smoke.py')))
Checkout, SomaServer, SomaHandler, Background = (
    fixture[name] for name in ('Checkout', 'SomaServer', 'SomaHandler', 'Background'))
identifier, require, text = (fixture[name] for name in ('identifier', 'require', 'text'))

OBJECTIVE = 'Investigate the fixture changes.'
FIELDS = {'finding': 'The answer changed.', 'evidence': 'The committed fixture differs.',
          'recommendation': 'Review the answer.', 'alternative': 'Leave it as is.'}
ANSWER = '\n'.join(f'{key.title()}: {value}' for key, value in FIELDS.items())


def prove(binary, root, server):
    repo = Checkout(binary, root, server)
    assistant = identifier(repo.cli('assistant', 'create', 'Scout').stdout, 'assistant')
    responsibility = identifier(repo.cli('assistant', 'assign', 'Scout', OBJECTIVE).stdout, 'responsibility')
    baseline = repo.git('rev-parse', 'HEAD').strip()
    seen, committed = Event(), Event()
    revision = []

    def turn():
        request = yield
        prompt = text(request['messages'][-1])
        require(request['messages'][-1]['role'] == 'user' and OBJECTIVE in prompt,
                'investigation lost its objective')
        require(committed.wait(8) and revision[0] in prompt, 'investigation did not receive the new commit hash')
        seen.set()
        yield ANSWER

    script = turn()
    next(script)
    server.reset(script)
    owner = Background(repo, ('assistant', 'on-commit', '--timeout', '8s', responsibility), repo.env | repo.soma)
    try:
        line = owner.await_line('status=watching')
        require(identifier(line, 'head') == baseline, f'wrong watcher baseline: {line}')
        require(not seen.wait(1) and server.requests == 0, 'baseline triggered an investigation')
        (repo.path / 'src/answer.txt').write_text('changed\n', encoding='utf-8')
        repo.git('add', '--', 'src/answer.txt')
        repo.git('-c', 'user.name=Smoke Fixture', '-c', 'user.email=fixture@example.invalid',
                 'commit', '-qm', 'Change fixture')
        revision.append(repo.git('rev-parse', 'HEAD').strip())
        committed.set()
        require(revision[0] != baseline, 'fixture commit did not change HEAD')
        completed = owner.await_line('status=settled')
        require('outcome=completed' in completed, f'investigation did not complete: {completed}')
        run = identifier(completed, 'run')
        require(run != 'none' and responsibility in completed, f'missing work attribution: {completed}')
        require(seen.is_set() and server.script is None and server.requests == 1,
                f'expected one investigation, got {server.requests} requests')
        # Allow another polling interval with unchanged HEAD before stopping the owner.
        Event().wait(3)
        require(server.requests == 1 and server.issue is None, 'unchanged HEAD triggered duplicate work')
        owner.proc.send_signal(signal.SIGINT)
        owner.proc.wait(timeout=10)
        _, stderr, code = owner.finish()
        require(code == 0, f'watcher exited {code}: {stderr}')
    finally:
        if owner.proc.poll() is None:
            owner.finish(signal.SIGKILL)

    def read(*args):
        # Keep the counter intact and deliberately omit provider configuration.
        proc = repo.spawn([binary, 'read', *args], repo.env)
        require(proc.returncode == 0, f"read {' '.join(args)} failed: {proc.stderr}")
        return json.loads(proc.stdout)

    inbox = read('inbox')
    require(inbox['version'] == 1 and len(inbox['items']) == 1, f'unexpected inbox: {inbox}')
    item = inbox['items'][0]
    require(item['assistant_id'] == assistant and item['responsibility_id'] == responsibility
            and item['run_id'] == run and item['outcome'] == 'completed' and item['live'] is False,
            f'wrong inbox attribution: {item}')
    decision = read('decision', run)
    require(decision == {'version': 1, 'run_id': run, 'conversation_id': item['conversation_id'],
                         'available': True, **FIELDS}, f'wrong decision: {decision}')
    require(read('inbox') == inbox and server.requests == 1 and server.issue is None,
            'offline reads contacted the model or changed the inbox')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('binary', type=Path, help='path to a trusted built Callosum CLI')
    binary = parser.parse_args().binary.resolve()
    if not binary.is_file() or not os.access(binary, os.X_OK):
        parser.error(f'not an executable file: {binary}')
    try:
        with tempfile.TemporaryDirectory(prefix='callosum-watch-') as temp, \
                SomaServer(('127.0.0.1', 0), SomaHandler) as server:
            server.reset()
            thread = Thread(target=server.serve_forever, kwargs={'poll_interval': 0.05})
            thread.start()
            try:
                prove(binary, Path(temp).resolve(), server)
            finally:
                server.shutdown()
                thread.join()
    except (ValueError, KeyError, TypeError, IndexError, OSError, subprocess.TimeoutExpired) as exc:
        print(f'FAIL commit-watch: {exc}')
        return 1
    print('PASS commit-watch')
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
