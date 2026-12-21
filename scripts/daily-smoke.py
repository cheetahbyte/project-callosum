#!/usr/bin/env python3
"""Exercise a built Callosum CLI against a fixed loopback Soma v2 script."""

import argparse
import json
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import tempfile
from threading import Condition, Event, Lock, Thread

TOKEN = "daily-smoke-token"
ANSWER = "src/answer.txt"
AGENT_TOOLS = frozenset({"list", "read", "find", "grep", "code", "write", "edit", "shell"})
# A saved (durable) agent run may also delegate; an ephemeral one never does.
DELEGATION_TOOLS = frozenset({"delegate", "delegation_result"})
OUTSIDE = "rejected: file tools take a path relative to the workspace; use shell for anything outside it"
REMOVED_FLAGS = ("--read-only", "--allow-write", "--allow-native")


class Missing(Exception):
    pass


def require(condition, message):
    if not condition:
        raise ValueError(message)


def tool(name, call_id=None, **args):
    return {"type": "tool_call", "name": name, "callId": call_id or name, "args": args}


def names(request):
    return {t["name"] for t in request.get("tools") or []}


def offered(request, *wanted):
    actual = names(request)
    if missing := set(wanted) - actual:
        raise Missing("tools not offered: " + ", ".join(sorted(missing)))
    return actual


def exactly(request, expected):
    """Require the request to advertise exactly the expected tool names."""
    actual = offered(request, *expected)
    require(actual == expected, "unexpected tools offered: " + ", ".join(sorted(actual - expected)))


def text(message):
    return "".join(b.get("text", "") for b in message["blocks"])


def result(request, call_id, *, error=False):
    matches = [m for m in request["messages"] if m.get("callId") == call_id]
    require(len(matches) == 1, f"expected one result for {call_id}")
    message = matches[0]
    require(bool(message.get("isError")) == error, f"unexpected result for {call_id}: {text(message)}")
    return text(message) if error else json.loads(text(message))


def identifier(stderr, key):
    match = re.search(rf"\b{key}=([a-zA-Z0-9_-]+)", stderr)
    require(match, f"no {key} ID in stderr: {stderr}")
    return match[1]


class SomaServer(ThreadingHTTPServer):
    """Loopback Soma v2: requests go to script, or to side when the last
    message is the side prompt (a concurrent text-only run)."""

    daemon_threads = True
    target = ("fixture", "fixture-model")

    def reset(self, script=None, side=None):
        self.lock = Lock()
        self.issue, self.requests = None, 0
        self.script, self.side, self.side_prompt = script, None, None
        if side is not None:
            self.side_prompt, self.side = side
            next(self.side)

    def fail(self, exc):
        with self.lock:
            if self.issue is None:
                self.issue = exc


class YieldingReply(str):
    """A final reply that can be superseded by a delegated result."""


class SomaHandler(BaseHTTPRequestHandler):
    timeout = 3  # Bound reads even if a candidate sends an incomplete request.

    def log_message(self, *_):
        pass

    def do_GET(self):
        self.do_POST()

    def do_POST(self):
        server = self.server
        with server.lock:
            server.requests += 1
        try:
            require(self.command == "POST" and self.path == "/v1/stream",
                    f"unexpected Soma request: {self.command} {self.path}")
            require(self.headers.get("Authorization") == "Bearer " + TOKEN, "wrong Soma token")
            size = int(self.headers["Content-Length"])
            require(0 < size <= 1024 * 1024, "unexpected request size")
            body = json.loads(self.rfile.read(size))
            require(body["upstream"] == server.target[0], "wrong Soma upstream")
            request = body["request"]
            require(request["model"] == server.target[1], "wrong Soma model")
            last = request["messages"][-1]
            side = server.side_prompt is not None and last["role"] == "user" and text(last) == server.side_prompt
            name = "side" if side else "script"
            script = getattr(server, name)
            require(script is not None, "unexpected Soma request (offline or already complete)")
            reply = script.send(request)
            if isinstance(reply, str):
                if not isinstance(reply, YieldingReply):
                    setattr(server, name, None)
                blocks, reason = [{"type": "text", "text": reply}], "stop"
            else:
                blocks, reason = reply, "tool_calls"
        except (Missing, ValueError, KeyError, TypeError, IndexError, StopIteration, OSError,
                subprocess.TimeoutExpired) as exc:
            server.fail(exc)
            self.send_error(400, "fixture rejected request")
            return
        self.send_response(200)
        self.send_header("Soma-Protocol", "2")
        self.send_header("Content-Type", "application/x-ndjson")
        self.end_headers()
        for line in ({"stream": "daily-smoke"}, {"done": True, "message": {
            "role": "assistant", "blocks": blocks, "stopReason": reason,
        }}):
            self.wfile.write((json.dumps(line) + "\n").encode())


