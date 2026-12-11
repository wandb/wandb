"""Verify that the installed wheel can persist and read offline metrics."""

import json
import subprocess
import sys

import wandb

with wandb.init(mode="offline") as run:
    log_path = run.settings.sync_file
    run.log({"smoke": 1})

records = subprocess.check_output(
    [sys.executable, "-I", "-m", "wandb", "leet", "inspect", log_path, "--json"],
    timeout=60,
)
for line in records.splitlines():
    record = json.loads(line)
    if record["type"] == "history" and record["history"]["item"].get("smoke") == 1:
        break
else:
    raise RuntimeError(f"Missing smoke metric in {log_path}")
