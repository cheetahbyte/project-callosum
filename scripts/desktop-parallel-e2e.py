#!/usr/bin/env python3
"""Drive the desktop app model against two hosts in two created checkouts.

Prepares a temporary Git project and a loopback Soma v2 provider whose
requests wait for gate files, then runs the gated ParallelHostedEndToEndTests
suite of apps/desktop-old. The app model creates two checkouts with `callosum
workspace create`; this script serves `callosum host serve` in each. The
model starts one conversation in each host, both held in the provider at
once, stops following as a quitting app does, and a new app session finds
and follows each run in its own checkout while the gates open one at a
time. No window opens and no real model is contacted.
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

TOKEN = "desktop-parallel-e2e-token"
PROMPTS = ["First assignment, in its own checkout.", "Second assignment, in parallel."]
ANSWERS = ["First assignment answered.", "Second assignment answered."]
GATE_TIMEOUT = 120


def require(condition, message):
    if not condition:
        raise AssertionError(message)


def text(message):
    return "".join(b.get("text", "") for b in message["blocks"])


class Soma(ThreadingHTTPServer):
    """Loopback Soma v2: the request for PROMPTS[N-1] marks arrived-N and
    answers ANSWERS[N-1] once release-N exists. Each prompt is served once."""

    daemon_threads = True

    def __init__(self, gates):
        super().__init__(("127.0.0.1", 0), Handler)
        self.lock = Lock()
        self.gates, self.seen, self.issue = gates, [], None

    def take(self, prompt):
        with self.lock:
            require(prompt in PROMPTS, f"unexpected prompt {prompt!r}")
            require(prompt not in self.seen, f"prompt requested twice: {prompt!r}")
            self.seen.append(prompt)
            return PROMPTS.index(prompt) + 1


class Handler(BaseHTTPRequestHandler):
    timeout = GATE_TIMEOUT + 10

    def log_message(self, *_):
        pass

    def do_POST(self):
        server = self.server
        try:
            require(self.path == "/v1/stream", f"unexpected path {self.path}")
            require(self.headers.get("Authorization") == "Bearer " + TOKEN, "wrong token")
            body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            last = body["request"]["messages"][-1]
            require(last["role"] == "user", "the last message is not the user's")
            number = server.take(text(last))
            names = {t["name"] for t in body["request"].get("tools") or []}
            require({"write", "shell"} <= names, f"prompt {number}: not an agent run: {sorted(names)}")
        except (AssertionError, KeyError, ValueError, TypeError) as exc:
            with server.lock:
                server.issue = server.issue or exc
            self.send_error(400, "fixture rejected request")
            return
        (server.gates / f"arrived-{number}").touch()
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
            for line in ({"stream": "desktop-parallel-e2e"},
                         {"done": True, "message": {"role": "assistant",
                                                    "blocks": [{"type": "text", "text": ANSWERS[number - 1]}],
                                                    "stopReason": "stop"}}):
                self.wfile.write((json.dumps(line) + "\n").encode())
        except OSError:
            pass


def serve(callosum, checkout, env):
    host = subprocess.Popen([str(callosum), "host", "serve"], cwd=checkout, env=env, stdin=subprocess.DEVNULL,
                            stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, encoding="utf-8", errors="replace")
    serving = host.stderr.readline()
    require(serving.startswith("host serving "), f"host in {checkout} did not start: {serving!r}")
    lines = []
    Thread(target=lambda: lines.extend(host.stderr), daemon=True).start()
    fields = dict(f.split("=", 1) for f in serving.split()[2:] if "=" in f)
    return host, fields.get("socket"), lines


def read(callosum, checkout, env, *what):
    out = subprocess.run([str(callosum), "read", *what], cwd=checkout, env=env, capture_output=True,
                         encoding="utf-8", check=True).stdout
    return json.loads(out)


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("callosum", type=Path)
    parser.add_argument("--keep", action="store_true", help="keep the temporary directory")
    args = parser.parse_args()
    repo = Path(__file__).resolve().parent.parent
    callosum = args.callosum.resolve(strict=True)
    git = shutil.which("git")
    require(git, "git not found")

    # Short: each host's socket path must fit in 103 bytes.
    root = Path(tempfile.mkdtemp(prefix="cdp-", dir="/tmp")).resolve()
    gates, project = root / "gates", root / "project"
    gates.mkdir()
    project.mkdir()
    soma = Soma(gates)
    Thread(target=soma.serve_forever, daemon=True).start()
    hosts, swift = [], None
    try:
        git_env = {"PATH": os.defpath, "LANG": "C", "HOME": str(root), "GIT_CONFIG_NOSYSTEM": "1",
                   "GIT_CONFIG_GLOBAL": os.devnull, "GIT_TERMINAL_PROMPT": "0", "GIT_AUTHOR_NAME": "e2e",
                   "GIT_AUTHOR_EMAIL": "e2e@example.invalid", "GIT_COMMITTER_NAME": "e2e",
                   "GIT_COMMITTER_EMAIL": "e2e@example.invalid"}
        subprocess.run([git, "init", "-q", "--template=", "-b", "main"], cwd=project, env=git_env, check=True)
        (project / "README.md").write_text("fixture\n", encoding="utf-8")
        subprocess.run([git, "add", "README.md"], cwd=project, env=git_env, check=True)
        subprocess.run([git, "commit", "-q", "-m", "fixture"], cwd=project, env=git_env, check=True)
        env = os.environ | {
            "CALLOSUM_HOME": str(root / "state"), "SOMA_URL": f"http://127.0.0.1:{soma.server_port}",
            "SOMA_TOKEN": TOKEN, "SOMA_UPSTREAM": "fixture", "SOMA_MODEL": "fixture-model", "NO_PROXY": "127.0.0.1",
        }
        for key in ("HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY", "CALLOSUM_EFFORT"):
            env.pop(key, None)

        prepared = {"callosum": str(callosum), "git": git, "project": str(project), "gates": str(gates),
                    "prompts": PROMPTS, "answers": ANSWERS}
        spec = root / "prepared.json"
        spec.write_text(json.dumps(prepared), encoding="utf-8")
        # The app model never needs the provider's credentials: only the hosts have them.
        test_env = {k: v for k, v in env.items() if not k.startswith("SOMA_")} | {"CALLOSUM_DESKTOP_PARALLEL_E2E": str(spec)}
        swift = subprocess.Popen(["swift", "test", "--filter", "ParallelHostedEndToEndTests"], cwd=repo / "apps/desktop-old",
                                 env=test_env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                 stderr=subprocess.STDOUT, encoding="utf-8", errors="replace")
        output = []
        Thread(target=lambda: output.extend(swift.stdout), daemon=True).start()

        # Serve a host in each checkout the app created.
        listed = gates / "checkouts.json"
        deadline = time.monotonic() + 600
        while not listed.exists() and swift.poll() is None:
            require(time.monotonic() < deadline, "the app did not create the checkouts")
            time.sleep(0.05)
        checkouts = []
        if listed.exists():
            checkouts = [Path(p) for p in json.loads(listed.read_text(encoding="utf-8"))]
            require(len(checkouts) == 2, f"created checkouts {checkouts}")
            for checkout in checkouts:
                require(checkout.parent == root / "state" / "workspaces", f"checkout outside workspaces/: {checkout}")
                hosts.append(serve(callosum, checkout, env))
            sockets = [socket for _, socket, _ in hosts]
            require(len(set(sockets)) == 2, f"both checkouts found one socket: {sockets}")
            (gates / "served").touch()

        code = swift.wait(timeout=900)
        time.sleep(0.2)
        out = "".join(output)
        print("\n".join(l for l in out.splitlines() if "ParallelHostedEndToEnd" in l or "Test run" in l or "error" in l.lower()))
        require(code == 0, f"swift test failed:\n{out[-6000:]}")
        require("twoCreatedCheckoutsRunInTheirOwnHostsAndAreFoundAgain() passed" in out, "parallel end-to-end test did not run")
        require(soma.issue is None, f"provider request: {soma.issue}")
        require(sorted(soma.seen) == sorted(PROMPTS), f"model requests {soma.seen}, want one per assignment")

        # Each checkout saved exactly its own conversation; the project none.
        for index, checkout in enumerate(checkouts):
            view = read(callosum, checkout, env, "conversations")["conversations"]
            require(len(view) == 1, f"conversations in {checkout}: {view}")
            turns = read(callosum, checkout, env, "conversation", view[0]["id"])["turns"]
            require([(t["prompt"], t["outcome"]) for t in turns] == [(PROMPTS[index], "completed")],
                    f"turns in {checkout}: {turns}")
        require(read(callosum, project, env, "conversations")["conversations"] == [], "the project has a conversation")
        status = subprocess.run([git, "status", "--porcelain"], cwd=project, env=git_env, capture_output=True,
                                encoding="utf-8", check=True).stdout
        require(status == "", f"the project checkout changed: {status!r}")
        branches = subprocess.run([git, "branch", "--format=%(refname:short)"], cwd=project, env=git_env,
                                  capture_output=True, encoding="utf-8", check=True).stdout.split()
        require(branches == ["main"], f"branches {branches}")

        for host, _, lines in hosts:
            require(host.poll() is None, "a host exited during the test")
            host.send_signal(signal.SIGTERM)
            require(host.wait(timeout=30) == 0, f"host exited {host.returncode}: {''.join(lines)}")
        print(f"PASS desktop parallel end-to-end: {len(checkouts)} created checkouts, one host each, "
              f"{len(soma.seen)} model requests")
    finally:
        for number in (1, 2):
            (gates / f"release-{number}").touch()
        if swift is not None and swift.poll() is None:
            swift.kill()
            swift.wait()
        for host, _, _ in hosts:
            if host.poll() is None:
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
