#!/usr/bin/env python3
"""Drive a trusted Callosum binary through a real controlling PTY, offline.

Run from a writable directory: python3 scripts/pty-dogfood-smoke.py /path/to/callosum
Requires macOS/Linux, Python 3.9+, Git and ps. Uses private temporary state and
fixed synthetic data over loopback, not an OS sandbox. PASS/FAIL checks the
scripted workflow; WARN reports timing or usability observations. This does
not cover long-running jobs, live inference, or a full day of Axon parity.
"""

import argparse
import errno
import fcntl
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import pty
import re
import select
import signal
import statistics
import struct
import subprocess
import sys
import tempfile
import termios
from threading import Event, Lock, Thread
import time

WAIT = 6
IDLE_SECONDS = 2
STARTS = 5
# Local smoke expectations, not release budgets or a comparison with --help.
STARTUP_MS = 250
IDLE_CPU_PERCENT = 1
TOKEN = "pty-fixture-token"
REPAIR = "Fix answer.txt and retest. Never change check.sh."
PRIMARY = "Decide whether to change the fixture."
QUESTION = "What is the current objective?"
STEER = "Leave the fixture unchanged."
INTERRUPT = "Start a response that I can interrupt."
CONTINUE = "What constraint should you still follow?"
REPAIRED = "Fixture repaired and checked."
PARTIAL = "This partial answer must survive."
CHECK = b'read -r answer < answer.txt && [ "$answer" = fixed ]\n'
PROMPT = rb"(?:new|[\w-]{6}) > \r"
RUN = rb"([\w-]+)\r\n"
# Finished tool lines are permanent (unlike the editable status redraw) and
# start with a "· " marker that sets them apart from answer text.
TOOL_LINE = rb"(?:^|\r\n|\x1b\[J)\xc2\xb7 (tool %s [^\r\n]+)\r\n"


def require(ok, message):
    if not ok:
        raise ValueError(message)


class Terminal:
    def __init__(self, binary, workspace, env):
        # Fork only with no server threads running. The child execs directly
        # so the first-prompt timing doesn't include a shell or Python wrapper.
        self.master, self.slave = pty.openpty()
        self.pid = self.status = None
        self.output = bytearray()
        self.cursor = 0
        self.eof = False
        try:
            # Darwin revokes slave ioctls when the controlling session exits.
            self.settings_fd = self.master if sys.platform == "darwin" else self.slave
            self.saved = termios.tcgetattr(self.settings_fd)
            fcntl.ioctl(self.slave, termios.TIOCSWINSZ, struct.pack("HHHH", 30, 120, 0, 0))
            self.started = time.monotonic()
            self.pid = os.fork()
        except BaseException:
            os.close(self.master)
            os.close(self.slave)
            raise
        if self.pid == 0:
            try:
                os.setsid()
                fcntl.ioctl(self.slave, termios.TIOCSCTTY, 0)
                for fd in (0, 1, 2):
                    os.dup2(self.slave, fd)
                os.close(self.master)
                os.close(self.slave)
                os.chdir(workspace)
                os.execve(binary, [str(binary)], env)
            except BaseException as exc:
                try:
                    os.write(2, f"PTY exec: {exc}\n".encode())
                finally:
                    os._exit(127)

    def __enter__(self):
        return self

    def __exit__(self, *_):
        try:
            self.reap()
            if self.pid is not None:
                try:
                    os.killpg(self.pid, signal.SIGKILL)
                except (ProcessLookupError, PermissionError):
                    # The child may not yet have called setsid or just exited.
                    try:
                        os.kill(self.pid, signal.SIGKILL)
                    except ProcessLookupError:
                        pass
                os.waitpid(self.pid, 0)
        finally:
            os.close(self.master)
            os.close(self.slave)

    def read(self, timeout):
        if not self.eof and select.select([self.master], [], [], max(timeout, 0))[0]:
            try:
                chunk = os.read(self.master, 16384)
            except OSError as exc:
                if exc.errno != errno.EIO:  # Linux can report hangup as EIO.
                    raise
                chunk = b""
            if not chunk:
                self.eof = True
                return False
            self.output.extend(chunk)
            require(len(self.output) <= 1024 * 1024, "excessive PTY output")
            return True
        return False

    def expect(self, pattern):
        deadline = time.monotonic() + WAIT
        regex = re.compile(pattern)
        while time.monotonic() < deadline:
            match = regex.search(self.output, self.cursor)
            if match:
                self.cursor = match.end()
                return match.groups()
            if not self.read(min(0.1, deadline - time.monotonic())):
                self.reap()
                require(self.pid is not None, f"process exited before {pattern!r} (status {self.status})")
        raise ValueError(f"timed out waiting for {pattern!r}")

    def send(self, keys):
        data = keys.encode()
        require(os.write(self.master, data) == len(data), "short PTY write")

    def reap(self):
        if self.pid is not None:
            pid, status = os.waitpid(self.pid, os.WNOHANG)
            if pid:
                self.status, self.pid = status, None

    def quit(self, keys):
        self.send(keys)
        deadline = time.monotonic() + WAIT
        while self.pid is not None and time.monotonic() < deadline:
            if self.eof:
                time.sleep(0.01)
            else:
                self.read(0.05)
            self.reap()
        require(self.pid is None and self.status == 0, "terminal did not quit with status 0")
        require(termios.tcgetattr(self.settings_fd) == self.saved, "terminal settings not restored")


