#!/usr/bin/env python3
"""Prove a recurring owner skips downtime and still runs a future check."""

import argparse
import importlib.util
import os
from datetime import datetime, timedelta, timezone
from pathlib import Path
import signal
import subprocess
import tempfile
from threading import Thread
import time

spec = importlib.util.spec_from_file_location('daily_smoke', Path(__file__).with_name('daily-smoke.py'))
daily = importlib.util.module_from_spec(spec)
spec.loader.exec_module(daily)
Checkout, SomaHandler, SomaServer = daily.Checkout, daily.SomaHandler, daily.SomaServer
identifier, require, text = daily.identifier, daily.require, daily.text


def wait_until(predicate, timeout, message):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return
        time.sleep(0.05)
    raise ValueError(message)


def smoke(repo):
    server = repo.server
    repo.cli('assistant', 'create', 'Scout')
    rid = identifier(repo.cli('assistant', 'assign', 'Scout', 'Investigate the fixture').stdout,
                     'responsibility')
    repo.cli('assistant', 'repeat', '--every', '8s', '--timeout', '6s', rid)

    def turn(answer):
        def script():
            request = yield
            require('Investigate the fixture' in text(request['messages'][-1]), 'wrong responsibility')
            yield answer
        script = script()
        next(script)
        server.reset(script)

    def next_due():
        proc = repo.spawn([repo.binary, 'assistant', 'repeats'], repo.env)
        require(proc.returncode == 0, f'repeats failed: {proc.stderr}')
        output = proc.stdout
        fields = dict(part.split('=', 1) for part in output.split())
        require(fields.get('responsibility') == rid, f'missing schedule: {output}')
        return datetime.fromisoformat(fields['next'].replace('Z', '+00:00'))

    def start(log):
        return subprocess.Popen([repo.binary, 'assistant', 'serve'], cwd=repo.path,
                                env=repo.env | repo.soma, stdin=subprocess.DEVNULL,
                                stdout=subprocess.DEVNULL, stderr=log)

    def stop(owner):
        if owner.poll() is None:
            owner.send_signal(signal.SIGTERM)
        try:
            code = owner.wait(timeout=10)
        except subprocess.TimeoutExpired:
            owner.kill()
            owner.wait(timeout=5)
            raise ValueError('owner did not stop in time')
        require(code == 0, f'owner exited {code}')

    owners = []
    with tempfile.TemporaryFile(mode='w+') as log:
        try:
            turn('first fixture report')
            owner = start(log)
            owners.append(owner)
            wait_until(lambda: server.script is None or server.issue is not None or owner.poll() is not None,
                       15, 'first check never reached provider')
            if server.issue:
                raise server.issue
            wait_until(lambda: 'status=completed' in log_text(log) or owner.poll() is not None,
                       10, 'first check never completed')
            require('status=completed' in log_text(log), f'first owner exited: {log_text(log)}')
            stop(owner)
            due = next_due()
            delay = (due - datetime.now(timezone.utc)).total_seconds()
            require(delay > 1, f'not enough time to stop before next interval: {delay}')
            time.sleep(delay + 1)
            require(server.requests == 1, 'a check ran while owner was stopped')

            turn('future fixture report')
            owner = start(log)
            owners.append(owner)
            wait_until(lambda: 'status=skipped' in log_text(log) or owner.poll() is not None,
                       4, 'restarted owner did not skip the missed interval')
            require('status=skipped' in log_text(log), f'restarted owner exited: {log_text(log)}')
            # Observe the entire quiet interval up to shortly before the next slot.
            quiet = (due + timedelta(seconds=8) - datetime.now(timezone.utc)).total_seconds() - 0.5
            require(quiet > 0, 'not enough time to observe the quiet interval')
            time.sleep(quiet)
            require(owner.poll() is None, f'restarted owner exited: {log_text(log)}')
            require(server.requests == 0 and server.issue is None, 'restart replayed the missed interval')
            wait_until(lambda: server.script is None or server.issue is not None or owner.poll() is not None,
                       12, 'next future interval never reached provider')
            if server.issue:
                raise server.issue
            wait_until(lambda: log_text(log).count('status=completed') == 2 or owner.poll() is not None,
                       10, 'future check never completed')
            require(log_text(log).count('status=completed') == 2, f'future check failed: {log_text(log)}')
            stop(owner)
            require(server.requests == 1, f'expected one future request, got {server.requests}')
            detail = repo.cli('assistant', 'status', 'Scout').stdout
            work = [line for line in detail.splitlines() if line.startswith('work ')]
            require(len(work) == 2 and all('outcome=completed' in line and f'responsibility={rid}' in line
                                           for line in work), f'expected two attributed results: {detail}')
            runs = {identifier(line, 'run') for line in work}
            require(len(runs) == 2 and 'none' not in runs, f'results did not link distinct runs: {detail}')
            print('PASS stopped owner skips missed interval and runs next future interval')
        finally:
            for owner in owners:
                if owner.poll() is None:
                    owner.kill()
                    owner.wait(timeout=5)


def log_text(log):
    return os.pread(log.fileno(), 1024 * 1024, 0).decode('utf-8', errors='replace')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('binary', type=Path, help='path to a trusted built Callosum CLI')
    binary = parser.parse_args().binary.resolve(strict=True)
    with tempfile.TemporaryDirectory(prefix='callosum-restart-') as temp, \
            SomaServer(('127.0.0.1', 0), SomaHandler) as server:
        server.reset()
        thread = Thread(target=server.serve_forever, kwargs={'poll_interval': 0.05})
        thread.start()
        try:
            smoke(Checkout(binary, Path(temp).resolve(), server))
        finally:
            server.shutdown()
            thread.join()


if __name__ == '__main__':
    main()
