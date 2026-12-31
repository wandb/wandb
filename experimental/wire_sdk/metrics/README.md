# Learning metric reductions

The training run sends five values through the real SDK to a temporary loopback
server. Their first, last, minimum, maximum and mean are all distinct. This lets
the fitter identify the arithmetic operation, result key and wire flag from
the returned summary and run config. Pairwise declarations reveal how to
combine scalar copies, named fields and suppression. Three custom axes reveal
the initial value and how an omitted, false or true step-sync option behaves.

The fitted policy contains eight instructions covering the default and seven
options. The runtime supplies the arithmetic, dictionary traversal, glob
matching and protocol structure. Each numeric metric keeps constant-size
running state. Only committed rows affect the result.

From the repository root, run the fast tests without dependencies or regenerate
and verify the policy with the checkout's W&B SDK and a built wandb-core.

```sh
python -S -m unittest experimental.wire_sdk.metrics.test_metrics
python -m experimental.wire_sdk.metrics.train
python -m experimental.wire_sdk.metrics.verify
```

Training uses 29 declarations with zero, one or two options. Verification
holds out all 99 combinations with three through seven options. It compares
31 summary snapshots, emitted history, the final summary and metric metadata
for fresh sparse values. Both scripts use synthetic credentials and loopback.

Define metrics before logging. Supported cases include finite scalar values,
nested summaries, literal keys with escaped dots, one trailing wildcard and
top-level numeric step metrics. Overlapping wildcard rules, nested custom
axes, merging explicit summary overrides into reducers, changing definitions
midstream, nonfinite means and restoring accumulator state across resumes
are outside this experiment.
