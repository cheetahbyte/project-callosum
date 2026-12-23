#!/usr/bin/env python3
"""Drive the desktop app model against a real host and bridge, headlessly.

Serves a durable host (`callosum host serve`) in a temporary checkout with a
loopback Soma v2 provider whose requests wait for gate files, then runs the
gated HostedEndToEndTests suite of apps/desktop-old. It starts a conversation
through the host, stops following as a quitting app does, checks that a
resent start is a duplicate, finds and follows the run from a new app
session, continues the conversation, and stops a third run explicitly. No
window opens and no real model is contacted.
"""

import argparse
import json
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import tempfile
from threading import Lock, Thread
import time

TOKEN = "desktop-hosted-e2e-token"
START = "Start the hosted conversation.\n-it must stay the prompt"
START_ANSWER = "Hosted start answered."
CONTINUE = "Continue it in the host."
CONTINUE_ANSWER = "Hosted continuation answered."
CANCEL = "Wait until you are stopped."
GATE_TIMEOUT = 120


def require(condition, message):
    if not condition:
        raise AssertionError(message)


def text(message):
    return "".join(b.get("text", "") for b in message["blocks"])


class Soma(ThreadingHTTPServer):
    """Loopback Soma v2: request N answers from plan[N-1] after its gate."""

    daemon_threads = True

    def __init__(self, gates, plan):
        super().__init__(("127.0.0.1", 0), Handler)
        self.lock = Lock()
        self.gates, self.plan, self.count, self.issue = gates, list(plan), 0, None

    def take(self):
        with self.lock:
            self.count += 1
            require(self.count <= len(self.plan), f"unexpected Soma request {self.count}")
            return self.count, self.plan[self.count - 1]


