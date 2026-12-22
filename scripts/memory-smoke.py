#!/usr/bin/env python3
"""Prove an editable memory file through a trusted CLI and loopback model."""

import argparse
import importlib.util
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from threading import Thread

sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("daily_smoke", Path(__file__).with_name("daily-smoke.py"))
daily = importlib.util.module_from_spec(spec)
spec.loader.exec_module(daily)


def memory_proof(repo, root):
    require = daily.require
    assistant = daily.identifier(repo.cli("assistant", "create", "Scout").stdout, "assistant")
    repo.cli("assistant", "create", "Other")
    responsibility = daily.identifier(repo.cli("assistant", "assign", "Scout", "Inspect the fixture").stdout, "responsibility")
    repo.cli("assistant", "remember", "Scout", "ORIGINAL_MEMORY")
    repo.cli("assistant", "remember", "Other", "OTHER_ASSISTANT_SECRET")
    path = Path(repo.cli("assistant", "memory-path", "Scout").stdout.removesuffix("\n"))
    require(path.parts[-3:] == ("assistant-chats", assistant, "MEMORY.md"), f"wrong memory path: {path}")
    require(path.read_text(encoding="utf-8") == "ORIGINAL_MEMORY\n", "memory bytes differ")

    def trigger():
        return repo.spawn([repo.binary, "assistant", "trigger", "--timeout", "8s", responsibility], repo.env | repo.soma)

    path.write_text("EDITED_MEMORY\n", encoding="utf-8")

    def script():
        request = yield
        prompt = daily.text(request["messages"][-1])
        require("EDITED_MEMORY" in prompt, "model context missing the edit")
        for value in ("ORIGINAL_MEMORY", "OTHER_ASSISTANT_SECRET"):
            require(value not in prompt, f"model context leaked {value}")
        yield "fixture complete"

    turn = script()
    next(turn)
    repo.server.reset(turn)
    proc = trigger()
    if repo.server.issue:
        raise repo.server.issue
    require(proc.returncode == 0 and proc.stdout.strip() == "fixture complete", f"trigger failed: {proc.stderr[:300]}")
    require(repo.server.requests == 1 and repo.server.script is None, "expected one scripted turn")

    path.unlink()
    repo.server.reset()
    proc = trigger()
    require(proc.returncode != 0 and str(path) in proc.stderr, f"missing file was not reported: {proc.stderr[:300]}")
    require(repo.server.requests == 0, "a turn without its memory reached the model")
    require("problem=" in repo.cli("assistant", "status", "Scout").stdout, "status hides the missing file")
    require(repo.cli("assistant", "migrate-files").stdout == "migrated=0\n", "a new assistant needed migration")
    require(not repo.git("status", "--porcelain"), "memory proof changed the checkout")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="path to a trusted built Callosum CLI")
    binary = parser.parse_args().binary.resolve()
    if not binary.is_file() or not os.access(binary, os.X_OK):
        parser.error(f"not an executable file: {binary}")
    with tempfile.TemporaryDirectory(prefix="callosum-memory-") as temp, \
            daily.SomaServer(("127.0.0.1", 0), daily.SomaHandler) as server:
        server.reset()
        thread = Thread(target=server.serve_forever, kwargs={"poll_interval": 0.05})
        thread.start()
        try:
            memory_proof(daily.Checkout(binary, Path(temp).resolve(), server), Path(temp).resolve())
        except (daily.Missing, ValueError, KeyError, TypeError, IndexError, StopIteration, OSError,
                subprocess.TimeoutExpired) as exc:
            print(f"FAIL memory: {exc}")
            return 1
        finally:
            server.shutdown()
            thread.join()
    print("PASS memory")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
