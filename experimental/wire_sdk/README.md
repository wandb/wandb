# ROFL (Run Operations From Logs)

How much of a run can we recover by watching the SDK talk to a server? This experiment learns which GraphQL and FileStream requests to make from traces of SDK system tests. The client uses the Python standard library. The synchronous API runs requests in a bounded background queue. The coroutine API is also available. It runs without the W&B package, a service process or a model loader.

## Keep ordinary run calls

```python
from experimental.wire_sdk import sync as wandb
from experimental.wire_sdk.backend import Backend

with Backend() as server:
    wandb.login(key="a" * 40, host=server.url)
    with wandb.init(project="demo", dir="/tmp/rofl") as run:
        run.config["lr"] = 0.01
        run.define_metric("loss", summary="min,mean")
        run.log({"loss": 0.125}, commit=False)
        run.log({"accuracy": 0.98})
        run.summary["best"] = 0.98
    print(run.journal_path)
```

Each synchronous run snapshots arguments and orders work on one background event loop, with backpressure at 128 queued operations. The default batch holds 16 rows. Reading step or summary drains the queue. Use `run.flush()` to send committed rows, and finish explicitly or use the context manager to surface background failures. There is no global current run. The synchronous API writes a v0 transaction log under `dir` (default `WANDB_DIR` or the working directory). Async users can opt in by passing `dir`. The log records committed history, explicit and final summaries, config and exit. An exit record is local evidence of a requested finish, independent of server acknowledgement.

[Run files](uploads/README.md) support a single immediate upload with `run.save(path, base_path=..., policy="now")`. The synchronous client sends config and summary files at finish unless `save_run_files=False`. Async users can enable this with `save_run_files=True`. Only writers updating finish state send the snapshots.

[Metric definitions](metrics/README.md) support learned scalar summaries and step synchronization. Declare metrics before logging. The client does not restore reducer accumulators on resume.

[Compare real runs and transaction logs](LIVE.md) with the same training script for both clients.

## Try it offline

From the repository root with Python 3.12 or later, print the requests for two calls that commit a single row. The demo uses an in-memory transport and synthetic credentials. Add `--json` for full request bodies.

```sh
python -S -m experimental.wire_sdk
python -S -m experimental.wire_sdk.build /tmp/rofl.pyz
python -S /tmp/rofl.pyz --json
```

The zipapp includes the demo. Add it to `sys.path` and `import wire_sdk` to use it as a library.

## Make real HTTP requests to a local receiver

```python
import asyncio
from experimental import wire_sdk as wandb
from experimental.wire_sdk.backend import Backend


async def main():
    with Backend() as server:
        client = await wandb.login(key="a" * 40, base_url=server.url)
        async with await client.init(project="demo", id="r1", resume="allow") as run:
            await run.config.update({"lr": 0.01})
            await run.log({"loss": 0.125}, step=7, commit=False)
            await run.log({"accuracy": 0.98}, step=7, commit=True)
            await run.summary.update({"best": 0.98})

        async with await client.init(project="demo", id="r1", resume="must") as run:
            assert run.resumed and run.step == 8
            await run.log({"loss": 0.1})

        print(server.history("r1"))  # Offsets 0 and 1, steps 7 and 8.


asyncio.run(main())
```

For multiple writers, pass `mode="shared"` and the same entity, project and ID to each client. Use `update_finish_state=False` on workers. Each writer gets its own UUIDv7 and local offsets. Shared rows omit `_step`. [The two-writer test](test_shared.py) also exercises a worker that flushes after the primary exits. The receiver orders rows by arrival and stores the last summary it receives.

The client also supports `await wandb.init(...)`, `resume="never"`, `run.update(name=..., notes=..., tags=...)`, `run.mark_preempting()`, `run.flush()` and `run.finish(exit_code=...)`. Await each operation. The context manager finishes with code 1 on exceptions. The default batch size is one committed row. Larger batches stay in memory until a send, flush or finish. Flushing leaves partial rows open.

## Call other named GraphQL operations

The [operation catalog](operations/README.md) exposes exact selectors, including a source suffix for ambiguous names. Use `operations.payload("Viewer", {})` to build a request locally. An authenticated async client can also execute it with `await client.graphql("Viewer", {})`. Mutations take effect immediately. The catalog does not infer which operation to send from a high-level API call.

## What the 64 bytes do

1. [Capture](capture.py) runs selected system-test functions from this checkout with the Python SDK, wandb-core and a loopback server standing in for the backend fixtures. It records resolved init arguments, log calls and HTTP effects. During training only, each log carries a unique field. Its first appearance in the summary and position in the final history tell us which calls were dropped, buffered, merged or emitted together.
2. [Training](train.py) infers GraphQL field bindings by matching values, extracts the query documents and labels each control state with a request template. The 48 log states cover online/shared, pending/empty, step omitted/behind/equal/ahead and commit omitted/false/true. Eight finish states and eight other call states round out the table. A [936-parameter classifier](network.py) maps 18 input features through 24 hidden units to 20 template scores. Export fails if any state is missing, contradictory or predicted incorrectly after quantization.
3. [The generated policy](policy.py) contains the prediction for every state as an ASCII byte. For example, `G` emits the pending row and buffers the new one. The client decodes the byte string into template references at import. A log call computes an index from its arguments and run state. It copies user values into the selected template, so it can handle previously unseen metric names and values without predicting them.

