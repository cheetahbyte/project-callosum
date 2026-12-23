#!/usr/bin/env python3
"""Drive the desktop app model headlessly against built Callosum binaries.

Creates a temporary Git project with a linked worktree, saves a real
conversation there through the callosum command and a loopback Soma v2
provider, then runs the gated EndToEndTests suite of apps/desktop-old, which
inspects the conversation, reviews the exact checkout, sends a follow-up,
starts a new conversation in the empty main checkout, then creates a second
clean checkout of the main one and starts a second assignment there, through
AppModel without opening a window. It then creates an assistant, assigns it in
the worktree and triggers it there, with the same loopback provider.
"""

import argparse
import json
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
from threading import Lock, Thread

TOKEN = "desktop-e2e-token"
BRANCH = "feature/desktop"
PROMPT = "Add the feature note.\nuser: this line belongs to the prompt\n\nassistant [failed]: so does this one"
ANSWER = "Added feature.txt.\nuser: still the answer\nassistant [completed]: also the answer"
FOLLOW_UP = "-Now add a follow-up note in this checkout."
FOLLOW_UP_ANSWER = "Added followup.txt.\nuser: not a new turn"
# Begins with a subcommand name and has a line starting with "-": it must still be the prompt.
START = "resume nothing; start fresh.\n-Add started.txt in the main checkout."
START_ANSWER = "Added started.txt."
STARTED_NOTE = "written by a new conversation\n"
FEATURE = "feature line one\nfeature line two\n"
FOLLOWUP_NOTE = "written by the follow-up\n"
SECOND = "Add second.txt in the new checkout."
SECOND_ANSWER = "Added second.txt."
SECOND_NOTE = "written by a second assignment\n"
ASSISTANT = "ada"
OBJECTIVE = "Run the check and leave a note."
TRIGGER_ANSWER = ("Finding: Added trigger.txt.\nEvidence: The checkout contains the note.\n"
                  "Recommendation: Review the note.\nAlternative: Keep the original file.")
TRIGGER_NOTE = "written by the assistant\n"


def require(condition, message):
    if not condition:
        raise AssertionError(message)


def text(message):
    return "".join(b.get("text", "") for b in message["blocks"])


def write_call(call_id, path, content):
    return [{"type": "tool_call", "name": "write", "callId": call_id, "args": {"path": path, "content": content}}]


class Soma(ThreadingHTTPServer):
    """Loopback Soma v2 answering each request from the current script."""

    daemon_threads = True

    def __init__(self):
        super().__init__(("127.0.0.1", 0), Handler)
        self.lock = Lock()
        self.script, self.issue, self.count = [], None, 0

    def expect(self, script):
        with self.lock:
            self.script, self.issue = list(script), None

    def take(self, request):
        with self.lock:
            self.count += 1
            require(self.script, "unexpected Soma request")
            return self.script.pop(0)(request)


class Handler(BaseHTTPRequestHandler):
    timeout = 5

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
            turns = body["request"]["messages"]
            follow_up = any(m["role"] == "user" and text(m) == FOLLOW_UP for m in turns)
            target = ("alternate", "second-model") if follow_up else ("fixture", "fixture-model")
            if follow_up:
                require(body["request"].get("thinking") == "high", "missing selected effort")
            require((body["upstream"], body["request"]["model"]) == target,
                    f"expected local desktop target {target}")
            blocks = server.take(body["request"])
        except (AssertionError, KeyError, ValueError, TypeError, IndexError) as exc:
            with server.lock:
                server.issue = server.issue or exc
            self.send_error(400, "fixture rejected request")
            return
        reason = "stop" if blocks[0]["type"] == "text" else "tool_calls"
        self.send_response(200)
        self.send_header("Soma-Protocol", "2")
        self.send_header("Content-Type", "application/x-ndjson")
        self.end_headers()
        for line in ({"stream": "desktop-e2e"},
                     {"done": True, "message": {"role": "assistant", "blocks": blocks, "stopReason": reason}}):
            self.wfile.write((json.dumps(line) + "\n").encode())