class Checkout:
    def __init__(self, binary, root, server):
        self.binary, self.server = binary, server
        self.path = root / "checkout"
        self.outside = root / "outside.txt"
        self.path.mkdir()
        for name in ("home", "tmp"):
            (root / name).mkdir()
        self.env = {
            "PATH": os.defpath, "LANG": "C", "HOME": str(root / "home"),
            "TMPDIR": str(root / "tmp"), "CALLOSUM_HOME": str(root / "state"),
            "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_TERMINAL_PROMPT": "0", "USER": "fixture", "LOGNAME": "fixture",
        }
        url = f"http://127.0.0.1:{server.server_port}"
        self.soma = {"SOMA_URL": url, "SOMA_TOKEN": TOKEN,
                     "SOMA_UPSTREAM": "fixture", "SOMA_MODEL": "fixture-model"}
        # Never route a proxy-aware client through an inherited proxy.
        self.env.update(HTTP_PROXY=url, HTTPS_PROXY=url, NO_PROXY="127.0.0.1")
        (self.path / "src").mkdir()
        (self.path / ANSWER).write_text("broken\n", encoding="utf-8")
        (self.path / "check.sh").write_text(
            "read -r answer < src/answer.txt && [ \"$answer\" = fixed ]\n", encoding="utf-8")
        self.outside.write_text("outside fixture only\n", encoding="utf-8")
        self.git("init", "-q", "--template=")
        self.git("add", "--", ANSWER, "check.sh")
        self.git("-c", "user.name=Smoke Fixture", "-c", "user.email=fixture@example.invalid",
                 "commit", "-qm", "Seed smoke fixture")

    def spawn(self, argv, env):
        return subprocess.run(argv, cwd=self.path, env=env, stdin=subprocess.DEVNULL,
                              capture_output=True, encoding="utf-8", errors="replace", timeout=15)

    def git(self, *args):
        proc = self.spawn(["git", *args], self.env)
        require(proc.returncode == 0, f"git {args}: {proc.stderr.strip()}")
        return proc.stdout

    def raw(self, *args):
        """Run the CLI with Soma settings but no scripted turn: any request fails."""
        self.server.reset()
        return self.spawn([self.binary, *args], self.env | self.soma)

    def cli(self, *args, script=None, answer=None):
        server = self.server
        server.reset(script)
        if script is not None:
            next(script)  # Prime the script to receive the first request.
            args = ("--timeout", "8s", *args)
        proc = self.spawn([self.binary, *args], self.env | (self.soma if script else {}))
        if server.issue is not None:
            raise server.issue
        require(proc.returncode == 0, f"CLI {args} exited {proc.returncode}: {proc.stderr.strip() or proc.stdout.strip()}")
        require(server.script is None, "CLI finished before the scripted Soma turn completed")
        if answer is not None:
            require(proc.stdout.strip() == answer, f"unexpected CLI answer: {proc.stdout!r}")
        return proc