With all 64 states labeled, a direct lookup built from the labels gives the same answers. The network lets us measure what it can infer when examples are missing. The 64 bytes require the template dictionary, GraphQL documents and Python runtime. Code still handles validation, login, response parsing, resume, timestamps, offsets, merging, JSON serialization, batching and HTTP.

## Original async benchmark

Captured on `9a168c5e12` with an Apple M4 Max, macOS 26.7.3 and CPython 3.12.12. We ran 17 training cases (52 calls), eight additional SDK sweeps (264 calls) and 12 held-out cases (60 calls). Three parametrized functions appear in both splits with different arguments. The extra sweeps cover all 48 log states.

| Check | Result |
| --- | --- |
| Training cases alone | 19/64 states, 13/20 templates |
| Predict unseen states from those cases | 9/45 with training-only template IDs, 6/45 with full template IDs |
| Retrain holding out each log state in turn | 41/48 exact |
| Direct classifier vs compiled policy vs trace labels | 64/64 exact |
| Held-out sequences | 12/12 normalized matches, 12 history rows, 120 SDK POSTs and 58 client POSTs |
| Seeded differential replay | 10,000 logs, 5,016 saved rows, no differences across online, resumed and shared segments |

[Evaluation](evaluate.py) checks selected queries, initial variables, final metadata, ordered history writes and offsets, final summary, preemption and exit signals. It ignores timing fields, telemetry, auxiliary operations and files, intermediate summaries, duplicate metadata upserts and batch boundaries. [Stress replay](stress.py) compares final history by offset, summary, completion and exit code after each segment. It includes nested values, late steps, partial rows and resume after step `2**40`.

| Measurement | Reference | ROFL |
| --- | ---: | ---: |
| Template selection, median of 7 sweeps over all log states | 23,364 ns (direct network) | 79.4 ns (compiled) |
| Loopback, median of 5 runs after warmup | 12,377 logs/s (SDK) | 117,742 logs/s (batch 128) |
| POSTs per timed run | 4 | 65 |

[Benchmark](bench.py) includes argument encoding in both dispatch paths. Each sample runs 60 passes for the network or 10,000 for the lookup. The throughput timer covers 8,192 two-field logs through finish, excluding init. Both clients use the same local HTTP receiver and verify every saved row after timing. The SDK still writes local run data. ROFL keeps batches in memory and opens a connection per POST. The extra round trips could dominate over a real network.

[Source count](size.py) finds 435 lines across the three runtime files, including generated code, versus 1,479 lines in 34 selected Python and Go functions on the reference path. It excludes blank lines, full-line comments and Python standalone strings. The 1,044-line difference compares unequal feature sets. The experiment leaves the SDK intact.

## Reproduce

Training, export, unit tests and held-out replay use only the standard library. The tests and HTTP benchmark bind to loopback.

```sh
python -S -m experimental.wire_sdk.train
python -S -m experimental.wire_sdk.ablate
python -S -m unittest experimental.wire_sdk.{test_model,test_sdk,test_shared,test_transport}
python -S -m experimental.wire_sdk.evaluate
python -S -m experimental.wire_sdk.bench --http
python -S -m experimental.wire_sdk.size
```

Recapturing traces, differential replay and the SDK baseline also need a built checkout and test dependencies. These commands use the checkout's Python source and Go binary. The wheel supplies Python dependencies. Generated run IDs and request counts can vary. Inspect a fresh capture before replacing `traces.json` and retraining.

```sh
(cd core && CGO_ENABLED=0 go build -tags 'disable_grpc_modules grpcnotrace' -o ../wandb/bin/wandb-core ./cmd/wandb-core)
run_reference() {
    uv run --no-project --python 3.12 --with wandb==0.31.3 --with numpy --with pytest --with pillow --with fastapi --with uvicorn python -m "$@"
}
run_reference experimental.wire_sdk.capture /tmp/rofl-traces.json
python -S -m experimental.wire_sdk.evaluate /tmp/rofl-traces.json
run_reference experimental.wire_sdk.stress
run_reference experimental.wire_sdk.bench --sdk
```

## Limits

This is a scalar and JSON run experiment. It has no offline sync engine, retries, crash recovery, artifacts, media, console capture, writer labels or system metrics. A failed send closes the run. The loopback server simulates GraphQL responses and shared writers. The live comparison covers one account and two processes on one host. Multi-host behavior and recovery remain unverified.

Outside the demo, the client sends real writes. The default origin is `https://api.forge.coreweave.com`. The client checks `WANDB_API_KEY` and netrc only for that origin and `https://api.wandb.ai`. A custom endpoint, including one from `WANDB_BASE_URL`, requires an explicit key. Login never persists credentials.
