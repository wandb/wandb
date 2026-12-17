# Unreleased changes

Add here any changes made in a PR that are relevant to end users. Allowed
sections:

- Added - for new features.
- Changed - for changes in existing functionality.
- Deprecated - for soon-to-be removed features.
- Removed - for now removed features.
- Fixed - for any bug fixes.
- Security - in case of vulnerabilities.

Section headings should be at level 3 (e.g. `### Added`).

## Unreleased

### Added

- Choose which system metrics a run records with `wandb.Settings(x_stats_keep=..., x_stats_drop=...)`. Keep defaults to `["*"]` and drop defaults to `[]`. For example, `x_stats_drop=["host.network"]` omits network readings even when keep selects them (@dmitryduev in https://github.com/wandb/wandb/pull/13674, https://github.com/wandb/wandb/pull/13675, https://github.com/wandb/wandb/pull/13676)
- The `Settings.clone()` method for safely deep-copying `wandb.Settings`. It can also be cloned with `copy.deepcopy()` (@timoffex in https://github.com/wandb/wandb/pull/13520)
- The `run.summary.items()` method, which returns all (key, value) pairs of a run's summary. Use `dict(run.summary.items())` to copy the summary, because `dict(run.summary)` runs in quadratic time (@dmitryduev in https://github.com/wandb/wandb/pull/13546)
- `wandb.Video` accepts an `audio` argument, a `wandb.Audio` that becomes the audio track of the logged video (@geoffhardy in https://github.com/wandb/wandb/pull/13522)
- `wandb.Audio` can be created from a `BytesIO` holding an encoded audio file (@geoffhardy in https://github.com/wandb/wandb/pull/13522)
- `wandb leet history --keys 'train/loss,val/*'` prints the metric series of a run from its local `.wandb` file as one JSON object: the logged rows, or with `--bins N` their min, max, average and last value per bin. `--last`, `--min-step`/`--max-step` and `--after` select rows, and `--follow` keeps printing new rows as a running run writes them (@dmitryduev in https://github.com/wandb/wandb/pull/13234)
- `wandb leet runs` lists the runs of a local wandb directory as one JSON object: how many runs are in each state, then the runs newest first with each run's state, exit code, last step, tags and notes, whether LEET has it selected or pinned, and with `--summary-keys 'val/loss,train/*'` its latest summary values. `--filter` takes the same queries as the runs filter of the LEET sidebar and `--state failed,crashed` keeps the runs in those states (@dmitryduev in https://github.com/wandb/wandb/pull/13235)
- `wandb leet summary` prints a run's state, latest metrics, config, the keys it logged with their last values and its last 50 console lines as one JSON object (@dmitryduev in https://github.com/wandb/wandb/pull/13236)
- `wandb leet console` prints the console output of a run from its local `.wandb` file as one JSON object, with ANSI escapes stripped: `--grep` and `--since` select lines, `--last` keeps the last N of them, `--after` pages through them and `--follow` keeps printing new lines as a running run writes them (@dmitryduev in https://github.com/wandb/wandb/pull/13571)
- `wandb leet system` prints the system metrics of a run (CPU, memory, GPU, disk, network) from its local `.wandb` file as one JSON object: the samples over time, or with `--bins N` their min, max, average and last value per bin with each metric's title and unit. `--keys 'system.gpu.*'`, `--since 10m` and `--last N` select samples (@dmitryduev in https://github.com/wandb/wandb/pull/13237)
- `wandb leet symon` lists your live runs on Linux and macOS with each run’s step, step rate and latest loss or another metric, plus CPU and memory usage per process tree. Press `1` to hide the pane or drag its border to resize it (@dmitryduev in https://github.com/wandb/wandb/pull/13023 and https://github.com/wandb/wandb/pull/13024)

### Changed

- `Artifact.link()` now defers fetching the linked artifact's membership aliases until `Artifact.aliases` is accessed, then fetches them in pages (@ibindlish in https://github.com/wandb/wandb/pull/13250)
- `Artifact.save()` now defers fetching the updated artifact's membership aliases until `Artifact.aliases` is accessed, then fetches them in pages (@ibindlish in https://github.com/wandb/wandb/pull/13258)

### Deprecated

- The `Run.start_time` property is deprecated and will be removed in a future version (@timoffex in https://github.com/wandb/wandb/pull/13533)

### Removed

- The `Run.starting_step` property, which was private, is removed. You can instead read `Run.step` immediately after `wandb.init()` (@timoffex in https://github.com/wandb/wandb/pull/13533)

### Fixed

- Long-running jobs on macOS no longer accumulate Mach port references as W&B samples memory usage (@dmitryduev in https://github.com/wandb/wandb/pull/13703)
- W&B records CPU times and thread counts on Linux even when the process name contains invalid UTF-8 (@dmitryduev in https://github.com/wandb/wandb/pull/13705)
- Concurrent Trainium monitors keep their own sampling intervals, and W&B resumes sampling if `neuron-monitor` exits (@dmitryduev in https://github.com/wandb/wandb/pull/13706 and https://github.com/wandb/wandb/pull/13707)
- Trainium runs launched with `torchrun` report the correct worker’s NeuronCore and host memory usage (@dmitryduev in https://github.com/wandb/wandb/pull/13708)
- NVIDIA DCGM profiling records PCIe and NVLink throughput and skips unavailable readings (@dmitryduev in https://github.com/wandb/wandb/pull/13709)
- TPU v2 and v3 runs keep per-device metrics on the correct device when using the gRPC fallback (@dmitryduev in https://github.com/wandb/wandb/pull/13710)
- Malformed TPU histograms can no longer cause excessive memory use when calculating percentiles (@dmitryduev in https://github.com/wandb/wandb/pull/13711)
- Corrected the `OnLinkArtifact` example to remove an unsupported alias filter (@matthoare117-wandb in https://github.com/wandb/wandb/pull/13661)
- `Run.scan_history()` no longer returns the same step twice when part of a run's history is archived (@jstack-wandb in https://github.com/wandb/wandb/pull/13636)
- System metrics timestamps no longer shift by the time it took to collect the sample (@dmitryduev in https://github.com/wandb/wandb/pull/13343)
- Referencing `run.settings` no longer raises an error if `stop_fn` or similar settings are set to non-pickleable values (@timoffex in https://github.com/wandb/wandb/pull/13520)
- `wandb.Settings` now preserves its previous values when an assignment conflicts with an existing `resume`, `resume_from`, or `fork_from` setting (@dmitryduev in https://github.com/wandb/wandb/pull/13611)
- Fixed `run.log()` modifying dicts nested in the logged dict: nested media and DataFrames were replaced with their serialized form, and nested custom charts were removed (@dmitryduev in https://github.com/wandb/wandb/pull/13517)
- `key in run.summary` and `for key in run.summary` no longer raise `KeyError` (@dmitryduev in https://github.com/wandb/wandb/pull/13547)
- `Registry.save()` no longer saves other staged changes when a rename is rejected, such as when the name is already taken (@gdecarvalhovaz-lgtm in https://github.com/wandb/wandb/pull/13376)
- `wandb init` no longer crashes when it asks which project to use (@dmitryduev in https://github.com/wandb/wandb/pull/13577)
- A `wandb.Api()` object no longer leaves an open connection to the W&B server and its memory behind after it is garbage collected. Connections now close after 90 seconds without use (@dmitryduev in https://github.com/wandb/wandb/pull/13615)
- A live run keeps attempting to upload run data during temporary W&B server outages. This feature requires server version >=0.88.0 (@guanw in https://github.com/wandb/wandb/pull/13461)
- `Run.scan_history()` and `wandb leet <run-url>` no longer read a partly downloaded run history file after a download was interrupted or while another process is downloading it (@dmitryduev in https://github.com/wandb/wandb/pull/13554)
- LEET no longer leaves out metrics logged as nested values named `count`, `size`, `width`, `height`, `path`, `format` or `caption`, which it took for the fields of a media value (@dmitryduev in https://github.com/wandb/wandb/pull/13566)
- Attempting to perform an invalid state change on sweeps (`wandb sweep --pause` on a PENDING sweep, for example), no longer produces an error with a noisy stack trace (@nathancy-wandb in https://github.com/wandb/wandb/pull/13351)
- Loading a Table or media object no longer loads saved models (pickled sklearn, PyTorch or Keras objects) that its JSON references; `Artifact.get()` of a saved model is unchanged (@dmitryduev in https://github.com/wandb/wandb/pull/13632)
- Files downloaded from W&B artifact storage are checked against their manifest digest before they enter the cache or the download directory (@dmitryduev in https://github.com/wandb/wandb/pull/13626)
- `Artifact.download(skip_cache=True)` no longer changes where later downloads in the same process are written (@dmitryduev in https://github.com/wandb/wandb/pull/13624)
- Artifact cache files written by wandb-core respect the umask instead of being world-writable (@dmitryduev in https://github.com/wandb/wandb/pull/13630)
- Launch agents in secure mode reject jobs that set `resource_args.kubernetes.configFile` (@dmitryduev in https://github.com/wandb/wandb/pull/13620)
- Setting the server address to `http://api.forge.coreweave.com` now raises an error that asks for HTTPS, as `http://api.wandb.ai` already did (@dmitryduev in https://github.com/wandb/wandb/pull/13660)
- Runs that are interrupted during `run.finish()` are no longer treated as broken and don't print an error when synced (@timoffex in https://github.com/wandb/wandb/pull/13694)
- In the experimental C# client, `Session.Authenticate()` now accepts valid API keys for accounts without a default entity and returns an empty string for those accounts (@dmitryduev in https://github.com/wandb/wandb/pull/13689)
- Importing `wandb` and exporting telemetry no longer trigger deprecation warnings from OpenTelemetry 1.46 (@dmitryduev in https://github.com/wandb/wandb/pull/13719)