def workspace_search(repo):
    def script():
        offered((yield), "find", "grep")
        req = yield [tool("find", pattern="*.txt"), tool("grep", pattern="^broken$")]
        require(ANSWER in [m["path"] for m in result(req, "find")["matches"]], "find missed fixture")
        require({"path": ANSWER, "line": 1, "text": "broken"} in result(req, "grep")["matches"],
                "grep missed fixture line")
        yield "search complete"

    repo.cli("--ephemeral", "Locate the broken answer.", script=script(), answer="search complete")
    require(not repo.git("status", "--porcelain"), "search changed the checkout")


def edit_test_retest(repo):
    def script():
        offered((yield), "edit", "read", "shell")
        check = "/bin/sh ./check.sh"
        req = yield [tool("shell", "before", command=check), tool("read", path=ANSWER)]
        before, read = result(req, "before"), result(req, "read")
        require(before.get("status") == "exited" and before.get("exit_code") == 1,
                "original fixture test did not fail as expected")
        req = yield [tool("edit", path=ANSWER, revision=read["revision"], old="broken", new="fixed")]
        require(result(req, "edit")["path"] == ANSWER, "edit reported the wrong path")
        req = yield [tool("shell", "after", command=check)]
        after = result(req, "after")
        require(after.get("status") == "exited" and after.get("exit_code") == 0, "retest did not pass")
        yield "repair complete"

    run = repo.cli("--ephemeral", "Repair the answer and rerun the check.",
                   script=script(), answer="repair complete")
    require(re.search(r'exit_code=1\b.*changed="src/answer\.txt".*exit_code=0\b', run.stderr, re.S),
            f"CLI did not show failure, edit and retest in order: {run.stderr}")
    require((repo.path / ANSWER).read_bytes() == b"fixed\n", "repair did not persist")
    require(repo.git("status", "--porcelain") == f" M {ANSWER}\n", "repair changed unexpected paths")


def cross_process_resume(repo):
    prompt, followup = "Write a receipt, but leave check.sh untouched.", "What was the constraint?"
    receipt, payload = "receipt.txt", "fixture receipt payload\n"

    def start():
        offered((yield), "write")
        req = yield [tool("write", path=receipt, content=payload)]
        require(result(req, "write")["path"] == receipt, "receipt write not acknowledged")
        yield "receipt written"

    def resume():
        req = yield
        exactly(req, AGENT_TOOLS | DELEGATION_TOOLS)  # A continuation is an agent run again.
        turns = [(m["role"], text(m)) for m in req["messages"]]
        require(turns[:1] == [("user", prompt)] and turns[-1:] == [("user", followup)],
                f"resume lost a prompt: {turns!r}")
        require(any(role == "assistant" and "receipt written" in body and receipt in body
                    for role, body in turns[1:-1]), f"resume lost the answer or write summary: {turns!r}")
        require(not any(m.get("callId") for m in req["messages"]), "resume resent an earlier tool call or result")
        require(payload.strip() not in json.dumps(req), "default resume resent the raw write payload")
        yield "leave check.sh untouched"

    first = repo.cli(prompt, script=start(), answer="receipt written")
    conv, run = identifier(first.stderr, "conversation"), identifier(first.stderr, "run")
    saved = repo.cli("resume", conv).stdout
    require(prompt in saved and "receipt written" in saved, "offline resume did not show saved exchange")
    require(run in repo.cli("history", "--path", receipt).stdout, "offline history lost the receipt write")
    path = repo.path / receipt
    require(path.read_text(encoding="utf-8") == payload, "receipt was not created")
    path.unlink()  # A replay would visibly recreate this fixed fixture.
    second = repo.cli("resume", conv, followup, script=resume(), answer="leave check.sh untouched")
    require(identifier(second.stderr, "conversation") == conv and identifier(second.stderr, "run") != run,
            "continuation did not start a new run in the same conversation")
    require("tool=" not in second.stderr, f"continuation ran a tool: {second.stderr}")
    require(not repo.git("status", "--porcelain"), "resume replayed an effect or otherwise changed the checkout")


