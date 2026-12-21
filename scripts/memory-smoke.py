#!/usr/bin/env python3
"""Prove editable scoped memory through a trusted CLI and loopback model."""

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
    vault = root / "vault with spaces"
    vault.mkdir()
    repo.env["CALLOSUM_MEMORY_DIR"] = str(vault)
    assistant = daily.identifier(repo.cli("assistant", "create", "Scout").stdout, "assistant")
    repo.cli("assistant", "create", "Other")
    responsibility = daily.identifier(repo.cli("assistant", "assign", "Scout", "Inspect the fixture").stdout, "responsibility")
    other = daily.identifier(repo.cli("assistant", "assign", "Scout", "Inspect another fixture").stdout, "responsibility")

    def remember(name, value, scope=None):
        flags = ("--responsibility", scope) if scope else ()
        return daily.identifier(repo.cli("assistant", "remember", *flags, name, value).stdout, "memory")

    general = remember("Scout", "ORIGINAL_GENERAL")
    scoped = remember("Scout", "ORIGINAL_SCOPED", responsibility)
    remember("Scout", "OTHER_RESPONSIBILITY_SECRET", other)
    remember("Other", "OTHER_ASSISTANT_SECRET")

    def path(memory, expected):
        output = repo.cli("assistant", "memory-path", memory).stdout
        require(output == str(expected) + "\n", f"wrong memory path output: {output!r}")
        return expected

    general_path = path(general, vault / assistant / (general + ".md"))
    scoped_path = path(scoped, vault / assistant / "responsibilities" / responsibility / (scoped + ".md"))
    require(general_path.read_text(encoding="utf-8") == "ORIGINAL_GENERAL", "general note bytes differ")
    require(scoped_path.read_text(encoding="utf-8") == "ORIGINAL_SCOPED", "scoped note bytes differ")
    general_path.write_text("EDITED_GENERAL\n", encoding="utf-8")
    scoped_path.write_text("EDITED_SCOPED\n", encoding="utf-8")
    (vault / "unrelated.md").write_text("UNRELATED_FILE_SECRET\n", encoding="utf-8")
    status = repo.cli("assistant", "status", "Scout").stdout
    require("EDITED_GENERAL" in status and "EDITED_SCOPED" in status and "ORIGINAL_GENERAL" not in status,
            "inspection did not read edited memory")

    def trigger(present, absent):
        def script():
            request = yield
            prompt = daily.text(request["messages"][-1])
            for value in present:
                require(value in prompt, f"model context missing {value}")
            for value in absent:
                require(value not in prompt, f"model context leaked {value}")
            yield "fixture complete"
        turn = script()
        next(turn)
        repo.server.reset(turn)
        proc = repo.spawn([repo.binary, "assistant", "trigger", "--timeout", "8s", responsibility],
                          repo.env | repo.soma)
        if repo.server.issue:
            raise repo.server.issue
        require(proc.returncode == 0 and proc.stdout.strip() == "fixture complete",
                f"trigger failed: exit {proc.returncode}")
        require(repo.server.requests == 1 and repo.server.script is None, "expected one scripted turn")

    excluded = ["ORIGINAL_GENERAL", "ORIGINAL_SCOPED", "OTHER_RESPONSIBILITY_SECRET",
                "OTHER_ASSISTANT_SECRET", "UNRELATED_FILE_SECRET"]
    trigger(["EDITED_GENERAL", "EDITED_SCOPED"], excluded)
    repo.cli("assistant", "forget", scoped)
    require(not scoped_path.exists(), "forgotten note remains")
    status = repo.cli("assistant", "status", "Scout").stdout
    require("EDITED_SCOPED" not in status and scoped in status, "forget did not leave a payload-free tombstone")
    trigger(["EDITED_GENERAL"], excluded + ["EDITED_SCOPED"])
    require(repo.cli("assistant", "migrate-memory").stdout == "migrated=0\n", "fresh store migration was not empty")
    require(repo.cli("assistant", "migrate-memory").stdout == "migrated=0\n", "migration is not repeatable")
    wrong = root / "different vault"
    wrong.mkdir()
    proc = repo.spawn([repo.binary, "assistant", "status", "Scout"], repo.env | {"CALLOSUM_MEMORY_DIR": str(wrong)})
    require(proc.returncode != 0 and "EDITED_GENERAL" not in proc.stdout + proc.stderr,
            "wrong root was accepted or disclosed memory")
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
