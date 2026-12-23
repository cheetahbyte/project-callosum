#!/usr/bin/env python3
"""Check a built .app with disposable data and the headless desktop fixture."""

import argparse
import json
import os
from pathlib import Path
import plistlib
import subprocess
import sys
import tempfile


def require(condition, message):
    if not condition:
        raise AssertionError(message)


def run(args, cwd, env, timeout=60):
    result = subprocess.run(args, cwd=cwd, env=env, stdin=subprocess.DEVNULL,
                            capture_output=True, text=True, timeout=timeout)
    require(result.returncode == 0,
            f"{args[0]} exited {result.returncode}:\n{result.stderr}{result.stdout}")
    return result.stdout


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("app", type=Path, help="path to Callosum.app")
    args = parser.parse_args()
    app = args.app.resolve(strict=True)
    require(app.is_dir() and app.suffix == ".app", "expected an .app directory")
    # Never attempt to execute a helper in a malformed or unsigned bundle.
    run(["/usr/bin/codesign", "--verify", "--deep", "--strict", str(app)],
        app.parent, {"PATH": os.defpath}, timeout=15)
    contents = app / "Contents"
    with (contents / "Info.plist").open("rb") as f:
        info = plistlib.load(f)
    require(info.get("CFBundleExecutable") == "CallosumDesktop", "incorrect bundle executable")
    binaries = contents / "MacOS"
    for name in ("CallosumDesktop", "callosum", "callosum-review"):
        path = binaries / name
        require(not path.is_symlink() and path.is_file() and os.access(path, os.X_OK), f"missing executable: {path}")
    alias = binaries / "callosum-computer"
    require(alias.is_symlink() and os.readlink(alias) == "callosum",
            "legacy Computer path must be a relative symlink to callosum")
    callosum, review = binaries / "callosum", binaries / "callosum-review"
    repo = Path(__file__).resolve().parent.parent

    with tempfile.TemporaryDirectory(prefix="callosum-package-smoke-") as temporary:
        root = Path(temporary).resolve()
        home = root / "home"
        home.mkdir()
        checkout = root / "checkout"
        checkout.mkdir()
        env = {"HOME": str(home), "CALLOSUM_HOME": str(root / "state"),
               "PATH": os.environ.get("PATH", os.defpath), "LANG": "C",
               "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull,
               "GIT_TERMINAL_PROMPT": "0", "PYTHONWARNINGS": "error"}
        # Preserve toolchain selection, not credentials or user configuration.
        for key in ("DEVELOPER_DIR", "SDKROOT", "TMPDIR"):
            if key in os.environ:
                env[key] = os.environ[key]
        run(["git", "init", "-q", "--template=", "-b", "main"], checkout, env)
        tracked = checkout / "note.txt"
        tracked.write_text("before\n", encoding="utf-8")
        run(["git", "add", "note.txt"], checkout, env)
        run(["git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
             "commit", "-qm", "Seed"], checkout, env)
        tracked.write_text("after\n", encoding="utf-8")

        help_text = run([str(callosum), "computer", "hub", "--help"], checkout, env)
        require("callosum computer hub serve" in help_text, "missing unified Computer CLI")
        require(run([str(alias), "runtime", "--help"], checkout, env) == help_text,
                "legacy Computer path did not dispatch legacy hub arguments")

        missing = json.loads(run([str(callosum), "read", "readiness"], checkout, env, timeout=10))
        require(missing == {"version": 1, "configured": False,
                            "missing": ["SOMA_URL", "SOMA_TOKEN", "SOMA_UPSTREAM", "SOMA_MODEL"],
                            "model": "", "upstream": ""}, f"unexpected offline readiness: {missing}")
        configured_env = env | {"SOMA_URL": "http://127.0.0.1:9", "SOMA_TOKEN": "synthetic-token",
                                "SOMA_UPSTREAM": "fixture", "SOMA_MODEL": "fixture-model"}
        configured = json.loads(run([str(callosum), "read", "readiness"], checkout, configured_env, timeout=10))
        require(configured == {"version": 1, "configured": True, "missing": [],
                               "model": "fixture-model", "upstream": "fixture"},
                f"unexpected configured readiness: {configured}")
        require(not (root / "state").exists(), "readiness created runtime state")

        snapshot = json.loads(run([str(review), "--cwd", str(checkout)], checkout, env))
        require(Path(snapshot["root"]).resolve() == checkout, "review inspected the wrong checkout")
        files = snapshot["files"]
        require(len(files) == 1 and files[0]["path"] == "note.txt" and
                "before" in files[0]["diff"] and "after" in files[0]["diff"],
                "review did not report the fixture change")
        # This existing fixture uses only a synthetic loopback provider, and invokes
        # the Swift model headlessly; neither bundled GUI nor live inference runs.
        run([sys.executable, str(repo / "scripts/desktop-e2e.py"), str(callosum), str(review)],
            repo, env, timeout=1900)
        print("PASS packaged desktop: layout, offline readiness, review and headless end-to-end")


if __name__ == "__main__":
    try:
        main()
    except (AssertionError, OSError, ValueError, KeyError, subprocess.TimeoutExpired) as exc:
        print(f"FAIL {exc}", file=sys.stderr)
        sys.exit(1)