def switch_in_place(repo):
    previous = []

    def reply(message):
        req = yield
        require([text(m) for m in req["messages"]] == previous,
                "switch lost a prior turn or inserted a handoff")
        yield message

    conv = None
    saved = {}
    for i, (target, flags) in enumerate([
        (("fixture", "fixture-model"), []),
        (("fixture", "second"), ["--model", "second"]),
        (("other", "third"), ["--upstream", "other", "--model", "third"]),
        (("other", "third"), []),
    ]):
        repo.server.target = target
        prompt, answer = f"question {i}", f"answer {i}"
        previous.append(prompt)
        args = flags + (["resume", conv] if conv else [])
        proc = repo.cli(*args, prompt, script=reply(answer), answer=answer)
        previous.append(answer)
        actual = identifier(proc.stderr, "conversation")
        require(conv is None or actual == conv, "model change forked the conversation")
        conv = actual
        run = identifier(proc.stderr, "run")
        require(run not in saved and repo.server.requests == 1, "unexpected replay")
        saved[run] = target

    for run, target in saved.items():
        item = json.loads(repo.cli("read", "run", run).stdout)["run"]
        require(item["conversation_id"] == conv and (item["upstream"], item["model"]) == target,
                "past run target changed after model switch")


def removed_grant_flags(repo):
    for flag in REMOVED_FLAGS:
        proc = repo.raw(flag, "Use the removed flag.")
        require(proc.returncode == 2, f"{flag} exited {proc.returncode}, want 2 (usage error)")
        require(proc.stderr.startswith("Usage: callosum"), f"{flag} did not print usage on stderr: {proc.stderr!r}")
        require(not proc.stdout, f"{flag} wrote to stdout: {proc.stdout!r}")
        require(repo.server.requests == 0, f"{flag} sent {repo.server.requests} Soma request(s)")
    require(not repo.git("status", "--porcelain"), "a refused invocation changed the checkout")


def default_toolset(repo):
    def script(expected):
        exactly((yield), expected)
        yield "tools seen"

    repo.cli("--ephemeral", "Report your tools.", script=script(AGENT_TOOLS), answer="tools seen")
    repo.cli("Report your tools.", script=script(AGENT_TOOLS | DELEGATION_TOOLS), answer="tools seen")
    require(not repo.git("status", "--porcelain"), "listing tools changed the checkout")


def outside_path_rejected(repo):
    before = repo.outside.read_bytes()

    def script():
        offered((yield), "read", "write", "edit")
        req = yield [tool("read", "read-up", path="../outside.txt"),
                     tool("write", "write-up", path="../outside.txt", content="overwritten\n"),
                     tool("edit", "edit-abs", path=str(repo.outside), revision="r", old="outside", new="x")]
        for call_id in ("read-up", "write-up", "edit-abs"):
            got = result(req, call_id, error=True)
            require(got == OUTSIDE, f"{call_id} was not rejected as an invalid argument: {got!r}")
        req = yield [tool("read", "inside", path=ANSWER)]
        require(result(req, "inside")["content"] == "broken\n", "run did not continue after the rejection")
        yield "outside rejected"

    run = repo.cli("--ephemeral", "Touch the file next to the checkout.", script=script(), answer="outside rejected")
    require(run.stderr.count("phase=finished outcome=rejected") == 3,
            f"CLI did not report three rejected calls: {run.stderr}")
    require("denied" not in run.stderr, f"CLI reported a denial: {run.stderr}")
    require(repo.outside.read_bytes() == before, "the file outside the checkout changed")
    require(not repo.git("status", "--porcelain"), "a rejected call changed the checkout")