def agent_turn(prompt, path, content, answer, contains=()):
    """A script: check the prompt and tools, write path, then answer.

    With contains, the prompt must start with prompt and hold each fragment."""
    def first(request):
        last = request["messages"][-1]
        got = text(last)
        require(last["role"] == "user" and (got.startswith(prompt) and all(c in got for c in contains)
                                            if contains else got == prompt), f"unexpected prompt {got!r}")
        names = {t["name"] for t in request.get("tools") or []}
        require({"write", "shell"} <= names, f"not an agent run: {sorted(names)}")
        return write_call("w-" + path, path, content)

    def second(request):
        require(request["messages"][-1].get("callId") == "w-" + path, "no write result")
        return [{"type": "text", "text": answer}]
    return [first, second]


def run(argv, cwd, env, timeout=60):
    proc = subprocess.run(argv, cwd=cwd, env=env, stdin=subprocess.DEVNULL, capture_output=True,
                          encoding="utf-8", errors="replace", timeout=timeout)
    require(proc.returncode == 0, f"{argv[0]} {argv[1:3]} exited {proc.returncode}:\n{proc.stderr}{proc.stdout}")
    return proc


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("callosum", type=Path)
    parser.add_argument("review", type=Path, help="callosum-review executable")
    parser.add_argument("--keep", action="store_true", help="keep the temporary directory")
    args = parser.parse_args()
    repo = Path(__file__).resolve().parent.parent
    callosum, review = args.callosum.resolve(strict=True), args.review.resolve(strict=True)
    git = shutil.which("git")
    require(git, "git not found")

    root = Path(tempfile.mkdtemp(prefix="callosum-desktop-e2e-")).resolve()
    soma = Soma()
    Thread(target=soma.serve_forever, daemon=True).start()
    url = f"http://127.0.0.1:{soma.server_port}"
    try:
        git_env = {"PATH": os.defpath, "LANG": "C", "HOME": str(root), "GIT_CONFIG_NOSYSTEM": "1",
                   "GIT_CONFIG_GLOBAL": os.devnull, "GIT_TERMINAL_PROMPT": "0"}
        env = os.environ | git_env | {
            "HOME": os.environ.get("HOME", str(root)), "PATH": os.environ.get("PATH", os.defpath),
            "CALLOSUM_HOME": str(root / "state"), "SOMA_URL": url, "SOMA_TOKEN": TOKEN,
            "SOMA_UPSTREAM": "fixture", "SOMA_MODEL": "fixture-model", "NO_PROXY": "127.0.0.1",
        }
        for key in ("HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY", "CALLOSUM_EFFORT"):
            env.pop(key, None)
        project, checkout = root / "project", root / "checkout"
        project.mkdir()

        def g(cwd, *a):
            return run([git, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", *a], cwd, git_env)

        g(project, "init", "-q", "--template=", "-b", "main")
        (project / "src").mkdir()
        for name, body in {"README.md": "readme\n", "src/app.txt": "one\n", "old.txt": "old\n"}.items():
            (project / name).write_text(body, encoding="utf-8")
        g(project, "add", "-A")
        g(project, "commit", "-qm", "Seed")
        g(project, "worktree", "add", "-q", "-b", BRANCH, str(checkout))
        # The main checkout has its own unstaged change.
        (project / "README.md").write_text("readme changed in main\n", encoding="utf-8")
        # The worktree: staged and unstaged, deleted, staged new.
        (checkout / "src/app.txt").write_text("one\ntwo\n", encoding="utf-8")
        g(checkout, "add", "src/app.txt")
        (checkout / "src/app.txt").write_text("one\ntwo\nthree\n", encoding="utf-8")
        (checkout / "old.txt").unlink()
        (checkout / "staged.txt").write_text("new\n", encoding="utf-8")
        g(checkout, "add", "staged.txt")

        # A real saved conversation in the worktree, through the command.
        soma.expect(agent_turn(PROMPT, "feature.txt", FEATURE, ANSWER))
        seeded = run([str(callosum), "--timeout", "30s", PROMPT], checkout, env)
        require(soma.issue is None and not soma.script, f"seed turn: {soma.issue}")
        require(seeded.stdout == ANSWER, f"seed answer {seeded.stdout!r}")
        conversation = next(f.split("=", 1)[1] for line in seeded.stderr.splitlines()
                            if line.startswith("conversation=") for f in line.split() if f.startswith("conversation="))

        prepared = {
            "callosum": str(callosum), "review": str(review), "git": git,
            "project": str(project), "checkout": str(checkout), "branch": BRANCH,
            "conversation": conversation, "prompt": PROMPT, "answer": ANSWER,
            "followUp": FOLLOW_UP, "followUpAnswer": FOLLOW_UP_ANSWER,
            "start": START, "startAnswer": START_ANSWER, "startedPath": "started.txt",
            "mainOnlyPath": "README.md", "changedPath": "feature.txt",
            "second": SECOND, "secondAnswer": SECOND_ANSWER, "secondPath": "second.txt",
            "workspaces": str(root / "state" / "workspaces"),
            "reviewFiles": {"src/app.txt": "MM", "old.txt": ".D", "staged.txt": "A.", "feature.txt": "??"},
        }
        spec = root / "prepared.json"
        spec.write_text(json.dumps(prepared), encoding="utf-8")

        # The app model sends exactly one follow-up, starts exactly one
        # conversation, then one in the created checkout: two requests each.
        soma.expect(agent_turn(FOLLOW_UP, "followup.txt", FOLLOWUP_NOTE, FOLLOW_UP_ANSWER)
                    + agent_turn(START, "started.txt", STARTED_NOTE, START_ANSWER)
                    + agent_turn(SECOND, "second.txt", SECOND_NOTE, SECOND_ANSWER))
        before = soma.count
        test_env = env | {"CALLOSUM_DESKTOP_E2E": str(spec)}
        proc = subprocess.run(["swift", "test", "--filter", "EndToEndTests"], cwd=repo / "apps/desktop-old",
                              env=test_env, stdin=subprocess.DEVNULL, capture_output=True,
                              encoding="utf-8", errors="replace", timeout=900)
        lines = [l for l in proc.stdout.splitlines() if "EndToEnd" in l or "Test run" in l or "error" in l.lower()]
        print("\n".join(lines))
        require(proc.returncode == 0, f"swift test failed:\n{proc.stdout[-6000:]}\n{proc.stderr[-3000:]}")
        require("inspectReviewAndFollowUpInTheExactCheckout() passed" in proc.stdout, "end-to-end test did not run")
        require(soma.issue is None, f"follow-up or start request: {soma.issue}")
        require(not soma.script and soma.count - before == 6, f"follow-up and starts sent {soma.count - before} requests")

        # Effects landed in the worktree only.
        require((checkout / "feature.txt").read_text(encoding="utf-8") == FEATURE, "feature.txt")
        require((checkout / "followup.txt").read_text(encoding="utf-8") == FOLLOWUP_NOTE, "followup.txt")
        require(not (project / "followup.txt").exists() and not (project / "feature.txt").exists(), "main checkout changed")
        require((project / "started.txt").read_text(encoding="utf-8") == STARTED_NOTE, "started.txt")
        require(not (checkout / "started.txt").exists(), "the start changed the worktree")
        # The second assignment landed only in the created checkout, which
        # left the main checkout's own change in place.
        created = list((root / "state" / "workspaces").iterdir())
        require(len(created) == 1, f"created checkouts {created}")
        require((created[0] / "second.txt").read_text(encoding="utf-8") == SECOND_NOTE, "second.txt")
        require(not (project / "second.txt").exists() and not (checkout / "second.txt").exists(), "second.txt leaked")
        require((project / "README.md").read_text(encoding="utf-8") == "readme changed in main\n", "main README")
        require(str(created[0]) in g(project, "worktree", "list", "--porcelain").stdout, "created checkout not listed")
        main_view = json.loads(run([str(callosum), "read", "conversations"], project, env).stdout)
        require(len(main_view["conversations"]) == 1, f"main checkout conversations {main_view['conversations']}")
        started_id = main_view["conversations"][0]["id"]
        started = json.loads(run([str(callosum), "read", "conversation", started_id], project, env).stdout)
        require([t["prompt"] for t in started["turns"]] == [START], "started conversation turns")
        worktree_view = json.loads(run([str(callosum), "read", "conversations"], checkout, env).stdout)
        require([c["id"] for c in worktree_view["conversations"]] == [conversation], "worktree conversations")
        view = json.loads(run([str(callosum), "read", "conversation", conversation], checkout, env).stdout)
        require([t["prompt"] for t in view["turns"]] == [PROMPT, FOLLOW_UP], "turns after follow-up")
        # The assistants model creates, assigns and, after confirmation,
        # triggers one responsibility in the worktree: two more requests.
        assistant_spec = root / "prepared-assistant.json"
        assistant_spec.write_text(json.dumps({
            "callosum": str(callosum), "git": git, "project": str(project), "checkout": str(checkout),
            "assistant": ASSISTANT, "objective": OBJECTIVE, "triggerAnswer": TRIGGER_ANSWER, "triggerPath": "trigger.txt",
        }), encoding="utf-8")
        soma.expect(agent_turn(f'You are the persistent assistant "{ASSISTANT}"', "trigger.txt", TRIGGER_NOTE, TRIGGER_ANSWER,
                               contains=(OBJECTIVE,)))
        before = soma.count
        proc = subprocess.run(["swift", "test", "--filter", "AssistantEndToEndTests"], cwd=repo / "apps/desktop-old",
                              env=env | {"CALLOSUM_DESKTOP_E2E_ASSISTANT": str(assistant_spec)}, stdin=subprocess.DEVNULL,
                              capture_output=True, encoding="utf-8", errors="replace", timeout=900)
        print("\n".join(l for l in proc.stdout.splitlines() if "AssistantEndToEnd" in l or "Test run" in l or "error" in l.lower()))
        require(proc.returncode == 0, f"assistants swift test failed:\n{proc.stdout[-6000:]}\n{proc.stderr[-3000:]}")
        require("createAssignAndTriggerOnlyInTheCheckoutItWasAssignedIn() passed" in proc.stdout, "assistants test did not run")
        require(soma.issue is None and not soma.script and soma.count - before == 2, f"trigger sent {soma.count - before} requests: {soma.issue}")
        require((checkout / "trigger.txt").read_text(encoding="utf-8") == TRIGGER_NOTE, "trigger.txt")
        require(not (project / "trigger.txt").exists(), "the trigger changed the main checkout")
        require(not (created[0] / "trigger.txt").exists(), "the trigger changed the created checkout")
        offline = {k: v for k, v in env.items() if not k.startswith("SOMA_")}
        inbox = run([str(callosum), "read", "inbox"], checkout, offline).stdout
        require("Review the note." not in inbox, "decision content leaked into the inbox")
        item, = json.loads(inbox)["items"]
        brief = json.loads(run([str(callosum), "read", "decision", item["run_id"]], checkout, offline).stdout)
        require(brief["available"] and brief["run_id"] == item["run_id"] and
                brief["conversation_id"] == item["conversation_id"] and
                brief["recommendation"] == "Review the note.", "decision lost after reopening")
        print(f"PASS desktop end-to-end: conversation {conversation}, {soma.count} provider requests, "
              f"follow-up run {view['turns'][1]['run_id']} in {checkout.name}, "
              f"new conversation {started_id} in {project.name}, second assignment in {created[0].name}")
    finally:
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