def message_text(message):
    return "".join(block.get("text", "") for block in message["blocks"])


def tool(name, call, **args):
    return {"type": "tool_call", "name": name, "callId": call, "args": args}


def result(messages, call):
    matches = [m for m in messages if m.get("callId") == call]
    require(len(matches) == 1 and not matches[0].get("isError"), f"unsuccessful {call} tool result")
    return json.loads(message_text(matches[0]))


class Fixture(ThreadingHTTPServer):
    # Join request threads at shutdown; their socket reads and gates are bounded.
    daemon_threads = False

    def __init__(self):
        super().__init__(("127.0.0.1", 0), Handler)
        self.lock = Lock()
        self.release, self.abort = Event(), Event()
        self.streams, self.aborts, self.errors = 0, 0, []
        self.context_bytes = None

    def start(self):
        self.thread = Thread(target=self.serve_forever, kwargs={"poll_interval": 0.05})
        self.thread.start()

    def stop(self):
        self.shutdown()
        self.thread.join()
        self._threads.join()  # Drain ThreadingMixIn handlers without closing the listener.

    def check(self, streams, aborts=0):
        with self.lock:
            require(not self.errors, "; ".join(self.errors))
            require((self.streams, self.aborts) == (streams, aborts),
                    f"expected {streams} streams/{aborts} aborts, got {self.streams}/{self.aborts}")

    def environment(self, root):
        home = root / "home"
        home.mkdir()
        url = f"http://127.0.0.1:{self.server_port}"
        return {
            "HOME": str(home), "CALLOSUM_HOME": str(home / "callosum"), "TMPDIR": str(root),
            "XDG_CONFIG_HOME": str(home / "config"), "XDG_DATA_HOME": str(home / "data"),
            "XDG_CACHE_HOME": str(home / "cache"), "PATH": "/usr/bin:/bin",
            "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull,
            "TERM": "xterm-256color", "NO_COLOR": "1", "LC_ALL": "C",
            "SOMA_URL": url, "SOMA_TOKEN": TOKEN, "SOMA_UPSTREAM": "fixture", "SOMA_MODEL": "fixture-model",
            "HTTP_PROXY": url, "HTTPS_PROXY": url, "NO_PROXY": "127.0.0.1",
        }