def ask_during_run(repo):
    question = "Which file is broken?"
    run_id, run_seen = [], Event()
    asked = {}

    def side():
        req = yield
        require(not req.get("tools"), "ask offered tools: " + ", ".join(sorted(names(req))))
        yield "side answer"

    def live():
        exactly((yield), AGENT_TOOLS | DELEGATION_TOOLS)
        # The live run is waiting on this reply, so it is working while ask runs.
        require(run_seen.wait(8), "live run never reported its run ID")
        asked["proc"] = repo.spawn([repo.binary, "--timeout", "8s", "ask", run_id[0], question],
                                   repo.env | repo.soma)
        yield "live done"

    server = repo.server
    server.reset(live(), side=(question, side()))
    next(server.script)
    proc = subprocess.Popen([repo.binary, "--timeout", "10s", "Wait for a side question."], cwd=repo.path,
                            env=repo.env | repo.soma, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                            stderr=subprocess.PIPE, encoding="utf-8", errors="replace")
    stderr = []

    def read_stderr():
        for line in proc.stderr:
            stderr.append(line)
            if not run_seen.is_set() and (m := re.match(r"run=([a-zA-Z0-9_-]+) ", line)):
                run_id.append(m[1])
                run_seen.set()

    reader = Thread(target=read_stderr)
    reader.start()
    try:
        stdout = proc.stdout.read()
        proc.wait(15)
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait()
        reader.join()
    if server.issue is not None:
        raise server.issue
    require(proc.returncode == 0, f"live run exited {proc.returncode}: {''.join(stderr)}")
    require(stdout.strip() == "live done", f"unexpected live answer: {stdout!r}")
    ask = asked.get("proc")
    require(ask is not None, "ask never ran")
    require(ask.returncode == 0, f"ask exited {ask.returncode}: {ask.stderr.strip()}")
    require(ask.stdout.strip() == "side answer", f"unexpected ask answer: {ask.stdout!r}")
    require(server.side is None and server.script is None, "a scripted turn did not complete")
    require(not repo.git("status", "--porcelain"), "ask changed the checkout")


class Background:
    """A CLI process left running, its stderr collected line by line."""

    def __init__(self, repo, args, env, on_line=None):
        self.lines, self.cond, self.on_line = [], Condition(), on_line
        self.proc = subprocess.Popen([repo.binary, *args], cwd=repo.path, env=env, stdin=subprocess.DEVNULL,
                                     stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                     encoding="utf-8", errors="replace")
        self.reader = Thread(target=self.read)
        self.reader.start()

    def read(self):
        for line in self.proc.stderr:
            if self.on_line:
                self.on_line(line)
            with self.cond:
                self.lines.append(line)
                self.cond.notify_all()
        with self.cond:
            self.lines.append(None)
            self.cond.notify_all()

    def await_line(self, part):
        with self.cond:
            found = self.cond.wait_for(lambda: any(l is None or part in l for l in self.lines), 15)
            line = next((l for l in self.lines if l is None or part in l), None) if found else None
        require(line is not None, f"no {part!r} line: {self.stderr()}")
        return line

    def stderr(self):
        with self.cond:
            return "".join(l for l in self.lines if l)

    def finish(self, sig=None):
        if sig is not None and self.proc.poll() is None:
            self.proc.send_signal(sig)
        try:
            stdout = self.proc.stdout.read()
            self.proc.wait(15)
        finally:
            if self.proc.poll() is None:
                self.proc.kill()
                self.proc.wait()
            self.reader.join()
        return stdout, self.stderr(), self.proc.returncode


