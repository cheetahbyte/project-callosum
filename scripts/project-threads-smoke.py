#!/usr/bin/env python3
"""Prove project thread discovery and routing with a synthetic loopback provider."""

import argparse
from datetime import datetime
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
from threading import Thread

spec = importlib.util.spec_from_file_location("daily_smoke", Path(__file__).with_name("daily-smoke.py"))
daily = importlib.util.module_from_spec(spec)
spec.loader.exec_module(daily)


def run(binary):
    with tempfile.TemporaryDirectory(prefix="threads-smoke-", dir=Path.cwd()) as temp, \
            daily.SomaServer(("127.0.0.1", 0), daily.SomaHandler) as server:
        server.reset()
        worker = Thread(target=server.serve_forever, kwargs={"poll_interval": 0.05})
        worker.start()
        try:
            repo = daily.Checkout(binary, Path(temp).resolve(), server)
            root = repo.path.resolve()
            linked = root.parent / "linked"
            repo.git("worktree", "add", "--detach", str(linked))
            unrelated = root.parent / "unrelated"
            unrelated.mkdir()
            repo.spawn(["git", "init", "-q", "--template=", str(unrelated)], repo.env).check_returncode()

            def cli_at(path, *args, script=None, answer=None):
                repo.path = path
                return repo.cli(*args, script=script, answer=answer)

            def reply(answer):
                yield
                yield answer

            # Side requests are dispatched by the fixture when the child brief is the last user message.
            child_prompt = "Inspect the delegated fixture"
            def parent():
                daily.offered((yield), "delegate")
                req = yield [daily.tool("delegate", brief=child_prompt)]
                accepted = daily.result(req, "delegate")
                daily.require(accepted.get("child_run_id"), "delegation was not accepted")
                # A child can settle before, during or after the second request.
                # A final reply without the notice yields; the next request must carry it.
                notice = "[Callosum delegated result: child run " + accepted["child_run_id"]
                if not any(daily.text(m).startswith(notice) for m in req["messages"]):
                    req = yield daily.YieldingReply("Waiting for the child.")
                daily.require(any(daily.text(m).startswith(notice) for m in req["messages"]),
                              "parent never received its delegated result")
                yield "parent answer"

            parent_script, child_script = parent(), reply("child answer")
            server.reset(parent_script, side=(child_prompt, child_script))
            next(parent_script)
            proc = repo.spawn([binary, "--timeout", "8s", "Root conversation"], repo.env | repo.soma)
            if server.issue:
                raise server.issue
            daily.require(proc.returncode == 0, f"delegated run failed: {proc.stderr}")
            daily.require(server.side is None and server.script is None, "parent or child did not finish")
            root_id = daily.identifier(proc.stderr, "conversation")
            conversations = json.loads(cli_at(root, "read", "conversations").stdout)["conversations"]
            child_ids = {item["id"] for item in conversations} - {root_id}
            daily.require(len(child_ids) == 1, f"expected one real delegated conversation: {conversations}")
            child_id, = child_ids
            second = cli_at(linked, "Linked conversation", script=reply("linked answer"), answer="linked answer")
            linked_id = daily.identifier(second.stderr, "conversation")
            other = cli_at(unrelated, "Unrelated conversation", script=reply("unrelated answer"), answer="unrelated answer")
            other_id = daily.identifier(other.stderr, "conversation")

            expected = {root_id: (str(root), "Root conversation"), linked_id: (str(linked.resolve()), "Linked conversation")}
            for path in (root, linked):
                view = json.loads(cli_at(path, "read", "threads").stdout)
                daily.require(view.get("version") == 1 and isinstance(view.get("threads"), list), f"invalid threads view: {view}")
                threads = view["threads"]
                daily.require({t["id"] for t in threads} == set(expected) and len(threads) == 2,
                              f"wrong project threads (child {child_id}, unrelated {other_id}): {threads}")
                dates = []
                for item in threads:
                    workspace, title = expected[item["id"]]
                    daily.require(item["workspace"] == workspace and item["title"] == title and item["state"],
                                  f"wrong thread metadata: {item}")
                    daily.require(item["updated"].endswith("Z"), f"timestamp not UTC: {item}")
                    dates.append(datetime.fromisoformat(item["updated"].replace("Z", "+00:00")))
                    detail = cli_at(Path(item["workspace"]), "read", "conversation", item["id"]).stdout
                    daily.require(title in detail, f"thread did not route to its original checkout: {item}")
                    wrong = linked if item["id"] == root_id else root
                    repo.path = wrong
                    rejected = repo.raw("read", "conversation", item["id"])
                    daily.require(rejected.returncode != 0, f"conversation readable from wrong checkout: {item}")
                daily.require(dates == sorted(dates, reverse=True), "threads are not newest first")
            other_view = json.loads(cli_at(unrelated, "read", "threads").stdout)
            daily.require([t["id"] for t in other_view["threads"]] == [other_id], "unrelated project leaked threads")
            print("PASS project-threads")
        finally:
            server.shutdown()
            worker.join()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="path to a trusted built Callosum CLI")
    binary = parser.parse_args().binary.resolve()
    if not binary.is_file() or not os.access(binary, os.X_OK):
        parser.error(f"not an executable file: {binary}")
    try:
        run(str(binary))
    except (daily.Missing, ValueError, KeyError, TypeError, IndexError, StopIteration, OSError,
            subprocess.SubprocessError) as exc:
        print(f"FAIL project-threads: {exc}")
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
