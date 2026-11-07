#!/usr/bin/env python3
"""Prune only byte-for-byte upstream gosec tests from the pinned local fork.

Run from any directory: python3 tools/gosecpatch/vendor_snapshot.py
The pinned module ZIP must already be present in the Go module cache.
"""

import hashlib
import json
from pathlib import Path
import subprocess
import sys
import zipfile

MODULE = "github.com/securego/gosec/v2"
VERSION = "v2.28.0"
SUM = "h1:ZsSdiDb0AtTpLFVol5z91gbMei9ZiLEPG/pZjZujp7c="
ROOT = Path(__file__).resolve().parents[2]
FORK = ROOT / "third_party/gosec"
OWNED = ROOT / "tools/gosecpatch/keyring_serialization_test.go"
LOCAL = FORK / "rules/secret_serialization_keyring_test.go"
MANIFEST = FORK / "UPSTREAM_TESTS.json"


def main():
    cache = Path(subprocess.check_output(["go", "env", "GOMODCACHE"], text=True).strip())
    archive = cache / f"cache/download/{MODULE}/@v/{VERSION}.zip"
    if not archive.is_file():
        raise RuntimeError(f"pinned module ZIP is not cached: {archive}")
    metadata = json.loads(subprocess.check_output(
        ["go", "mod", "download", "-json", f"{MODULE}@{VERSION}"],
        cwd=ROOT, text=True))
    if metadata.get("Sum") != SUM or Path(metadata.get("Zip", "")) != archive:
        raise RuntimeError("cached module ZIP does not match pinned module checksum")
    prefix = f"{MODULE}@{VERSION}/"
    with zipfile.ZipFile(archive) as source:
        upstream = {
            name.removeprefix(prefix): source.read(name)
            for name in source.namelist()
            if name.startswith(prefix) and name.endswith("_test.go")
        }

    # Validate the entire removal set before deleting even one file. Never
    # silently discard a locally modified or newly added test.
    existing = {str(path.relative_to(FORK)): path for path in FORK.rglob("*_test.go")}
    missing = upstream.keys() - existing.keys()
    changed = [path for path, contents in upstream.items()
               if path in existing and existing[path].read_bytes() != contents]
    unexpected = existing.keys() - upstream.keys() - {str(LOCAL.relative_to(FORK))}
    if not upstream or missing or changed or unexpected:
        raise RuntimeError(f"unsafe snapshot: missing={sorted(missing)}, "
                           f"modified={sorted(changed)}, unexpected={sorted(unexpected)}")

    if LOCAL.exists():
        # The regression is owned at the root. Check the only intentional
        # migration differences before removing the old copy.
        expected = LOCAL.read_text().replace("package rules_test", "package gosecpatch_test", 1)
        expected = expected.replace('go 1.25.8\\n', 'go 1.27.0\\n', 1)
        if not OWNED.exists() or OWNED.read_text() != expected:
            raise RuntimeError("local regression differs from migrated root test; preserve it")

    manifest = {
        "module": MODULE,
        "version": VERSION,
        "module_sum": SUM,
        "source": "Go module cache ZIP",
        "files": [
            {"path": path, "sha256": hashlib.sha256(upstream[path]).hexdigest()}
            for path in sorted(upstream)
        ],
    }
    for path in sorted(upstream):
        existing[path].unlink()
    if LOCAL.exists():
        LOCAL.unlink()
    MANIFEST.write_text(json.dumps(manifest, indent=2) + "\n")
    print(f"Pruned {len(upstream)} verified upstream tests; wrote {MANIFEST.relative_to(ROOT)}")


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, zipfile.BadZipFile) as error:
        sys.exit(str(error))