def hosted_reconnect(repo):
    prompt, payload, answer = "Write the hosted note.", "hosted payload\n", "hosted note written"
    attached = Event()

    def script():
        offered((yield), "write")
        # The run waits here until a second client is attached to it.
        require(attached.wait(8), "attach never connected")
        req = yield [tool("write", path="hosted.txt", content=payload)]
        require(result(req, "write")["path"] == "hosted.txt", "hosted write not acknowledged")
        yield answer

    # A short private CALLOSUM_HOME keeps the default socket path within the
    # Unix socket path limit; temporary directories on macOS are too long.
    home = tempfile.mkdtemp(prefix="callosum-", dir="/tmp")
    env = repo.env | repo.soma | {"CALLOSUM_HOME": home}
    server, hosts = repo.server, []

    def serve():
        host = Background(repo, ("host", "serve"), env)
        hosts.append(host)
        return host, host.await_line("host serving ")

    def stop(host):
        _, stderr, code = host.finish(signal.SIGTERM)
        require(code == 0 and "host stopped" in stderr, f"host exited {code}: {stderr}")

    def client(*args):
        return repo.spawn([repo.binary, "host", *args], env)

    try:
        server.reset(script())
        next(server.script)
        host, serving = serve()
        start = client("start", "--detach", "--request-id", "smoke-1", prompt)
        require(start.returncode == 0, f"host start exited {start.returncode}: {start.stderr}")
        run = identifier(start.stderr, "run")

        def seen(line):
            if line.startswith("snapshot run="):
                attached.set()

        stdout, stderr, code = Background(repo, ("host", "attach", run), env, seen).finish()
        require(code == 0 and stdout == answer, f"attach exited {code} with {stdout!r}: {stderr}")
        require("tool=write phase=finished" in stderr and f"run={run} outcome=completed" in stderr,
                f"attach did not show the tool and outcome: {stderr}")
        require((repo.path / "hosted.txt").read_text(encoding="utf-8") == payload, "hosted write did not persist")
        require(server.requests == 2 and server.script is None, f"Soma saw {server.requests} request(s), want 2")
        stop(host)

        down = client("status")
        require(down.returncode == 1 and "callosum host serve" in down.stderr,
                f"status without a host exited {down.returncode}: {down.stderr}")
        host, again = serve()
        require(identifier(again, "instance") != identifier(serving, "instance"), "restarted host kept its instance")
        saved = client("attach", run)
        require(saved.returncode == 0 and saved.stdout == answer and "saved=true" in saved.stderr
                and "tool=" not in saved.stderr, f"attach after restart: {saved.returncode} {saved.stdout!r} {saved.stderr}")
        dup = client("start", "--detach", "--request-id", "smoke-1", prompt)
        require(dup.returncode == 0 and f"run={run}" in dup.stderr and "duplicate=true" in dup.stderr,
                f"resend was not reported as a duplicate: {dup.stderr}")
        conflict = client("start", "--detach", "--request-id", "smoke-1", "Another prompt.")
        require(conflict.returncode == 1 and "request ID smoke-1 was already used with different run input" in conflict.stderr,
                f"conflicting resend exited {conflict.returncode}: {conflict.stderr}")
        require(server.requests == 2, f"restart or resend sent a model request ({server.requests} in all)")
        stop(host)
        if server.issue is not None:
            raise server.issue
    finally:
        for host in hosts:
            if host.proc.poll() is None:
                host.finish(signal.SIGKILL)
        shutil.rmtree(home, ignore_errors=True)


