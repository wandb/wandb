"""Verify live.py's cloud rows against native transaction readback."""

import argparse
import json
import subprocess
import sys
from collections import Counter
from pathlib import Path

CORE = Path(__file__).resolve().parents[2] / "wandb/bin/wandb-core"


def journal(directory):
    rows, counts, size = [], Counter(), 0
    for path in directory.glob("*/wandb/run-*/*.wandb"):
        size += path.stat().st_size
        lines = subprocess.check_output(
            [
                str(CORE),
                "leet",
                "inspect",
                "--no-observability",
                "--json",
                "--run-file",
                str(path),
            ]
        )
        for n, line in enumerate(lines.splitlines(), 1):
            record = json.loads(line)
            if record["num"] != n:
                raise ValueError(f"Non-sequential journal at {path.name} record {n}")
            counts[record["type"]] += 1
            if record["type"] == "history":
                rows.append(record["history"]["item"])
    return rows, counts, size


def points(rows):
    return [(r["rank"], r["epoch"], r["loss"], r["weight"], r["bias"]) for r in rows]


def read(api, directory, project):
    run = api.run(f"{project}/{directory.name}")
    local, counts, size = journal(directory)
    cloud = list(run.scan_history(use_cache=False))
    plotted = run.history(samples=500, pandas=False)
    n = 48 if run.group == "shared" else 24
    if run.state != "finished" or [r["_step"] for r in cloud] != list(range(n)):
        raise ValueError(f"{run.id} has incomplete history or is still indexing")
    if points(cloud) != points(plotted) or sorted(points(local)) != sorted(
        points(cloud)
    ):
        raise ValueError(f"{run.id} has different local, sampled or stored values")
    if run.group != "shared" and sorted(r["_step"] for r in local) != list(range(n)):
        raise ValueError(f"{run.id} has different journal steps")
    summary = {k: v for k, v in dict(run.summary).items() if not k.startswith("_")}
    if summary.get("epochs_completed") != 24:
        raise ValueError(f"{run.id} has no final summary yet")
    return dict(
        url=run.url,
        config=dict(run.config),
        summary=summary,
        records=counts,
        bytes=size,
        files=[f.name for f in run.files()],
    ), points(cloud)


def compare(args):
    import wandb

    api = wandb.Api()
    results = {}
    for i, scenario in enumerate(("continuous", "resume", "shared")):
        sdk, a = read(api, args.output / "sdk" / args.sdk[i], args.project)
        rofl, b = read(api, args.output / "rofl" / args.rofl[i], args.project)
        if (
            sorted(a) != sorted(b)
            or sdk["summary"] != rofl["summary"]
            or sdk["config"] != rofl["config"]
        ):
            raise ValueError(f"Client mismatch for {scenario}")
        different = sum(x != y for x, y in zip(a, b, strict=True))
        if scenario != "shared" and different:
            raise ValueError(f"Step mismatch for {scenario}")
        results[scenario] = dict(
            rows=len(a), different_rows_by_step=different, sdk=sdk, rofl=rofl
        )
    return results


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("project", help="entity/project")
    parser.add_argument("output", type=Path)
    for client in ("sdk", "rofl"):
        parser.add_argument(
            "--" + client,
            nargs=3,
            metavar=("CONTINUOUS", "RESUMED", "SHARED"),
            required=True,
        )
    sys.stdout.write(json.dumps(compare(parser.parse_args()), indent=2) + "\n")