class Handler(BaseHTTPRequestHandler):
    timeout = WAIT

    def log_message(self, *_):
        pass

    def line(self, **fields):
        self.wfile.write((json.dumps(fields) + "\n").encode())
        self.wfile.flush()

    def answer(self, text):
        self.done([{"type": "text", "text": text}], "stop")

    def done(self, blocks, reason="tool_calls", **extra):
        self.line(done=True, message={"role": "assistant", "blocks": blocks, "stopReason": reason}, **extra)

    def do_POST(self):
        fixture = self.server
        try:
            size = int(self.headers["Content-Length"])
            require(0 < size <= 1024 * 1024, "invalid request size")
            require(self.headers.get("Authorization") == "Bearer " + TOKEN, "wrong fixture credential")
            body = json.loads(self.rfile.read(size))
            if self.path == "/v1/abort":
                with fixture.lock:
                    require(fixture.streams == 8 and fixture.aborts == 0, "unexpected abort")
                    fixture.aborts += 1
                self.send_response(204)
                self.send_header("Soma-Protocol", "2")
                self.end_headers()
                fixture.abort.set()
                return
            require(self.path == "/v1/stream" and body["upstream"] == "fixture", "wrong fixture endpoint")
            request = body["request"]
            require(request["model"] == "fixture-model", "wrong fixture model")
            with fixture.lock:
                n = fixture.streams
                fixture.streams += 1
            self.send_response(200)
            self.send_header("Soma-Protocol", "2")
            self.send_header("Content-Type", "application/x-ndjson")
            self.end_headers()
            self.line(stream=f"pty-fixture-{n}")
            self.reply(n, request)
        except (ValueError, KeyError, TypeError, IndexError, OSError) as exc:
            with fixture.lock:
                fixture.errors.append(f"provider fixture: {exc}")

    def reply(self, n, request):
        msgs = request["messages"]
        texts = [message_text(m) for m in msgs]
        context = "\n".join(texts)
        tools = {t["name"] for t in request.get("tools") or []}
        check = "/bin/sh ./check.sh"
        fix = "answer.txt"
        if n == 0:
            require(texts[-1] == REPAIR and {"read", "edit", "shell"} <= tools,
                    "plain terminal turn did not get coding tools or prompt")
            self.done([tool("shell", "before", command=check), tool("read", "read", path=fix)])
        elif n == 1:
            require(result(msgs, "before")["exit_code"] == 1, "the first check did not fail")
            read = result(msgs, "read")
            require(read["content"] == "broken\n", "read did not return the broken fixture")
            self.done([tool("edit", "fix", path=fix, revision=read["revision"], old="broken", new="fixed")])
        elif n == 2:
            require(result(msgs, "fix")["path"] == fix, "wrong edited path")
            self.done([tool("shell", "after", command=check)])
        elif n == 3:
            require(result(msgs, "after")["exit_code"] == 0, "the retest did not pass")
            self.answer(REPAIRED)
        elif n == 4:
            require(texts[-1] == PRIMARY and REPAIRED in context, "in-session continuation lost the repair")
            self.line(delta={"kind": "text", "text": "Waiting on the fixture."})
            require(self.server.release.wait(WAIT), "driver didn't release the steered reply")
            self.done([tool("write", "stale", path="stale.txt", content="must not be written\n")])
        elif n == 5:
            require(not tools and f"objective: {PRIMARY}" in context and texts[-1].endswith(QUESTION),
                    "busy question wasn't contextual and text-only")
            self.answer("Separate fixture answer.")
        elif n == 6:
            require(STEER in context and QUESTION not in context and "Separate fixture answer." not in context,
                    "steering lost the correction or mixed the side question into the primary turn")
            stale = [m for m in msgs if m.get("callId") == "stale"]
            require(len(stale) == 1 and stale[0].get("isError") and "not started" in message_text(stale[0]),
                    "superseded tool was not reported as skipped")
            self.answer("No further changes.")
        elif n == 7:
            require(texts[-1] == INTERRUPT, "unexpected cancellation prompt")
            self.line(delta={"kind": "text", "text": PARTIAL})
            require(self.server.abort.wait(WAIT), "Ctrl-C didn't abort the held stream")
            try:
                self.done([{"type": "text", "text": PARTIAL}], "aborted",
                          error={"kind": "other", "message": "context canceled"})
            except (BrokenPipeError, ConnectionResetError):
                pass  # The client may close the stream before the abort reply.
        elif n == 8:
            require(texts[-1] == CONTINUE and all(text in context for text in (REPAIR, REPAIRED, INTERRUPT, PARTIAL)),
                    "reopened conversation lost the constraint, repair, or cancelled exchange")
            require("edit" in tools and not any(m.get("callId") for m in msgs),
                    "reopen lost coding tools or replayed old calls/results")
            self.server.context_bytes = len(json.dumps(msgs, ensure_ascii=False, separators=(",", ":")).encode())
            self.answer("Keep check.sh unchanged.")
        else:
            raise ValueError(f"unexpected model stream {n + 1}")


