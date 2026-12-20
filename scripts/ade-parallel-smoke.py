#!/usr/bin/env python3
"""Prove detached, concurrent, reconnectable hosted work in two checkouts.

Offline and self-contained: a built Callosum CLI, two synthetic Git
checkouts, private temporary directories and a gated scripted Soma v2 on
127.0.0.1. One host serves each checkout. Both runs are held at their first
model request until both have arrived (concurrency), while one client has
exited and another has been killed (detached work survives). The gate then
opens; the proof reconnects and reads the work only through `host` and the
typed `read` JSON, and checks that each model turn was requested once and each
edit landed only in its own checkout.
"""

import argparse
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import tempfile
import time
from threading import Condition, Event, Lock, Thread

TOKEN = "ade-parallel-token"
READ_VERSION = 1
NAMES = ("alpha", "beta")


def require(condition, message):
    if not condition:
        raise ValueError(message)


def text(message):
    return "".join(b.get("text", "") for b in message["blocks"])


def identifier(stderr, key):
    match = re.search(rf"\b{key}=([a-zA-Z0-9_-]+)", stderr)
    require(match, f"no {key} ID in stderr: {stderr}")
    return match[1]


class Soma(ThreadingHTTPServer):
    """Scripted Soma. A run is told apart by its prompt, which names the
    checkout. Its first request is held at a gate; every request is counted
    and any unscripted one is recorded as an issue."""

    daemon_threads = True

    def __init__(self):
        super().__init__(("127.0.0.1", 0), Handler)
        self.lock = Lock()
        self.gate = Event()
        self.arrived = {name: Event() for name in NAMES}
        self.requests = {name: 0 for name in NAMES}
        self.issues = []

    def fail(self, message):
        with self.lock:
            self.issues.append(message)

    def answer(self, request):
        first = next(m for m in request["messages"] if m["role"] == "user")
        name = next((n for n in NAMES if f"checkout {n}." in text(first)), None)
        require(name, f"unknown prompt: {text(first)!r}")
        with self.lock:
            self.requests[name] += 1
            number = self.requests[name]
        if number == 1:
            self.arrived[name].set()
            require(self.gate.wait(30), f"{name}: gate never opened")
            return [{"type": "tool_call", "name": "write", "callId": f"write-{name}",
                     "args": {"path": f"{name}.txt", "content": f"{name} payload\n"}}], "tool_calls"
        require(number == 2, f"{name}: unexpected model request {number}")
        done = [m for m in request["messages"] if m.get("callId") == f"write-{name}"]
        require(len(done) == 1 and not done[0].get("isError"), f"{name}: write result missing or failed")
        require(json.loads(text(done[0]))["path"] == f"{name}.txt", f"{name}: write result names another path")
        return [{"type": "text", "text": f"{name} done"}], "stop"


class Handler(BaseHTTPRequestHandler):
    timeout = 3

    def log_message(self, *_):
        pass

    def do_POST(self):
        try:
            require(self.path == "/v1/stream", f"unexpected path {self.path}")
            require(self.headers.get("Authorization") == "Bearer " + TOKEN, "wrong Soma token")
            size = int(self.headers["Content-Length"])
            require(0 < size <= 1024 * 1024, "unexpected request size")
            body = json.loads(self.rfile.read(size))
            require(body["upstream"] == "fixture" and body["request"]["model"] == "fixture-model",
                    "wrong upstream or model")
            blocks, reason = self.server.answer(body["request"])
        except (ValueError, KeyError, TypeError, StopIteration, OSError) as exc:
            self.server.fail(str(exc))
            self.send_error(400, "fixture rejected request")
            return
        self.send_response(200)
        self.send_header("Soma-Protocol", "2")
        self.send_header("Content-Type", "application/x-ndjson")
        self.end_headers()
        for line in ({"stream": "ade-parallel"},
                     {"done": True, "message": {"role": "assistant", "blocks": blocks, "stopReason": reason}}):
            self.wfile.write((json.dumps(line) + "\n").encode())


