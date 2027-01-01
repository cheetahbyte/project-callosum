#!/usr/bin/env python3
"""Run the real Axon CLI against a disposable localhost Soma restart fixture.

    python3 scripts/soma-restart-preview.py [--manual]

By default, submit another demo prompt after the CLI has been idle for a bit.
With --manual, type a prompt to trigger the outage yourself. Use /quit to exit.
"""

import argparse
import errno
import fcntl
import json
import os
import pty
import select
import signal
import subprocess
import sys
import tempfile
import termios
import threading
import time
import tty
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path


class SomaFixture(ThreadingHTTPServer):
    probes_left = None  # None: next prompt triggers a restart. 0: ready again.
    next_prompt = None
    wake_prompt = None

    def schedule_prompt(self, delay):
        self.next_prompt = time.monotonic() + delay
        if self.wake_prompt is not None:
            self.wake_prompt()


class SomaHandler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        print(fmt % args, file=self.server.log, flush=True)

    def reply(self, body=None, code=200, protocol=True):
        self.send_response(code)
        if protocol:
            self.send_header('Soma-Protocol', '2')
        self.send_header('Content-Type', 'application/json')
        self.end_headers()
        if body is not None:
            self.wfile.write(json.dumps(body).encode())

    def do_GET(self):
        path = self.path.partition('?')[0]
        if path == '/v1/upstreams':
            self.reply({'upstreams': ['demo']})
        elif path == '/v1/info':
            self.server.schedule_prompt(8)
            self.reply({'models': [{'id': 'local', 'contextWindow': 100000}]})
        elif path == '/v1/whoami':
            if self.server.probes_left:
                self.server.probes_left -= 1
                self.reply(code=502, protocol=False)
            else:
                self.reply()
        else:
            self.reply(code=404)

    def do_POST(self):
        self.rfile.read(int(self.headers['Content-Length']))
        if self.path in ('/v1/endrun', '/v1/abort'):
            self.reply()
        elif self.path != '/v1/stream':
            self.reply(code=404)
        elif self.server.probes_left is None:
            self.server.next_prompt = None
            self.server.probes_left = 5
            self.reply({'provider': False, 'kind': 'draining', 'status': 503,
                        'retryAfterMs': 2000, 'message': 'Soma is restarting'}, 503)
        elif self.server.probes_left:
            self.reply(code=502, protocol=False)
        else:
            self.server.probes_left = None
            self.send_response(200)
            self.send_header('Soma-Protocol', '2')
            self.send_header('Content-Type', 'application/x-ndjson')
            self.end_headers()
            self.stream({'stream': 'demo'})
            parts = ['Soma is back online. ',
                     'This request finished in the same Axon session after the restart.']
            for text in parts:
                time.sleep(0.7)
                self.stream({'delta': {'kind': 'text', 'text': text}})
            self.server.schedule_prompt(12)
            self.stream({'done': True, 'message': {'role': 'assistant', 'stopReason': 'stop',
                         'blocks': [{'type': 'text', 'text': ''.join(parts)}]}})

    def stream(self, line):
        self.wfile.write((json.dumps(line) + '\n').encode())
        self.wfile.flush()


def run_terminal(server, binary, env, cwd, manual):
    # The child has a real controlling terminal. Only the demo pane's input
    # and window size are forwarded; the wrapper never targets another pane.
    pid, master = pty.fork()
    if pid == 0:
        os.chdir(cwd)
        os.execve(binary, [binary], env)

    fd = sys.stdin.fileno()
    old = termios.tcgetattr(fd)

    def resize(*_):
        size = fcntl.ioctl(fd, termios.TIOCGWINSZ, b'\0' * 8)
        fcntl.ioctl(master, termios.TIOCSWINSZ, size)

    def stop(*_):
        raise KeyboardInterrupt

    # The HTTP thread can arm a deadline while select is waiting indefinitely
    # on a quiet terminal. Wake the relay when that deadline changes.
    wake_read, wake_write = os.pipe()
    os.set_blocking(wake_write, False)

    def wake_prompt():
        try:
            os.write(wake_write, b'\0')
        except BlockingIOError:
            pass  # A wake-up is already pending.

    if not manual:
        server.wake_prompt = wake_prompt
    worker = threading.Thread(target=server.serve_forever, daemon=True)
    worker.start()
    try:
        tty.setraw(fd)
        signal.signal(signal.SIGWINCH, resize)
        signal.signal(signal.SIGHUP, stop)
        signal.signal(signal.SIGTERM, stop)
        resize()
        while True:
            due = None if manual else server.next_prompt
            timeout = None if due is None else due - time.monotonic()
            if timeout is not None and timeout <= 0:
                if due == server.next_prompt:
                    server.next_prompt = None
                    os.write(master, b'Can you continue after Soma comes back?\r')
                continue
            ready, _, _ = select.select([fd, master, wake_read], [], [], timeout)
            if wake_read in ready:
                os.read(wake_read, 4096)
            if fd in ready:
                data = os.read(fd, 65536)
                if not data:
                    break
                os.write(master, data)
            if master in ready:
                try:
                    data = os.read(master, 65536)
                except OSError as err:
                    if err.errno != errno.EIO:
                        raise
                    break
                if not data:
                    break
                sys.stdout.buffer.write(data)
                sys.stdout.buffer.flush()
    except KeyboardInterrupt:
        pass
    finally:
        signal.signal(signal.SIGWINCH, signal.SIG_IGN)
        termios.tcsetattr(fd, termios.TCSADRAIN, old)
        os.close(master)
        _, status = os.waitpid(pid, 0)
        server.shutdown()
        server.wake_prompt = None
        os.close(wake_write)
        os.close(wake_read)
    return os.waitstatus_to_exitcode(status)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--manual', action='store_true', help='disable automatic prompts')
    args = parser.parse_args()
    if not sys.stdin.isatty() or not sys.stdout.isatty():
        parser.error('run the demo in a terminal')

    repo = Path(__file__).resolve().parents[1]
    scratch = repo / 'dist'
    scratch.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='soma-demo-', dir=scratch) as root:
        root = Path(root)
        binary = root / 'axon'
        subprocess.run(['go', 'build', '-o', binary, './cmd/axon'], cwd=repo, check=True,
                       env={**os.environ, 'GOPROXY': 'off', 'GOTOOLCHAIN': 'local'})
        config, home, cwd = (root / name for name in ('config', 'home', 'workspace'))
        for path in (config, home, cwd):
            path.mkdir()
        env = {key: os.environ[key] for key in ('PATH', 'TERM', 'COLORTERM', 'LANG')
               if key in os.environ}
        env.update(HOME=str(home), AXON_HOME=str(config))
        with SomaFixture(('127.0.0.1', 0), SomaHandler) as server, (root / 'http.log').open('w') as log:
            server.log = log
            (config / 'connection.json').write_text(json.dumps({
                'url': f'http://127.0.0.1:{server.server_port}',
                'token': 'local-demo', 'defaultModel': 'demo/local',
            }))
            (config / 'settings.json').write_text('{"header":false}')
            return run_terminal(server, binary, env, cwd, args.manual)


if __name__ == '__main__':
    sys.exit(main())
