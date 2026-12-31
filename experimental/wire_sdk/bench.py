"""Median warm timings for model dispatch, whole calls, and optional loopback HTTP."""

import asyncio
import json
import statistics
import sys
import time
import timeit

from experimental import wire_sdk as wb

from .backend import Backend
from .capture import KEY, local_sdk
from .network import predict
from .train import HERE, features, states

N = 8192
BATCH = 128


class Sink:
    async def post(self, path, payload):
        json.dumps(payload, allow_nan=False).encode()
        return {}


def dispatch():
    """Both paths include input encoding. Vary all 48 log states uniformly."""
    model = json.loads((HERE / "model.json").read_text())
    net = model["net"]
    inputs = [
        (s, p, 4, (None, 3, 4, 9)[rel], c) for _, s, p, rel, c, _ in list(states())[:48]
    ]

    def neural(shared, pending, cursor, step, commit):
        relation = 0 if step is None else 2 + (step > cursor) - (step < cursor)
        x = features(("log", shared, pending, relation, commit, False))
        return wb.policy.PLANS[predict(net, x)]

    def measure(fn, repeats):
        def sweep():
            for args in inputs:
                fn(*args)

        seconds = statistics.median(timeit.repeat(sweep, number=repeats, repeat=7))
        return round(1e9 * seconds / (len(inputs) * repeats), 1)

    assert all(neural(*a) == wb._log_plan(*a) for a in inputs)
    direct = measure(neural, 60)
    compiled = measure(wb._log_plan, 10000)
    return dict(
        network_ns=direct,
        compiled_ns=compiled,
        dispatch_speedup=round(direct / compiled, 1),
    )


async def _start(server, sdk):
    args = dict(project="bench", entity="test")
    if sdk:
        return sdk.init(**args)
    if server:
        return await wb.init(api_key=KEY, base_url=server.url, batch_size=BATCH, **args)
    return wb.Run(Sink(), dict(name="perf", **args), False, True, BATCH)


def _verify(server, run_id):
    rows = server.history(run_id)
    if len(rows) != N or not server.completed(run_id):
        raise RuntimeError("Incomplete benchmark run")
    for i in range(N):
        row = rows[i]
        if (row["_step"], row["batch"], row["loss"]) != (i, i, 0.125):
            raise RuntimeError(f"Incorrect benchmark row {i}")


async def throughput(server=None, sdk=None):
    """Time the first log through finish. Exclude init, verification and warmup."""
    elapsed, posts = [], []
    for _ in range(6):
        run = await _start(server, sdk)
        before = len(server.requests) if server else 0
        start = time.perf_counter()
        if sdk:
            for j in range(N):
                run.log({"loss": 0.125, "batch": j})
            run.finish()
        else:
            for j in range(N):
                await run.log({"loss": 0.125, "batch": j})
            await run.finish()
        elapsed.append(time.perf_counter() - start)
        if server:
            posts.append(len(server.requests) - before)
            _verify(server, run.id)
    return round(N / statistics.median(elapsed[1:])), posts[1:]


if __name__ == "__main__":
    results = dict(
        python=sys.version.split()[0],
        **dispatch(),
        batch=BATCH,
        logs_per_run=N,
        serialized_logs_s=asyncio.run(throughput())[0],
    )
    if "--http" in sys.argv or "--sdk" in sys.argv:
        with Backend() as server:
            results["loopback_logs_s"], results["loopback_posts_per_run"] = asyncio.run(
                throughput(server)
            )
    if "--sdk" in sys.argv:
        with Backend() as server, local_sdk(server) as sdk:
            results["sdk_logs_s"], results["sdk_posts_per_run"] = asyncio.run(
                throughput(server, sdk)
            )
    sys.stdout.write(json.dumps(results, indent=2) + "\n")