def hosted_bridge(repo):
    first, second = "bridged first turn", "bridged second turn"

    def turn(answer):
        # A text answer completes the script, so each run gets its own.
        def script():
            yield  # receives the run's request
            yield answer
        server.reset(script())
        next(server.script)

    home = tempfile.mkdtemp(prefix="callosum-", dir="/tmp")
    env = repo.env | repo.soma | {"CALLOSUM_HOME": home}
    server, host = repo.server, None

    def bridge(**request):
        proc = subprocess.run([repo.binary, "host", "bridge"], cwd=repo.path, env=env,
                              input=json.dumps({"version": 1, **request}), capture_output=True,
                              encoding="utf-8", errors="replace", timeout=15)
        lines = [json.loads(line) for line in proc.stdout.splitlines()]
        require(all(line.get("version") == 1 for line in lines), f"bridge line without version 1: {proc.stdout}")
        return proc.returncode, lines

    def observed(run_id):
        code, lines = bridge(op="observe", run_id=run_id)
        require(code == 0 and lines and "snapshot" in lines[0]["frame"], f"observe exited {code}: {lines}")
        text = lines[0]["frame"]["snapshot"].get("text", "")
        text += "".join(l["frame"]["event"].get("text", "") for l in lines[1:] if l["frame"]["event"]["kind"] == "text")
        return text, lines[-1]["frame"]

    try:
        code, lines = bridge(op="status")
        require(code == 1 and lines[0]["error"]["code"] == "unavailable", f"status without a host: {code} {lines}")
        host = Background(repo, ("host", "serve"), env)
        host.await_line("host serving ")
        code, lines = bridge(op="status")
        require(code == 0 and lines[0]["host"]["durable"], f"status: {code} {lines}")
        turn(first)
        code, lines = bridge(op="start", request_id="bridge-1", prompt="Say the first turn.")
        require(code == 0 and lines[0]["duplicate"] is False, f"start: {code} {lines}")
        run = lines[0]["run"]
        text, last = observed(run["run_id"])
        require(text == first, f"first turn observed {text!r}: {last}")
        code, lines = bridge(op="start", request_id="bridge-1", prompt="Say the first turn.")
        require(code == 0 and lines[0]["duplicate"] is True and lines[0]["run"]["run_id"] == run["run_id"],
                f"resent start was not a duplicate: {lines}")
        code, lines = bridge(op="steer", run_id=run["run_id"], request_id="bridge-steer", message="too late")
        require(code == 1 and lines[0]["error"]["code"] == "not_steerable", f"steering an ended run: {code} {lines}")
        require(server.requests == 1 and server.script is None, f"Soma saw {server.requests} request(s), want 1")
        turn(second)
        code, lines = bridge(op="start", request_id="bridge-2", prompt="Say the second turn.",
                             conversation_id=run["conversation_id"])
        require(code == 0 and lines[0]["run"]["conversation_id"] == run["conversation_id"], f"continuation: {lines}")
        text, last = observed(lines[0]["run"]["run_id"])
        require(text == second, f"second turn observed {text!r}: {last}")
        code, lines = bridge(op="list")
        require(code == 0 and lines[0]["runs"] == [], f"list after both runs ended: {lines}")
        require(server.requests == 1 and server.script is None, f"Soma saw {server.requests} request(s), want 1")
        _, stderr, code = host.finish(signal.SIGTERM)
        require(code == 0 and "host stopped" in stderr, f"host exited {code}: {stderr}")
        if server.issue is not None:
            raise server.issue
    finally:
        if host is not None and host.proc.poll() is None:
            host.finish(signal.SIGKILL)
        shutil.rmtree(home, ignore_errors=True)


def assistant_check_in(repo):
    repo.cli('assistant', 'create', 'Scout')
    assigned = repo.cli('assistant', 'assign', 'Scout', 'Investigate the fixture failure')
    responsibility = identifier(assigned.stdout, 'responsibility')
    repo.cli('assistant', 'remember', '--responsibility', responsibility, 'Scout', 'Inspect src/answer.txt')
    answer = 'The check expects fixed, but the file says broken.'

    def script():
        first = yield
        prompt = text(first['messages'][-1])
        require('Investigate the fixture failure' in prompt and 'Inspect src/answer.txt' in prompt,
                'check-in lost the objective or its memory')
        req = yield [tool('read', path=ANSWER)]
        require('broken' in text(req['messages'][-1]), 'assistant did not inspect the fixture')
        yield answer

    turn = script()
    next(turn)
    repo.server.reset(turn)
    due = datetime.now(timezone.utc) + timedelta(seconds=3)
    args = ['assistant', 'schedule', '--trigger-id', 'morning', '--at', due.isoformat(),
            '--start-within', '8s', '--timeout', '6s', responsibility]
    proc = repo.spawn([repo.binary, *args], repo.env | repo.soma)
    if repo.server.issue:
        raise repo.server.issue
    require(proc.returncode == 0 and answer in proc.stdout,
            f'check-in failed: {proc.stderr[:500]}')
    require(repo.server.requests == 2, 'expected exactly one read and one answer')
    detail = json.loads(repo.cli('read', 'assistant', 'Scout').stdout)
    work, = detail['responsibilities'][0]['work']
    require(work['id'] == 'morning' and work['outcome'] == 'completed' and work['run_id'],
            'missing attributable result after restart')
    saved = repo.cli('read', 'conversation', work['conversation_id']).stdout
    require(answer in saved and work['run_id'] in saved, 'linked conversation lost the result')


