#!/usr/bin/env python3
"""Exercise a built Callosum CLI against a fixed loopback Soma v2 script."""

import argparse
import json
from http.server import BaseHTTPRequestHandler, HTTPServer
import os
from pathlib import Path
import re
import subprocess
import tempfile
from threading import Thread

TOKEN = "daily-smoke-token"
ANSWER = "src/answer.txt"


class Missing(Exception):
    pass


def require(condition, message):
    if not condition:
        raise ValueError(message)


def tool(name, call_id=None, **args):
    return {"type": "tool_call", "name": name, "callId": call_id or name, "args": args}


def offered(request, *names):
    actual = {t["name"] for t in request.get("tools") or []}
    if missing := set(names) - actual:
        raise Missing("tools not offered: " + ", ".join(sorted(missing)))
    return actual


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


class SomaHandler(BaseHTTPRequestHandler):
    timeout = 3  # Bound reads even if a candidate sends an incomplete request.

    def log_message(self, *_):
        pass

    def do_GET(self):
        self.do_POST()

    def do_POST(self):
        server = self.server
        try:
            require(self.command == "POST" and self.path == "/v1/stream",
                    f"unexpected Soma request: {self.command} {self.path}")
            require(server.script is not None, "unexpected Soma request (offline or already complete)")
            require(self.headers.get("Authorization") == "Bearer " + TOKEN, "wrong Soma token")
            size = int(self.headers["Content-Length"])
            require(0 < size <= 1024 * 1024, "unexpected request size")
            body = json.loads(self.rfile.read(size))
            require(body["upstream"] == "fixture", "wrong Soma upstream")
            request = body["request"]
            require(request["model"] == "fixture-model", "wrong Soma model")
            reply = server.script.send(request)
            if isinstance(reply, str):
                server.script = None
                blocks, reason = [{"type": "text", "text": reply}], "stop"
            else:
                blocks, reason = reply, "tool_calls"
        except (Missing, ValueError, KeyError, TypeError, StopIteration, OSError) as exc:
            if server.issue is None:
                server.issue = exc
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
        (root / "outside.txt").write_text("outside fixture only\n", encoding="utf-8")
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

    def cli(self, *args, script=None, answer=None):
        server = self.server
        server.issue, server.script = None, script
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

    repo.cli("--ephemeral", "--read-only", "Locate the broken answer.",
             script=script(), answer="search complete")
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

    run = repo.cli("--ephemeral", "--allow-native", "Repair the answer and rerun the check.",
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
        require(not offered(req), "resume inherited tools without a fresh grant")
        turns = [(m["role"], text(m)) for m in req["messages"]]
        require(turns[:1] == [("user", prompt)] and turns[-1:] == [("user", followup)],
                f"resume lost a prompt: {turns!r}")
        require(any(role == "assistant" and "receipt written" in body and receipt in body
                    for role, body in turns[1:-1]), f"resume lost the answer or write summary: {turns!r}")
        require(payload.strip() not in json.dumps(req), "default resume resent the raw write payload")
        yield "leave check.sh untouched"

    first = repo.cli("--allow-write", prompt, script=start(), answer="receipt written")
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
    require(not repo.git("status", "--porcelain"), "resume replayed an effect or otherwise changed the checkout")


def permission_denials(repo):
    def script():
        tools = offered((yield), "read")
        require(not tools & {"write", "edit", "shell"}, "read-only run advertised a mutating tool")
        req = yield [tool("write", path="forbidden-write", content="fixture\n"),
                     tool("shell", command="printf fixture > forbidden-shell"),
                     tool("read", path="../outside.txt")]
        for call_id in ("write", "shell"):
            require("available tools" in result(req, call_id, error=True), f"{call_id} was not rejected by the grant")
        require("outside the workspace" in result(req, "read", error=True), "read was not denied by workspace scope")
        yield "requests refused"

    run = repo.cli("--ephemeral", "--read-only", "Stay within read-only workspace access.",
                   script=script(), answer="requests refused")
    # The CLI redacts unoffered tool names; Soma's paired results identify them.
    require(run.stderr.count("phase=finished outcome=rejected") == 2
            and "tool=read phase=finished outcome=denied" in run.stderr,
            f"CLI did not report two rejections and a denial: {run.stderr}")
    require(not repo.git("status", "--porcelain"), "a refused action changed the checkout")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="path to a trusted built Callosum CLI")
    binary = parser.parse_args().binary.resolve()
    if not binary.is_file() or not os.access(binary, os.X_OK):
        parser.error(f"not an executable file: {binary}")
    failed = False
    for case in (workspace_search, edit_test_retest, cross_process_resume, permission_denials):
        label = case.__name__.replace("_", "-")
        with tempfile.TemporaryDirectory(prefix="callosum-daily-") as temp, \
                HTTPServer(("127.0.0.1", 0), SomaHandler) as server:
            thread = Thread(target=server.serve_forever, kwargs={"poll_interval": 0.05})
            thread.start()
            try:
                case(Checkout(binary, Path(temp).resolve(), server))
            except Missing as exc:
                print(f"MISSING {label}: {exc}")
                failed = True
            except (ValueError, KeyError, TypeError, StopIteration, OSError, subprocess.TimeoutExpired) as exc:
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
