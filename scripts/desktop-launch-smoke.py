#!/usr/bin/env python3
"""Exercise the Fish launcher with a temporary bundle and HOME, never a GUI."""

import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


LAUNCHER = Path(__file__).resolve().with_name("desktop.fish")
INHERITED = {
    "SOMA_URL": "https://inherited.invalid",
    "SOMA_TOKEN": "synthetic-inherited-token",
    "SOMA_UPSTREAM": "inherited-upstream",
    "SOMA_MODEL": "inherited-model",
    "CALLOSUM_BIN": "/fixture/custom-cli",
}
AXON = {
    "url": "http://127.0.0.1:12345/soma",
    "token": "synthetic-axon-token",
}


class DesktopLaunchTest(unittest.TestCase):
    def setUp(self):
        fixture = tempfile.TemporaryDirectory(prefix="callosum launch ")
        self.addCleanup(fixture.cleanup)
        root = Path(fixture.name)
        self.home = root / "home"
        self.home.mkdir()
        self.bin = root / "bin"
        self.bin.mkdir()
        checkout = root / "checkout"
        self.launcher = checkout / "scripts" / LAUNCHER.name
        self.launcher.parent.mkdir(parents=True)
        shutil.copyfile(LAUNCHER, self.launcher)
        self.builder = self.launcher.with_name("build-desktop.sh")
        self.install_builder("exit 0")
        self.receiver = checkout / "apps/desktop-old/.build/Callosum.app/Contents/MacOS/CallosumDesktop"
        self.receiver.parent.mkdir(parents=True)
        self.started = root / "receiver-started"
        self.env = {
            "HOME": str(self.home),
            "XDG_CONFIG_HOME": str(self.home / "config"),
            "XDG_DATA_HOME": str(self.home / "data"),
            "PATH": str(self.bin),
            "SMOKE_PYTHON": sys.executable,
            "SMOKE_STARTED": str(self.started),
            **INHERITED,
        }

    def install_builder(self, script):
        self.builder.write_text(f"#!/bin/sh\n{script}\n", encoding="utf-8")
        self.builder.chmod(0o700)

    def install_receiver(self, expected):
        self.receiver.write_text(
            "#!/bin/sh\n"
            "exec \"$SMOKE_PYTHON\" -I - \"$@\" <<'PY'\n"
            "import os, sys\n"
            'with open(os.environ["SMOKE_STARTED"], "w"):\n'
            "    pass\n"
            f"expected = {expected!r}\n"
            "if len(sys.argv) != 1 or any(os.environ.get(k) != v for k, v in expected.items()):\n"
            "    sys.exit(99)\n"
            "sys.exit(42)\n"
            "PY\n",
            encoding="utf-8",
        )
        self.receiver.chmod(0o700)

    def enable_jq(self):
        (self.bin / "jq").symlink_to(JQ)

    def write_connection(self, contents):
        connection = self.home / ".axon" / "connection.json"
        connection.parent.mkdir(exist_ok=True)
        connection.write_text(contents, encoding="utf-8")

    def launch(self, *args):
        result = subprocess.run(
            [FISH, "--no-config", str(self.launcher), *args],
            cwd=self.home, env=self.env, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
            timeout=10, check=False,
        )
        for token in (INHERITED["SOMA_TOKEN"], AXON["token"]):
            self.assertFalse(token.encode() in result.stdout + result.stderr, "launcher printed a token")
        return result

    def test_default_launch_inherits_settings_without_a_connection(self):
        self.install_receiver(INHERITED)
        self.assertEqual(self.launch().returncode, 42)
        self.assertTrue(self.started.is_file())

    def test_default_launch_ignores_an_existing_axon_connection(self):
        self.enable_jq()
        self.write_connection(json.dumps(AXON))
        self.install_receiver(INHERITED)
        self.assertEqual(self.launch().returncode, 42)
        self.assertTrue(self.started.is_file())

    def test_axon_only_overrides_connection(self):
        self.enable_jq()
        self.env["fish_trace"] = "1"
        for url in (AXON["url"], "https://axon.invalid/soma/v2", "http://[::1]:12345"):
            with self.subTest(url=url):
                self.write_connection(json.dumps({**AXON, "url": url}))
                self.install_receiver({
                    **INHERITED,
                    "SOMA_URL": url,
                    "SOMA_TOKEN": AXON["token"],
                })
                self.assertEqual(self.launch("--axon").returncode, 42)
                self.assertTrue(self.started.is_file())

    def test_axon_leaves_unset_targets_for_config_or_composer(self):
        self.enable_jq()
        self.write_connection(json.dumps(AXON))
        self.env.pop("SOMA_MODEL")
        self.env.pop("SOMA_UPSTREAM")
        self.install_receiver({"SOMA_URL": AXON["url"], "SOMA_TOKEN": AXON["token"],
                               "SOMA_MODEL": None, "SOMA_UPSTREAM": None})
        self.assertEqual(self.launch("--axon").returncode, 42)

    def test_debug_axon_uses_incremental_product_without_packaging(self):
        self.enable_jq()
        self.write_connection(json.dumps(AXON))
        self.install_builder("exit 1")
        self.receiver = self.launcher.parents[1] / "apps/desktop-old/.build/debug/CallosumDesktop"
        self.receiver.parent.mkdir()
        self.install_receiver({"SOMA_URL": AXON["url"], "SOMA_TOKEN": AXON["token"]})
        self.assertEqual(self.launch("--debug", "--axon").returncode, 42)

    def test_bad_arguments_do_not_start_the_app(self):
        self.install_receiver(INHERITED)
        for args in [("--typo",), ("--axon", "extra")]:
            with self.subTest(args=args):
                result = self.launch(*args)
                self.assertEqual(result.returncode, 2)
                self.assertIn(b"Usage:", result.stderr)
                self.assertFalse(self.started.exists())

    def test_launch_builds_a_missing_bundle(self):
        self.install_receiver(INHERITED)
        staged = self.receiver.with_name("staged")
        self.receiver.rename(staged)
        self.install_builder(f'/bin/mv "{staged}" "{self.receiver}"')
        self.assertEqual(self.launch().returncode, 42)
        self.assertTrue(self.started.is_file())

    def test_failed_build_does_not_launch_an_existing_bundle(self):
        self.install_receiver(INHERITED)
        self.install_builder("exit 71")
        self.assertEqual(self.launch().returncode, 71)
        self.assertFalse(self.started.exists())

    def test_missing_bundle_points_to_the_builder(self):
        result = self.launch()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(b"scripts/build-desktop.sh", result.stderr)

    def test_axon_requires_jq_and_does_not_fall_back_to_inherited_settings(self):
        self.write_connection(json.dumps(AXON))
        self.install_receiver(INHERITED)
        result = self.launch("--axon")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(b"jq", result.stderr)
        self.assertFalse(self.started.exists())

    def test_axon_rejects_missing_or_invalid_connection(self):
        self.enable_jq()
        self.install_receiver(INHERITED)
        for name, contents in [
            ("missing", None),
            ("malformed", json.dumps(AXON) + " broken"),
            ("multiple documents", json.dumps(AXON) * 2),
            ("wrong token type", json.dumps({**AXON, "token": 123})),
            ("empty token", json.dumps({**AXON, "token": ""})),
            ("missing token", json.dumps({"url": AXON["url"]})),
            ("NUL in token", json.dumps({**AXON, "token": AXON["token"] + "\0"})),
            ("header injection", json.dumps({**AXON, "token": AXON["token"] + "\r\nOther: text"})),
            ("no URL", json.dumps({"token": AXON["token"]})),
            ("relative URL", json.dumps({**AXON, "url": "/soma"})),
            ("cleartext non-loopback", json.dumps({**AXON, "url": "http://remote.invalid"})),
            ("invalid loopback", json.dumps({**AXON, "url": "http://127.999.0.1"})),
            ("missing host", json.dumps({**AXON, "url": "https:///soma"})),
            ("embedded credentials", json.dumps({**AXON, "url": "https://user:pass@remote.invalid"})),
            ("query", json.dumps({**AXON, "url": "https://remote.invalid?key=secret"})),
            ("bad URL escape", json.dumps({**AXON, "url": "https://remote.invalid/%oops"})),
        ]:
            with self.subTest(name=name):
                if contents is not None:
                    self.write_connection(contents)
                result = self.launch("--axon")
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(b"connection.json", result.stderr)
                self.assertFalse(self.started.exists())


if __name__ == "__main__":
    FISH = shutil.which("fish")
    JQ = shutil.which("jq")
    if not FISH or not JQ:
        sys.exit("desktop-launch-smoke: Fish and jq are required")
    unittest.main()