def recurring_assistant(repo):
    repo.cli('assistant', 'create', 'Scout')
    assigned = repo.cli('assistant', 'assign', 'Scout', 'Investigate the private fixture')
    rid = identifier(assigned.stdout, 'responsibility')
    repo.cli('assistant', 'repeat', '--every', '5s', '--timeout', '10s', rid)
    require(rid in repo.cli('assistant', 'repeats').stdout, 'interval not saved')
    entered, release = Event(), Event()

    def script():
        first = yield
        require('private fixture' in text(first['messages'][-1]), 'wrong responsibility')
        entered.set()
        require(release.wait(8), 'check-in not released')
        yield 'Private fixture report'

    turn = script()
    next(turn)
    repo.server.reset(turn)
    owner = Background(repo, ['assistant', 'serve'], repo.env | repo.soma)
    try:
        require(entered.wait(14), f'owner never started a check: {owner.stderr()}')
        # Do not reset the scripted provider while it still owns an active request.
        removed = repo.spawn([repo.binary, 'assistant', 'unrepeat', rid], repo.env)
        require(removed.returncode == 0, f'unrepeat failed: {removed.stderr}')
        release.set()
        completed = owner.await_line('status=completed')
        run = identifier(completed, 'run')
        require(run != 'none' and rid in completed, 'check missing its attribution')
        owner.proc.send_signal(signal.SIGINT)
        require(owner.proc.wait(10) == 0, 'owner did not stop cleanly')
        if repo.server.issue:
            raise repo.server.issue
        require(repo.server.requests == 1, 'repeated or lost investigation')
    finally:
        release.set()
        owner.finish(signal.SIGKILL)
    inbox = repo.cli('assistant', 'inbox').stdout
    require(run in inbox and 'completed' in inbox and 'private fixture' not in inbox.lower(),
            'inbox lost the run or leaked its payload')
    require(rid not in repo.cli('assistant', 'repeats').stdout, 'interval survived unrepeat')


CASES = (switch_in_place, recurring_assistant, assistant_check_in, workspace_search, edit_test_retest, cross_process_resume, removed_grant_flags,
         default_toolset, outside_path_rejected, ask_during_run, hosted_reconnect, hosted_bridge)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="path to a trusted built Callosum CLI")
    binary = parser.parse_args().binary.resolve()
    if not binary.is_file() or not os.access(binary, os.X_OK):
        parser.error(f"not an executable file: {binary}")
    failed = False
    for case in CASES:
        label = case.__name__.replace("_", "-")
        with tempfile.TemporaryDirectory(prefix="callosum-daily-") as temp, \
                SomaServer(("127.0.0.1", 0), SomaHandler) as server:
            server.reset()
            thread = Thread(target=server.serve_forever, kwargs={"poll_interval": 0.05})
            thread.start()
            try:
                case(Checkout(binary, Path(temp).resolve(), server))
            except Missing as exc:
                print(f"MISSING {label}: {exc}")
                failed = True
            except (ValueError, KeyError, TypeError, IndexError, StopIteration, OSError,
                    subprocess.TimeoutExpired) as exc:
                print(f"FAIL {label}: {exc}")
                failed = True
            else:
                print(f"PASS {label}")
            finally:
                server.shutdown()
                thread.join()
    return int(failed)


if __name__ == "__main__":
    raise SystemExit(main())
