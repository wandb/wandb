"""Replay untrained combinations and fresh values against a real local SDK."""

import json
import random
import sys

from ..backend import Backend
from ..capture import clean, local_sdk
from . import Metrics
from .train import definitions


def canonical(entries):
    """The server addresses step metrics by position in an unordered list."""
    result = {}
    for entry in entries:
        item = entry.copy()
        if "5" in item:
            item["5"] = entries[item["5"] - 1]["1"]
        result[item.get("1") or item["2"]] = item
    return result


def check(expected, actual, where):
    if expected != actual:
        key = next(
            k
            for k in expected.keys() | actual.keys()
            if k not in expected or k not in actual or expected[k] != actual[k]
        )
        raise ValueError(
            f"{where} {key}: SDK={expected.get(key)!r}, model={actual.get(key)!r}"
        )


def replay(sdk, server):
    rng = random.Random(8701)
    specs = definitions(range(3, 8))
    model = Metrics()
    summary, rows = {}, []
    with sdk.init(entity="test", project="reducers", id="holdout") as run:
        for target in (model, run):
            for key, terms in specs.items():
                target.define_metric(key, summary=terms)
            target.define_metric("train/*", summary="min,max", step_metric="epoch")
            target.define_metric("valid.acc", summary="first,last,mean")
            target.define_metric(
                "hidden", hidden=True, step_metric="epoch", step_sync=False
            )
        for j in range(31):
            row = {k: rng.randrange(-100, 101) / 8 for k in specs if rng.random() < 0.8}
            row["valid"] = {"acc": j / 32}
            if j % 2:
                row["train/loss"] = j
            if j % 5 == 0:
                row["epoch"] = j // 5
            row["hidden"] = j
            run.log(row.copy())
            row["_step"] = j
            summary = model.apply(row, summary)
            rows.append(row)
            check(clean(run.summary._as_dict()), summary, f"summary after {j}")
    history = {i: clean(v) for i, v in server.history("holdout").items()}
    check(history, dict(enumerate(rows)), "history")
    check(clean(server.summary("holdout")), summary, "final summary")
    meta = json.loads(server.runs["holdout"]["config"])["_wandb"]["value"]["m"]
    check(canonical(meta), canonical(model.wire()), "metric metadata")
    sys.stdout.write(
        f"Verified {len(specs)} held-out combinations over {len(rows)} committed rows\n"
    )


if __name__ == "__main__":
    with Backend() as server, local_sdk(server) as sdk:
        replay(sdk, server)
