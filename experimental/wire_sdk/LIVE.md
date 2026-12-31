# Does the server agree?

[One script](live.py) fits a line to synthetic data for 24 epochs. It merges two calls per row with `commit=False` and `commit=True`. It runs uninterrupted, restarts from a local checkpoint with `resume="must"` after epoch 11, or runs two processes on different shards sharing one run ID. The worker finishes before the primary. Only the primary updates the finish state. The job disables console, source, Git, requirements and system collection.

In a W&B Cloud test on an Apple M4 Max with Python 3.12.12 and the checkout SDK at `9a168c5e12`, the Runs table showed Finished, 24 epochs, loss 0.0000018375 and weight 2.99988 for all six runs. We waited for indexing before comparing history and summaries. The normal SDK also uploaded config.yaml and wandb-summary.json. The initial ROFL client created no separate cloud files.

| Scenario | Matching history by (rank, epoch) | Rows differing by global step | SDK journal bytes | ROFL journal bytes |
| --- | ---: | ---: | ---: | ---: |
| Continuous | 24/24 | 0 | 12,235 | 5,696 |
| Restart | 24/24 | 0 | 13,233 | 6,254 |
| Shared | 48/48 | 24 | 22,767 | 10,391 |

Each client wrote five journals, one per process. The SDK wrote 326 records in 48,235 bytes. ROFL wrote 120 in 22,341 bytes. Both wrote 96 history records. The main savings came from 9 summary records versus 202 in the SDK, plus skipping 13 telemetry records. ROFL's history payloads alone were 235 bytes larger. Shared steps follow server arrival order, so compare each writer's values by epoch.

The first immediate SDK restart reported no initialized run. We waited for the resume marker and retried. The SDK then reported step zero at init, which also happened on a separate clean restart. Stored history continued correctly at 12. ROFL reported 12 at init. The totals above include the successful training processes only. A journal reader accepting the records does not prove crash recovery or replay safety.

## File upload follow-up

A second restart pair used the [run-file path](uploads/README.md). Both clients uploaded config.yaml and wandb-summary.json. Downloading and parsing both copies gave the same three user config fields and the same final training values. Config files were 430 bytes for the SDK and 90 for ROFL. Summary files were 235 and 238 bytes respectively. The SDK includes extra metadata. Neither control is included in the six-run journal comparison above.

## Reproduce

These commands write real runs. Use a spare project and fresh IDs. Supply the same output directory and entity/project to both clients. The reference client and comparison need a built checkout including the Parquet reader. The ROFL job works with site packages disabled. Use a shell with Bash-compatible functions.

```sh
entity=your-team
project=your-test-project
out=$(mktemp -d)
job() {
    python -m experimental.wire_sdk.live "$@" --entity "$entity" --project "$project" --output "$out"
}
for client in sdk rofl; do
    job "$client" continuous --id "${client}01"
    job "$client" first --id "${client}02"
    # Wait for the first half to be visible before requesting a strict resume.
    job "$client" primary --id "${client}03" &
    primary=$!
    job "$client" worker --id "${client}03"
    wait "$primary"
    job "$client" resume --id "${client}02"
done
```

Wait for the run history and summary to finish indexing before verifying. The comparison reads uncached history and sampled chart data, then runs `wandb-core leet inspect` on each local journal.

```sh
python -m experimental.wire_sdk.compare_live "$entity/$project" "$out" --sdk sdk01 sdk02 sdk03 --rofl rofl01 rofl02 rofl03
```
