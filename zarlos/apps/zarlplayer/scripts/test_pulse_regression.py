#!/usr/bin/env python3
"""Run public Pulse playback regressions against the app's resolved dependency.

The Go tests use a private Unix socket and an absent private cookie path. No
Pulse desktop server, audio device, keyring, network account, dependency-cache
mutation, or injected package-private source is used. The caller's Go environment
is preserved.
"""
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parent.parent
subprocess.run(
    ["go", "test", "-race", "-count=1", "-timeout=30s", "./internal/playback",
     "-run", "^TestPulse"],
    cwd=ROOT, check=True
)
