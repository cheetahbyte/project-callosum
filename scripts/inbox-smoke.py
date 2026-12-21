#!/usr/bin/env python3
"""Prove checkout-scoped inbox discovery and result reopening with a built CLI.

One real assistant trigger uses scripted loopback Soma. Once it exits,
independent CLI processes find the saved work and open its conversation with no
provider configuration. Both temporary checkouts share the same private state.
"""

import argparse
import json
import os
from pathlib import Path
import re
import runpy
import subprocess
import tempfile
from threading import Thread

# Reuse the daily smoke's isolated environment, Git checkout and Soma v2 fixture.
fixture = runpy.run_path(str(Path(__file__).with_name("daily-smoke.py")))
Checkout = fixture["Checkout"]
SomaServer = fixture["SomaServer"]
SomaHandler = fixture["SomaHandler"]
identifier, require, text = (fixture[name] for name in ("identifier", "require", "text"))

NAME = "Scout"
OBJECTIVE = "Inspect the inbox smoke fixture."
ANSWER = "The inbox smoke investigation is complete."
TRIGGER = "inbox-smoke"


def scripted_turn():
    request = yield
    last = request["messages"][-1]
    require(last["role"] == "user" and OBJECTIVE in text(last), "trigger lost its objective")
    yield ANSWER


def read(checkout, *args):
    # Don't use Checkout.cli here: it resets the provider's request counter.
    proc = checkout.spawn([checkout.binary, "read", *args], checkout.env)
    if proc.returncode != 0:
        diagnostic = (proc.stderr.strip().splitlines() or ["no diagnostics"])[0]
        raise ValueError(f"read {' '.join(args)} exited {proc.returncode}: {diagnostic}")
    view = json.loads(proc.stdout)
    require(type(view["version"]) is int and view["version"] == 1, f"unexpected read version: {view}")
    return view


def prove(binary, root, server):
    for name in ("alpha", "beta"):
        (root / name).mkdir()
    alpha, beta = (Checkout(binary, root / name, server) for name in ("alpha", "beta"))
    beta.env["CALLOSUM_HOME"] = alpha.env["CALLOSUM_HOME"]

    assistant = identifier(alpha.cli("assistant", "create", NAME).stdout, "assistant")
    responsibility = identifier(alpha.cli("assistant", "assign", NAME, OBJECTIVE).stdout, "responsibility")
    beta.cli("assistant", "assign", NAME, "A responsibility in the other checkout.")

    script = scripted_turn()
    next(script)
    server.reset(script)
    args = ("assistant", "trigger", "--trigger-id", TRIGGER, "--timeout", "8s", responsibility)
    proc = alpha.spawn([binary, *args], alpha.env | alpha.soma)
    if server.issue is not None:
        raise server.issue
    require(proc.returncode == 0 and proc.stdout.strip() == ANSWER, f"trigger failed: {proc.stdout!r} {proc.stderr}")
    require(server.requests == 1 and server.script is None, "trigger did not complete its one scripted request")
    links = [line for line in proc.stderr.splitlines() if line.startswith(f"trigger={TRIGGER} ")]
    require(len(links) == 1, f"no unique trigger work link: {proc.stderr}")
    run, conversation = (identifier(links[0], key) for key in ("run", "conversation"))

    # The writer has exited. Follow the actual inbox link in a new process.
    inbox = read(alpha, "inbox")
    require(set(inbox) == {"version", "items"} and len(inbox["items"]) == 1, f"unexpected inbox: {inbox}")
    item = inbox["items"][0]
    utc_rfc3339 = r"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|\+00:00)"
    require(re.fullmatch(utc_rfc3339, item["triggered"]), f"triggered is not UTC RFC3339: {item['triggered']!r}")
    expected = {"assistant_id": assistant, "assistant_name": NAME, "responsibility_id": responsibility,
                "trigger_id": TRIGGER, "run_id": run, "conversation_id": conversation, "outcome": "completed",
                "live": False, "triggered": item["triggered"]}
    require(item == expected and item["live"] is False, f"unexpected inbox metadata: {item}")

    require(read(beta, "inbox") == {"version": 1, "items": []}, "another checkout can see the trigger")
    foreign = beta.spawn([binary, "read", "conversation", item["conversation_id"]], beta.env)
    require(foreign.returncode != 0 and not foreign.stdout, f"another checkout opened the result: {foreign}")
    saved = read(alpha, "conversation", item["conversation_id"])
    turns = [(t["run_id"], t["outcome"], t["answer"]) for t in saved["turns"]]
    require(saved["id"] == conversation and turns == [(run, "completed", ANSWER)], f"wrong saved result: {saved}")
    require(read(alpha, "inbox") == inbox, "a fresh inbox read lost or changed the result")
    require(server.requests == 1 and server.issue is None,
            f"offline reads contacted Soma: {server.requests} total requests, {server.issue}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path, help="path to a trusted built Callosum CLI")
    binary = parser.parse_args().binary.resolve()
    if not binary.is_file() or not os.access(binary, os.X_OK):
        parser.error(f"not an executable file: {binary}")
    try:
        with tempfile.TemporaryDirectory(prefix="callosum-inbox-") as temp, \
                SomaServer(("127.0.0.1", 0), SomaHandler) as server:
            thread = Thread(target=server.serve_forever, kwargs={"poll_interval": 0.05})
            thread.start()
            try:
                prove(binary, Path(temp).resolve(), server)
            finally:
                server.shutdown()
                thread.join()
    except (ValueError, KeyError, TypeError, IndexError, OSError, subprocess.TimeoutExpired) as exc:
        print(f"FAIL inbox: {exc}")
        return 1
    print("PASS inbox")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