class Checkout:
    """A synthetic Git checkout with its own host process and clients."""

    def __init__(self, binary, root, home, soma, name):
        self.binary, self.name = binary, name
        self.path = root / name / "checkout"
        self.path.mkdir(parents=True)
        for sub in ("home", "tmp"):
            (root / name / sub).mkdir()
        url = f"http://127.0.0.1:{soma.server_port}"
        self.env = {
            "PATH": os.defpath, "LANG": "C", "HOME": str(root / name / "home"),
            "TMPDIR": str(root / name / "tmp"), "CALLOSUM_HOME": home,
            "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_TERMINAL_PROMPT": "0", "USER": "fixture", "LOGNAME": "fixture",
            "SOMA_URL": url, "SOMA_TOKEN": TOKEN, "SOMA_UPSTREAM": "fixture", "SOMA_MODEL": "fixture-model",
            # Never route a proxy-aware client through an inherited proxy.
            "HTTP_PROXY": url, "HTTPS_PROXY": url, "NO_PROXY": "127.0.0.1",
        }
        (self.path / "README.md").write_text(f"synthetic checkout {name}\n", encoding="utf-8")
        self.git("init", "-q", "--template=")
        self.git("add", "--", "README.md")
        self.git("-c", "user.name=Smoke Fixture", "-c", "user.email=fixture@example.invalid",
                 "commit", "-qm", "Seed fixture")
        self.prompt = f"Write the note in checkout {name}."
        self.host = None
        self.host_lines, self.host_cond = [], Condition()

    def run(self, argv, **kwargs):
        return subprocess.run(argv, cwd=self.path, env=self.env, stdin=subprocess.DEVNULL,
                              capture_output=True, encoding="utf-8", errors="replace", timeout=20, **kwargs)

    def git(self, *args):
        proc = self.run(["git", *args])
        require(proc.returncode == 0, f"git {args}: {proc.stderr.strip()}")
        return proc.stdout

    def cli(self, *args):
        return self.run([self.binary, *args])

    def read(self, *args):
        proc = self.cli("read", *args)
        require(proc.returncode == 0, f"read {args} exited {proc.returncode}: {proc.stderr.strip()}")
        view = json.loads(proc.stdout)  # one JSON object, nothing else on stdout
        require(view["version"] == READ_VERSION, f"unknown read version {view['version']}")
        return view

    def serve(self):
        self.host = subprocess.Popen([self.binary, "host", "serve"], cwd=self.path, env=self.env,
                                     stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                     stderr=subprocess.PIPE, encoding="utf-8", errors="replace")
        self.host_lines.clear()
        Thread(target=self.collect, daemon=True).start()
        with self.host_cond:
            ok = self.host_cond.wait_for(lambda: any("host serving " in (l or "x") or l is None
                                                     for l in self.host_lines), 15)
        require(ok and self.host_lines[-1] is not None, f"{self.name}: host did not serve: {self.host_lines}")

    def collect(self):
        for line in self.host.stderr:
            with self.host_cond:
                self.host_lines.append(line)
                self.host_cond.notify_all()
        with self.host_cond:
            self.host_lines.append(None)
            self.host_cond.notify_all()

    def stop(self):
        if self.host and self.host.poll() is None:
            self.host.send_signal(signal.SIGTERM)
            try:
                self.host.wait(15)
            except subprocess.TimeoutExpired:
                self.host.kill()
                self.host.wait()


def poll(what, probe, seconds=20):
    deadline = time.monotonic() + seconds
    while True:
        value = probe()
        if value:
            return value
        require(time.monotonic() < deadline, f"timed out waiting for {what}")
        time.sleep(0.1)


def prove(binary, root, home, soma):
    alpha, beta = (Checkout(binary, root, home, soma, n) for n in NAMES)
    boxes = (alpha, beta)
    try:
        for box in boxes:
            box.serve()
        exercise(binary, soma, alpha, beta)
    finally:
        for box in boxes:
            box.stop()
    for box in boxes:
        require(box.host.returncode == 0, f"{box.name}: host exited {box.host.returncode}")
    require(not soma.issues, f"Soma rejected requests: {soma.issues}")