class Handler(BaseHTTPRequestHandler):
    timeout = GATE_TIMEOUT + 10

    def log_message(self, *_):
        pass

    def do_GET(self):
        require(self.headers.get("Authorization") == "Bearer " + TOKEN, "wrong discovery token")
        if self.path == "/v1/upstreams":
            result = {"upstreams": ["alternate"]}
        else:
            require(self.path == "/v1/info?upstream=alternate", "unexpected catalog")
            result = {"models": [{"id": "second-model", "thinking": ["high"]}]}
        self.send_response(200)
        self.send_header("Soma-Protocol", "2")
        self.end_headers()
        self.wfile.write(json.dumps(result).encode())

    def do_POST(self):
        server = self.server
        try:
            require(self.path == "/v1/stream", f"unexpected path {self.path}")
            require(self.headers.get("Authorization") == "Bearer " + TOKEN, "wrong token")
            body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            number, (prompt, answer, gated) = server.take()
            expected = ("fixture", "fixture-model") if number == 1 else ("alternate", "second-model")
            if number == 2:
                require(body["request"].get("thinking") == "high", "missing selected effort")
            require((body["upstream"], body["request"]["model"]) == expected,
                    f"request {number}: expected {expected}")
            last = body["request"]["messages"][-1]
            require(last["role"] == "user" and text(last) == prompt, f"request {number}: prompt {text(last)!r}")
            names = {t["name"] for t in body["request"].get("tools") or []}
            require({"write", "shell"} <= names, f"request {number}: not an agent run: {sorted(names)}")
        except (AssertionError, KeyError, ValueError, TypeError) as exc:
            with server.lock:
                server.issue = server.issue or exc
            self.send_error(400, "fixture rejected request")
            return
        (server.gates / f"arrived-{number}").touch()
        if gated:
            deadline = time.monotonic() + GATE_TIMEOUT
            while not (server.gates / f"release-{number}").exists():
                if time.monotonic() > deadline:
                    return
                time.sleep(0.02)
        try:
            self.send_response(200)
            self.send_header("Soma-Protocol", "2")
            self.send_header("Content-Type", "application/x-ndjson")
            self.end_headers()
            for line in ({"stream": "desktop-hosted-e2e"},
                         {"done": True, "message": {"role": "assistant", "blocks": [{"type": "text", "text": answer}],
                                                    "stopReason": "stop"}}):
                self.wfile.write((json.dumps(line) + "\n").encode())
        except OSError:
            pass  # the host cancelled the request


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("callosum", type=Path)
    parser.add_argument("--keep", action="store_true", help="keep the temporary directory")
    args = parser.parse_args()
    repo = Path(__file__).resolve().parent.parent
    callosum = args.callosum.resolve(strict=True)
    git = shutil.which("git")
    require(git, "git not found")

    # Short: the host's socket path must fit in 103 bytes.
    root = Path(tempfile.mkdtemp(prefix="cdh-", dir="/tmp")).resolve()
    gates, checkout = root / "gates", root / "checkout"
    gates.mkdir()
    checkout.mkdir()
    # The third run waits until the app stops it.
    soma = Soma(gates, [(START, START_ANSWER, True), (CONTINUE, CONTINUE_ANSWER, False), (CANCEL, "too late", True)])
    Thread(target=soma.serve_forever, daemon=True).start()
    host = None
    try:
        git_env = {"PATH": os.defpath, "LANG": "C", "HOME": str(root), "GIT_CONFIG_NOSYSTEM": "1",
                   "GIT_CONFIG_GLOBAL": os.devnull, "GIT_TERMINAL_PROMPT": "0"}
        subprocess.run([git, "init", "-q", "--template=", "-b", "main"], cwd=checkout, env=git_env, check=True)
        env = os.environ | {
            "CALLOSUM_HOME": str(root / "state"), "SOMA_URL": f"http://127.0.0.1:{soma.server_port}",
            "SOMA_TOKEN": TOKEN, "SOMA_UPSTREAM": "fixture", "SOMA_MODEL": "fixture-model", "NO_PROXY": "127.0.0.1",
        }
        for key in ("HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY", "CALLOSUM_EFFORT"):
            env.pop(key, None)

        host = subprocess.Popen([str(callosum), "host", "serve"], cwd=checkout, env=env, stdin=subprocess.DEVNULL,
                                stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, encoding="utf-8", errors="replace")
        serving = host.stderr.readline()
        require(serving.startswith("host serving "), f"host did not start: {serving!r}")
        stderr_lines = []
        Thread(target=lambda: stderr_lines.extend(host.stderr), daemon=True).start()

        prepared = {"callosum": str(callosum), "git": git, "checkout": str(checkout), "gates": str(gates),
                    "start": START, "startAnswer": START_ANSWER, "continue": CONTINUE,
                    "continueAnswer": CONTINUE_ANSWER, "cancel": CANCEL}
        spec = root / "prepared.json"
        spec.write_text(json.dumps(prepared), encoding="utf-8")
        # The app model never needs the provider's credentials: only the host has them.
        test_env = {k: v for k, v in env.items() if not k.startswith("SOMA_")} | {"CALLOSUM_DESKTOP_HOSTED_E2E": str(spec)}
        proc = subprocess.run(["swift", "test", "--filter", "HostedEndToEndTests"], cwd=repo / "apps/desktop-old",
                              env=test_env, stdin=subprocess.DEVNULL, capture_output=True,
                              encoding="utf-8", errors="replace", timeout=900)
        print("\n".join(l for l in proc.stdout.splitlines() if "HostedEndToEnd" in l or "Test run" in l or "error" in l.lower()))
        require(proc.returncode == 0, f"swift test failed:\n{proc.stdout[-6000:]}\n{proc.stderr[-3000:]}")
        require("startDetachReattachContinueAndStopThroughTheHost() passed" in proc.stdout, "hosted end-to-end test did not run")
        require(soma.issue is None, f"provider request: {soma.issue}")
        require(soma.count == 3, f"the host sent {soma.count} model requests, want 3: one per run, none duplicated")

        view = json.loads(subprocess.run([str(callosum), "read", "conversations"], cwd=checkout, env=env,
                                         capture_output=True, encoding="utf-8", check=True).stdout)
        require(len(view["conversations"]) == 1, f"conversations {view['conversations']}")
        conversation = view["conversations"][0]["id"]
        turns = json.loads(subprocess.run([str(callosum), "read", "conversation", conversation], cwd=checkout, env=env,
                                          capture_output=True, encoding="utf-8", check=True).stdout)["turns"]
        require([t["prompt"] for t in turns] == [START, CONTINUE, CANCEL], f"turns {[t['prompt'] for t in turns]}")
        require([t["outcome"] for t in turns] == ["completed", "completed", "cancelled"], f"outcomes {[t['outcome'] for t in turns]}")
        require(host.poll() is None, "the host exited during the test")
        host.send_signal(signal.SIGTERM)
        require(host.wait(timeout=30) == 0, f"host exited {host.returncode}: {''.join(stderr_lines)}")
        print(f"PASS desktop hosted end-to-end: conversation {conversation}, {soma.count} model requests, "
              f"turns {[t['outcome'] for t in turns]}")
    finally:
        (gates / "release-3").touch()
        if host is not None and host.poll() is None:
            host.kill()
            host.wait()
        soma.shutdown()
        if args.keep:
            print(f"kept {root}")
        else:
            shutil.rmtree(root, ignore_errors=True)


if __name__ == "__main__":
    try:
        main()
    except AssertionError as exc:
        print(f"FAIL {exc}", file=sys.stderr)
        sys.exit(1)
