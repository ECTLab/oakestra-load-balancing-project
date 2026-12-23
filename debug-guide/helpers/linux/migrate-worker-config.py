#!/usr/bin/env python3
"""Migrate only the known legacy misspellings in an installed worker config."""

import json
import os
import stat
import tempfile
from datetime import datetime, timezone
from pathlib import Path


def main():
    path = Path("/etc/oakestra/conf.json")
    original = path.read_bytes()
    data = json.loads(original)
    mapping = {
        "virutalizaiton_name": "virtualization_name",
        "virutalizaiton_runtime": "virtualization_runtime",
        "virutalizaiton_active": "virtualization_active",
        "virutalizaiton_config": "virtualization_config",
    }
    renamed = 0
    for item in data.get("virtualizations", []):
        for old, new in mapping.items():
            if old not in item:
                continue
            if new in item and item[new] != item[old]:
                raise RuntimeError("Conflicting legacy/current field: " + new)
            item[new] = item.pop(old)
            renamed += 1
    if not renamed:
        print(json.dumps({"changed": False, "renamed_fields": 0}))
        return
    folder = Path.home() / ".cache/oakestra-debug/config-backups"
    folder.mkdir(parents=True, exist_ok=True, mode=0o700)
    folder.chmod(0o700)
    backup = folder / (
        "conf-before-schema-migration-"
        + datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%S%fZ")
        + ".json"
    )
    backup.write_bytes(original)
    backup.chmod(0o600)
    mode = stat.S_IMODE(path.stat().st_mode)
    fd, temp = tempfile.mkstemp(prefix="conf-migrate-", dir=path.parent)
    try:
        with os.fdopen(fd, "w") as f:
            json.dump(data, f, indent=2)
            f.write("\n")
            f.flush()
            os.fsync(f.fileno())
        os.chmod(temp, mode)
        os.replace(temp, path)
    finally:
        Path(temp).unlink(missing_ok=True)
    print(json.dumps({"changed": True, "renamed_fields": renamed, "backup": str(backup)}))


if __name__ == "__main__":
    main()