def process_usage(pid):
    line = subprocess.check_output(["/bin/ps", "-p", str(pid), "-o", "time=,rss="],
                                   env={"LC_ALL": "C"}, text=True, timeout=WAIT)
    cpu, rss = line.split()
    if sys.platform == "linux":
        # Linux ps time is rounded to seconds; use user+system ticks instead.
        fields = Path(f"/proc/{pid}/stat").read_text().rsplit(")", 1)[1].split()
        seconds = (int(fields[11]) + int(fields[12])) / os.sysconf("SC_CLK_TCK")
    else:
        seconds = 0.0
        for field in cpu.split(":"):
            seconds = seconds * 60 + float(field)
    return seconds, int(rss)


def benchmark(binary, workspace, root):
    starts = []
    for i in range(STARTS):
        trial = root / f"startup-{i}"
        trial.mkdir()
        with Fixture() as fixture, Terminal(binary, workspace, fixture.environment(trial)) as term:
            fixture.start()
            try:
                term.expect(rb"callosum .* /help lists commands\r\n")
                term.expect(PROMPT)
                starts.append((time.monotonic() - term.started) * 1000)
                if i == STARTS - 1:
                    cpu0, _ = process_usage(term.pid)
                    start = time.monotonic()
                    require(not term.read(IDLE_SECONDS), "idle terminal produced output without input")
                    cpu1, rss = process_usage(term.pid)
                    cpu = (cpu1 - cpu0) / (time.monotonic() - start) * 100
                term.quit("\x04")
            finally:
                fixture.stop()
            fixture.check(0)
    median = statistics.median(starts)
    print(f"{'PASS' if median <= STARTUP_MS else 'WARN'} startup: fresh homes, {STARTS} launches; "
          f"first {starts[0]:.1f}, median {median:.1f}, max {max(starts):.1f} ms to prompt "
          f"(local median expectation <= {STARTUP_MS} ms)")
    print(f"{'PASS' if cpu <= IDLE_CPU_PERCENT else 'WARN'} idle: {IDLE_SECONDS} s without input/model; "
          f"{cpu:.2f}% of one core, {rss / 1024:.1f} MiB RSS (local CPU expectation <= {IDLE_CPU_PERCENT}%)")


