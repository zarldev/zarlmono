#!/usr/bin/env python3
"""Run the exact reported Pulse overflow through the pinned upstream run loop.

Uses a temporary module copy, not writes to the dependency cache. No audio server,
user profile, device, keyring or authentication is used. The Go environment may
be set by the caller (for example GOPROXY=off GOTOOLCHAIN=local GOWORK=off).
"""
import json
from pathlib import Path
import os
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parent.parent
info = subprocess.check_output(
    ["go", "list", "-m", "-json", "github.com/jfreymuth/pulse"], cwd=ROOT, text=True
)
module_dir = Path(json.loads(info)["Dir"])
fixture = ROOT / "internal/playback/testdata/pulse_buffer_regression_test.go.in"
with tempfile.TemporaryDirectory(prefix="zarlamp-pulse-regression-") as directory:
    target = Path(directory) / "pulse"
    shutil.copytree(module_dir, target)
    # Module-cache permissions are read-only; only the owned temporary copy is
    # made writable so it can hold the application-specific regression test.
    target.chmod(0o700)
    shutil.copyfile(fixture, target / "zarlamp_buffer_regression_test.go")
    env = os.environ.copy()
    env["GOWORK"] = "off"
    subprocess.run(
        ["go", "test", "-race", "-count=1", "-timeout=30s", ".", "-run",
         "TestZarlamp|TestEnsurePlaybackBuffers"],
        cwd=target, env=env, check=True
    )
