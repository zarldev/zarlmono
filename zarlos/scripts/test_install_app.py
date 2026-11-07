"""Offline subprocess contract tests for install-app.sh."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).with_name("install-app.sh")
MOCK = """#!/usr/bin/env python3
import json, os, pathlib, sys
name = pathlib.Path(sys.argv[0]).name
args = sys.argv[1:]
with open(os.environ['MOCK_LOG'], 'a') as f:
    f.write(json.dumps([name, args, os.geteuid()]) + '\\n')
if name == 'id':
    print(os.environ.get('MOCK_UID', '1000'))
elif name == 'go':
    if os.environ.get('FAIL_GO'): sys.exit(17)
    pathlib.Path(args[args.index('-o') + 1]).write_text('binary')
elif name == 'sudo':
    if os.environ.get('FAIL_SUDO'): sys.exit(19)
    # Simulate successful elevation without changing the protected test directory.
    if not os.environ.get('MOCK_SUDO_SUCCESS'): os.execvp(args[1], args[1:])
elif name == 'install':
    if os.environ.get('FAIL_INSTALL'): sys.exit(18)
    source, target = map(pathlib.Path, args[-2:])
    if '-D' in args: target.parent.mkdir(parents=True, exist_ok=True)
    target.write_bytes(source.read_bytes())
"""


class InstallAppTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        mocks = self.root / "mocks"
        mocks.mkdir()
        for name in ("go", "sudo", "install", "id"):
            tool = mocks / name
            tool.write_text(MOCK)
            tool.chmod(0o755)
        self.log = self.root / "log"
        self.env = dict(os.environ, PATH=f"{mocks}:{os.environ['PATH']}",
                        MOCK_LOG=str(self.log), TMPDIR=str(self.root))

    def run_app(self, name="zarlchat", **env):
        return subprocess.run(["bash", str(SCRIPT), name], env=self.env | env,
                              capture_output=True, text=True)

    def events(self):
        return [json.loads(line) for line in self.log.read_text().splitlines()]

    def assert_clean(self, events):
        builds = [args for name, args, _ in events if name == "go"]
        for args in builds:
            self.assertFalse(Path(args[args.index("-o") + 1]).parent.exists())

    def test_writable_custom_destination_with_spaces(self):
        dest = self.root / "custom bin"
        dest.mkdir()
        for app in ("zarlchat", "zarlplayer"):
            self.log.write_text("")
            result = self.run_app(app, ZARLOS_APP_BIN_DIR=str(dest))
            self.assertEqual(result.returncode, 0, result.stderr)
            events = self.events()
            self.assertEqual([event[0] for event in events], ["id", "go", "install"])
            self.assertEqual(events[1][1][:2], ["-C", f"zarlos/apps/{app}"])
            self.assertEqual(events[2][1][-1], str(dest / app))
            self.assertEqual((dest / app).read_text(), "binary")
            self.assert_clean(events)

    def test_unwritable_destination_elevates_install_only(self):
        dest = self.root / "protected bin"
        dest.mkdir(mode=0o500)
        self.addCleanup(lambda: dest.chmod(0o700))
        if os.access(dest, os.W_OK):
            self.skipTest("requires a non-root test runner")
        result = self.run_app(ZARLOS_APP_BIN_DIR=str(dest), MOCK_SUDO_SUCCESS="1")
        self.assertEqual(result.returncode, 0, result.stderr)
        events = self.events()
        self.assertEqual([event[0] for event in events], ["id", "go", "sudo"])
        self.assertEqual(events[2][1][:4], ["-A", "install", "-D", "-m"])
        self.assertEqual(events[2][1][-1], str(dest / "zarlchat"))
        self.assertEqual(dest.stat().st_mode & 0o777, 0o500)
        self.assert_clean(events)

    def test_failed_build_and_install_clean_up(self):
        dest = self.root / "bin"
        dest.mkdir()
        for failure in ("FAIL_GO", "FAIL_INSTALL"):
            self.log.write_text("")
            result = self.run_app(ZARLOS_APP_BIN_DIR=str(dest), **{failure: "1"})
            self.assertNotEqual(result.returncode, 0)
            events = self.events()
            self.assertNotIn("sudo", [e[0] for e in events])
            self.assert_clean(events)
        self.assertFalse((dest / "zarlchat").exists())

    def test_failed_elevation_cleans_up(self):
        dest = self.root / "protected bin"
        dest.mkdir(mode=0o500)
        self.addCleanup(lambda: dest.chmod(0o700))
        if os.access(dest, os.W_OK):
            self.skipTest("requires a non-root test runner")
        result = self.run_app(ZARLOS_APP_BIN_DIR=str(dest), FAIL_SUDO="1")
        self.assertNotEqual(result.returncode, 0)
        events = self.events()
        self.assertEqual([event[0] for event in events], ["id", "go", "sudo"])
        self.assert_clean(events)

    def test_missing_writable_destination_created_without_sudo(self):
        dest = self.root / "new bin"
        result = self.run_app(ZARLOS_APP_BIN_DIR=str(dest))
        self.assertEqual(result.returncode, 0, result.stderr)
        events = self.events()
        self.assertEqual([event[0] for event in events], ["id", "go", "install"])
        self.assertEqual((dest / "zarlchat").read_text(), "binary")
        self.assert_clean(events)

    def test_invalid_name_and_root_refused_before_build(self):
        for app, env in (("../../other", {}), ("zarlchat", {"MOCK_UID": "0"})):
            self.log.write_text("")
            result = self.run_app(app, **env)
            self.assertNotEqual(result.returncode, 0)
            self.assertNotIn("go", [event[0] for event in self.events()] if self.log.exists() else [])


if __name__ == "__main__":
    unittest.main()