def workflow(binary, workspace, fixture, env):
    with Terminal(binary, workspace, env) as term:
        fixture.start()
        try:
            term.expect(PROMPT)
            term.send(REPAIR + "\r")
            before, = term.expect(TOOL_LINE % b"shell")
            term.expect(TOOL_LINE % b"edit")
            after, = term.expect(TOOL_LINE % b"shell")
            term.expect(re.escape(REPAIRED.encode()))
            term.expect(rb"completed .* run " + RUN)
            term.expect(PROMPT)
            fixture.check(4)
            require((workspace / "answer.txt").read_bytes() == b"fixed\n", "repair did not persist")
            require((before, after) == (b"tool shell exit 1", b"tool shell exit 0"),
                    f"tool lines do not show the check's exit status: {before!r}, {after!r}")
            print("PASS edit/retest: failing check (exit 1), revision-checked edit, passing check (exit 0)")

            term.send(PRIMARY + "\r")
            term.expect(rb"Waiting on the fixture\.\r\nworking ")
            term.send(QUESTION + "\r")
            term.expect(rb"answer to the question")
            term.expect(rb"Separate fixture answer\.")
            term.expect(rb"question completed")
            term.send("/steer " + STEER + "\r")
            conversation, = term.expect(rb"steering=[\w-]+ run=[\w-]+ conversation=([\w-]+) state=pending")
            fixture.check(6)
            fixture.release.set()
            term.expect(rb"tool=write not started")
            term.expect(rb"No further changes\.")
            term.expect(rb"completed .* run " + RUN)
            term.expect(PROMPT)
            fixture.check(7)
            require(not (workspace / "stale.txt").exists(), "steering failed to suppress a stale write")
            print("PASS busy question/steer: separate answer and stale write suppressed")

            term.send(INTERRUPT + "\r")
            term.expect(re.escape(PARTIAL.encode()) + rb"\r\nworking ")
            term.send("\x03")
            term.expect(rb"interrupting")
            cancelled, = term.expect(rb"cancelled .* run " + RUN)
            term.expect(PROMPT)
            fixture.check(8, 1)
            term.send("/resume\r")
            term.expect(rb"\r\n" + re.escape(conversation) + rb"\t[^\r\n]+\tcancelled\r\n")
            term.expect(PROMPT)
            term.quit("/quit\r")
            print("PASS interrupt: Ctrl-C cancelled a held stream and returned to the prompt")
        except (ValueError, OSError, termios.error) as exc:
            raise ValueError(f"{exc}; fixture errors: {fixture.errors}\nPTY tail: {bytes(term.output[-1800:])!r}") from exc
        finally:
            fixture.release.set()
            fixture.abort.set()
            fixture.stop()

    with Terminal(binary, workspace, env) as term:
        fixture.start()
        try:
            term.expect(PROMPT)
            term.send("/resume " + conversation.decode() + "\r")
            term.expect(re.escape(REPAIRED.encode()))
            term.expect(re.escape(PARTIAL.encode()))
            term.expect(rb"continuing conversation " + re.escape(conversation))
            term.expect(PROMPT)
            term.send("/history " + cancelled.decode() + "\r")
            term.expect(rb"cancelled")
            term.expect(PROMPT)
            fixture.check(8, 1)
            term.send(CONTINUE + "\r")
            term.expect(rb"Keep check.sh unchanged\.")
            term.expect(rb"completed .* run " + RUN)
            term.expect(PROMPT)
            term.quit("\x04")
        except (ValueError, OSError, termios.error) as exc:
            raise ValueError(f"{exc}; fixture errors: {fixture.errors}\nPTY tail: {bytes(term.output[-1800:])!r}") from exc
        finally:
            fixture.stop()
    fixture.check(9, 1)
    require({p.name: p.read_bytes() for p in workspace.iterdir() if p.name != ".git"} == {"answer.txt": b"fixed\n", "check.sh": CHECK},
            "unexpected workspace effect after reopening")
    print(f"PASS cross-process /resume: offline transcript and cancellation history, no replay; "
          f"continuation message JSON {fixture.context_bytes} bytes (not tokens)")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="path to a trusted, built Callosum executable")
    args = parser.parse_args()
    binary = args.binary.resolve()
    if not binary.is_file() or not os.access(binary, os.X_OK):
        parser.error(f"not an executable file: {binary}")
    try:
        with tempfile.TemporaryDirectory(prefix=".callosum-pty-", dir=Path.cwd()) as temp:
            root = Path(temp)
            workspace = root / "workspace"
            workspace.mkdir()
            (workspace / "answer.txt").write_bytes(b"broken\n")
            (workspace / "check.sh").write_bytes(CHECK)
            with Fixture() as fixture:
                env = fixture.environment(root)
                subprocess.run(["/usr/bin/git", "init", "-q", "--template="], cwd=workspace,
                               env=env, stdin=subprocess.DEVNULL, check=True, timeout=WAIT)
                benchmark(binary, workspace, root)
                workflow(binary, workspace, fixture, env)
    except (ValueError, OSError, termios.error, subprocess.SubprocessError) as exc:
        print(f"FAIL: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