def exercise(binary, soma, alpha, beta):

    # Alpha: a detached start. Its client exits at once and is gone while the
    # run is held at the model.
    start = alpha.cli("host", "start", "--detach", "--request-id", "alpha-1", alpha.prompt)
    require(start.returncode == 0, f"alpha start exited {start.returncode}: {start.stderr}")
    alpha_run = identifier(start.stderr, "run")

    # Beta: a following client, killed while the run is held.
    follower = subprocess.Popen([binary, "host", "start", "--request-id", "beta-1", beta.prompt],
                                cwd=beta.path, env=beta.env, stdin=subprocess.DEVNULL,
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE, encoding="utf-8")
    try:
        require(all(soma.arrived[n].wait(15) for n in NAMES),
                f"runs were not in flight together (Soma saw {soma.requests})")
        follower.kill()  # Disconnect abruptly: no clean goodbye.
        follower_err = follower.communicate(timeout=15)[1]
    finally:
        if follower.poll() is None:
            follower.kill()
            follower.communicate()
    beta_run = identifier(follower_err, "run")
    require(alpha_run != beta_run, "both checkouts share one run ID")
    require(soma.requests == {"alpha": 1, "beta": 1}, f"requests before the gate opened: {soma.requests}")
    for box, run in ((alpha, alpha_run), (beta, beta_run)):
        view = box.read("run", run)["run"]
        require(view["live"] and not view["outcome"] and view["workspace"] == str(box.path.resolve()),
                f"{box.name}: run was not live in its own checkout while the client was gone: {view}")
        require(not (box.path / f"{box.name}.txt").exists(), f"{box.name}: edit landed before the gate opened")
    require(alpha.cli("host", "status", alpha_run).returncode == 0, "alpha host lost its detached run")

    soma.gate.set()

    # Reconnect and inspect, through the typed read views only.
    for box, run in ((alpha, alpha_run), (beta, beta_run)):
        item = poll(f"{box.name} to end", lambda b=box, r=run: (
            lambda v: v if v["outcome"] else None)(b.read("run", r)["run"]))
        require(item["outcome"] == "completed" and not item["live"], f"{box.name}: {item}")
        require(item["workspace"] == str(box.path.resolve()), f"{box.name}: wrong workspace {item['workspace']}")
        require([r["number"] for r in item["requests"]] == [1, 2]
                and all(r["outcome"] == "completed" for r in item["requests"]),
                f"{box.name}: unexpected model requests {item['requests']}")
        require([(o["tool"], o["outcome"]) for o in item["operations"]] == [("write", "ok")],
                f"{box.name}: unexpected operations {item['operations']}")
        require([c["path"] for c in item["changes"]] == [f"{box.name}.txt"],
                f"{box.name}: unexpected changes {item['changes']}")
        conversation = box.read("conversation", item["conversation_id"])
        require([(t["run_id"], t["prompt"], t["outcome"], t["answer"]) for t in conversation["turns"]]
                == [(run, box.prompt, "completed", f"{box.name} done")], f"{box.name}: {conversation}")
        listed = box.read("conversations")["conversations"]
        require([c["id"] for c in listed] == [item["conversation_id"]],
                f"{box.name}: conversations of another checkout are visible: {listed}")
        attach = box.cli("host", "attach", run)
        require(attach.returncode == 0 and attach.stdout == f"{box.name} done"
                and f"run={run} outcome=completed" in attach.stderr,
                f"{box.name}: reattach exited {attach.returncode}: {attach.stdout!r} {attach.stderr}")
        require(box.read("changes", f"{box.name}.txt")["changes"], f"{box.name}: no recorded change")

    # Each edit is only in its own checkout; nothing else changed.
    for box, other in ((alpha, beta), (beta, alpha)):
        require((box.path / f"{box.name}.txt").read_text(encoding="utf-8") == f"{box.name} payload\n",
                f"{box.name}: edit missing")
        require(not (box.path / f"{other.name}.txt").exists(), f"{other.name}'s edit reached {box.name}")
        require(box.git("status", "--porcelain").strip() == f"?? {box.name}.txt",
                f"{box.name}: unexpected checkout changes")
    # The other checkout's host does not know the run. (`read run` is keyed by
    # run ID alone, not by directory; the view's workspace field tells them apart.)
    require(alpha.cli("host", "status", beta_run).returncode != 0, "alpha's host knows beta's run")

    # A resend reports the run and sends no new model request.
    dup = alpha.cli("host", "start", "--detach", "--request-id", "alpha-1", alpha.prompt)
    require(dup.returncode == 0 and f"run={alpha_run}" in dup.stderr and "duplicate=true" in dup.stderr,
            f"resend was not a duplicate: {dup.stderr}")
    require(soma.requests == {"alpha": 2, "beta": 2}, f"model requests were duplicated: {soma.requests}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="path to a trusted built Callosum CLI")
    binary = parser.parse_args().binary.resolve()
    if not binary.is_file() or not os.access(binary, os.X_OK):
        parser.error(f"not an executable file: {binary}")
    # A short private state directory keeps the default host socket paths
    # within the Unix socket path limit.
    home = tempfile.mkdtemp(prefix="callosum-", dir="/tmp")
    root = Path(tempfile.mkdtemp(prefix="callosum-ade-")).resolve()
    soma = Soma()
    thread = Thread(target=soma.serve_forever, kwargs={"poll_interval": 0.05})
    thread.start()
    failure = None
    try:
        prove(binary, root, home, soma)
    except (ValueError, KeyError, TypeError, IndexError, StopIteration, OSError, subprocess.TimeoutExpired) as exc:
        failure = exc
    finally:
        soma.gate.set()
        soma.shutdown()
        thread.join()
        soma.server_close()
        shutil.rmtree(root, ignore_errors=True)
        shutil.rmtree(home, ignore_errors=True)
    if failure is not None:
        print(f"FAIL ade-parallel: {failure}")
        return 1
    print("PASS ade-parallel")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
