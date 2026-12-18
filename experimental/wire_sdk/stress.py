"""Replay 10,000 seeded log calls through two clients and two loopback servers."""

import asyncio
import json
import random
import sys

from experimental import wire_sdk as wb

from .backend import Backend
from .capture import KEY, clean, local_sdk

SEED = 7301
GAP = 2**40


def _events(segment, length):
    """Generate the same inputs independently of either client's state."""
    rng = random.Random(SEED + segment)
    anchor = GAP + 1 if segment == 1 else 0
    yield {"first": segment}, None, None
    for i in range(1, length - 1):
        if rng.random() < 0.2:
            anchor += rng.choice((17, 211, 65_537))
            step = anchor
        else:
            step = rng.choice((None, None, None, anchor, anchor, max(0, anchor - 5)))
        payload = rng.choice(
            (
                {"loss": rng.random(), "batch": i},
                {"train": {"accuracy": rng.random(), "epoch": i // 100}},
                {"train": {"loss": rng.random()}},
                {"phase": "eval", "ready": bool(i % 2)},
                {},
            )
        )
        yield payload, step, rng.choice((True, False, None))
    # Force a pending row and a sparse step beyond the 32-bit range on resume.
    yield {"tail": segment}, (segment + 1) * GAP, False


def _state(server, run_id):
    return dict(
        history={i: clean(v) for i, v in server.history(run_id).items()},
        summary=clean(server.summary(run_id)),
        completed=server.completed(run_id),
        exit_code=server.exit_code(run_id),
    )


async def _run(reference, candidate):
    import wandb

    client = await wb.login(key=KEY, base_url=candidate.url, verify=False)
    lengths = (4000, 3000, 3000)
    rows, failures = {}, []
    for segment, length in enumerate(lengths):
        shared = segment == 2
        run_id = "shared" if shared else "sparse"
        args = dict(
            entity="test",
            project="stress",
            id=run_id,
            mode="shared" if shared else "online",
            resume="must" if segment == 1 else None,
        )
        settings = wandb.Settings(x_update_finish_state=not shared)
        with wandb.init(settings=settings, **args) as sdk:
            for data, step, commit in _events(segment, length):
                sdk.log(data, step=step, commit=commit)
        async with await client.init(
            batch_size=64, update_finish_state=not shared, **args
        ) as model:
            for data, step, commit in _events(segment, length):
                await model.log(data, step=step, commit=commit)
        expected, actual = _state(reference, run_id), _state(candidate, run_id)
        rows[run_id] = len(expected["history"])
        for field in expected:
            if expected[field] != actual[field]:
                failures.append(dict(segment=segment, field=field))
    return dict(
        seed=SEED,
        log_calls=sum(lengths),
        segments=len(lengths),
        history_rows=sum(rows.values()),
        sdk_requests=len(reference.requests),
        model_requests=len(candidate.requests),
        failures=failures,
    )


def main():
    with Backend() as reference, Backend() as candidate, local_sdk(reference):
        result = asyncio.run(_run(reference, candidate))
    sys.stdout.write(json.dumps(result) + "\n")
    return int(bool(result["failures"]))


if __name__ == "__main__":
    sys.exit(main())
