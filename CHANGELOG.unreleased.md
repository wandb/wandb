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

### Notable Changes

- `Run.start_time` is deprecated and the private `Run.starting_step` property has been removed. Outside shared mode, read `run.step` right after `wandb.init()` to get the starting step.

### Added

- **System metrics**
  - Select metrics with `x_stats_keep` (default `["*"]`) and exclude them with `x_stats_drop` (default `[]`). For example, `wandb.Settings(x_stats_drop=["host.network"])` omits network readings even if `x_stats_keep` selects them (@dmitryduev in https://github.com/wandb/wandb/pull/13674, https://github.com/wandb/wandb/pull/13675, https://github.com/wandb/wandb/pull/13676)
  - The SDK now tracks process CPU time on Linux and macOS, plus memory usage per NVIDIA MIG instance when available (@dmitryduev in https://github.com/wandb/wandb/pull/13302, https://github.com/wandb/wandb/pull/13314, https://github.com/wandb/wandb/pull/13339, https://github.com/wandb/wandb/pull/13617, https://github.com/wandb/wandb/pull/13392)
- `run.summary.items()` returns all key-value pairs in a live run's summary. Use `dict(run.summary.items())` to copy it in one read (@dmitryduev in https://github.com/wandb/wandb/pull/13546)
- `wandb.Video("clip.mp4", audio=wandb.Audio("speech.wav"))` adds or replaces a video's audio track without changing the original file. `wandb.Audio` also accepts encoded audio from an `io.BytesIO` buffer (@geoffhardy in https://github.com/wandb/wandb/pull/13522)
- `Settings.clone()` and `copy.deepcopy()` copy mutable settings and preserve callbacks (@timoffex in https://github.com/wandb/wandb/pull/13520)
- **W&B LEET commands for local runs** return JSON. Single-run commands read the newest run unless you specify a name or ID with `--run`.
  - `wandb leet runs` lists runs newest first. Filter by state with `--state failed,crashed` or compare metrics with `--summary-keys 'val/loss,train/*'` (@dmitryduev in https://github.com/wandb/wandb/pull/13235)
  - `wandb leet summary` shows a run's state, configuration, latest metric values and last 50 console lines (@dmitryduev in https://github.com/wandb/wandb/pull/13236)
  - `wandb leet history --keys 'train/loss,val/*'` prints matching metrics by step. Use `--follow` to stream new rows or `--bins N` to summarize a long history (@dmitryduev in https://github.com/wandb/wandb/pull/13568, https://github.com/wandb/wandb/pull/13234, https://github.com/wandb/wandb/pull/13569, https://github.com/wandb/wandb/pull/13570)
  - `wandb leet system` shows the last 10 samples of system metrics by default. Use `--since 10m` for the last 10 minutes or `--bins N` to summarize the samples (@dmitryduev in https://github.com/wandb/wandb/pull/13237)
  - `wandb leet console` prints console output without terminal escape sequences. Use `--grep` to filter lines or `--follow` to stream new ones (@dmitryduev in https://github.com/wandb/wandb/pull/13571)
- On Linux and macOS, `wandb leet symon` has a new pane showing each live run's step, step rate, latest loss or other metric, and CPU and memory usage. Press `1` to toggle it or drag its border to resize it (@dmitryduev in https://github.com/wandb/wandb/pull/13023, https://github.com/wandb/wandb/pull/13024)

### Changed

- `Artifact.link()` and `Artifact.save()` defer fetching aliases until you read `Artifact.aliases`. This requires W&B Server 0.86.4 or later with alias pagination enabled (@ibindlish in https://github.com/wandb/wandb/pull/13250, https://github.com/wandb/wandb/pull/13258)
- For projects with incremental summary updates enabled, the SDK uploads only the summary values that changed (@vas28r13 in https://github.com/wandb/wandb/pull/13342)

### Deprecated

- `Run.start_time` will be removed in a future release. It now reports when you called `wandb.init()`, even when resuming a run (@timoffex in https://github.com/wandb/wandb/pull/13533)

### Removed

- The private `Run.starting_step` property has been removed (@timoffex in https://github.com/wandb/wandb/pull/13533)

### Fixed

- `wandb init` once again lists up to 10 projects instead of crashing at the project prompt. This was a regression in 0.30.0 (@dmitryduev in https://github.com/wandb/wandb/pull/13577, https://github.com/wandb/wandb/pull/13579)
- **Logging and uploads**
  - `run.log()` no longer modifies nested dictionaries you pass to it. Previously it replaced media and DataFrames with their serialized values and removed custom charts (@dmitryduev in https://github.com/wandb/wandb/pull/13517)
  - `key in run.summary` and `for key in run.summary` no longer raise an error on live runs (@dmitryduev in https://github.com/wandb/wandb/pull/13547)
  - If you interrupt `run.finish()`, `wandb sync` no longer reports a broken run and the SDK no longer crashes with `sync_tensorboard=True` (@timoffex in https://github.com/wandb/wandb/pull/13694, https://github.com/wandb/wandb/pull/13695)
  - With W&B Server 0.88.0 or later, live runs can retry uploads for up to two hours if a proxy returns HTTP 404 during an outage. Previously, uploads stopped for the rest of the run (@guanw in https://github.com/wandb/wandb/pull/13461)
- **Run history**
  - `Run.scan_history()` no longer returns the same step twice when part of a run's history is archived (@jstack-wandb in https://github.com/wandb/wandb/pull/13636)
  - `Run.scan_history()` and `wandb leet <run-url>` no longer read partial history files after an interrupted download or while another process downloads the same run (@dmitryduev in https://github.com/wandb/wandb/pull/13554)
- **Run settings**
  - Reading `run.settings` no longer fails when a callback such as `stop_fn` can't be pickled (@timoffex in https://github.com/wandb/wandb/pull/13520)
  - `wandb.Settings` keeps its current values if you try to set conflicting `resume`, `resume_from` or `fork_from` values (@dmitryduev in https://github.com/wandb/wandb/pull/13611)
  - `wandb.Settings` now rejects `http://api.forge.coreweave.com` as a server address. Use `https://api.forge.coreweave.com` instead (@dmitryduev in https://github.com/wandb/wandb/pull/13660)
- System metrics are now timestamped at the start of each sample, even when collection is slow (@dmitryduev in https://github.com/wandb/wandb/pull/13343)
- W&B LEET now charts nested metrics such as `stats.count` that it previously mistook for media fields (@dmitryduev in https://github.com/wandb/wandb/pull/13566)
- `wandb.plot.roc_curve` and `wandb.plot.pr_curve` (and the `wandb.sklearn` plots that use them) no longer score a class with another class's column of `y_probas` when `y_true` is missing some classes (@David-Wu1119 in https://github.com/wandb/wandb/pull/13097)
- **Connections**
  - `wandb.Api()` now closes idle connections after 90 seconds. Creating and discarding API objects no longer leaks connections and memory (@dmitryduev in https://github.com/wandb/wandb/pull/13615)
  - Retried API requests no longer forward credentials when redirected outside the configured server URL (@dmitryduev in https://github.com/wandb/wandb/pull/13628)
  - The local W&B service now authenticates incoming TCP connections on `localhost` (@dmitryduev in https://github.com/wandb/wandb/pull/13627)
- **Artifacts and registries**
  - `Artifact.download(skip_cache=True)` no longer changes where concurrent or later downloads in the same process save their files (@dmitryduev in https://github.com/wandb/wandb/pull/13624)
  - Downloads from W&B artifact storage fail if a file's checksum differs from the manifest. The SDK checks the file before caching or saving it (@dmitryduev in https://github.com/wandb/wandb/pull/13626)
  - Artifact downloads no longer follow symbolic links outside the download directory. Artifact and run file downloads also reject paths with a Windows drive prefix after normalization (@dmitryduev in https://github.com/wandb/wandb/pull/13625, https://github.com/wandb/wandb/pull/13693)
  - New artifact cache files respect the process's `umask`. Some were previously writable by all users (@dmitryduev in https://github.com/wandb/wandb/pull/13630)
  - Loading a table or media object no longer loads the scikit-learn, PyTorch or Keras models it references. Load a model explicitly with `Artifact.get()` (@dmitryduev in https://github.com/wandb/wandb/pull/13632)
  - `Registry.save()` no longer saves other pending changes when a rename fails, for example because the name is taken (@gdecarvalhovaz-lgtm in https://github.com/wandb/wandb/pull/13376)
  - The `OnLinkArtifact` example no longer uses an unsupported alias filter. To trigger an automation when an alias is assigned, use `OnAddArtifactAlias` (@matthoare117-wandb in https://github.com/wandb/wandb/pull/13661)
- `wandb sweep` reports invalid state changes, such as `--pause` on a pending sweep, with an error message instead of a stack trace (@nathancy-wandb in https://github.com/wandb/wandb/pull/13351)
- Launch agents in secure mode reject jobs that set `resource_args.kubernetes.configFile`. Configure Kubernetes on the agent instead (@dmitryduev in https://github.com/wandb/wandb/pull/13620)
- Importing `wandb` and exporting logs no longer trigger deprecation warnings from OpenTelemetry 1.46 (@dmitryduev in https://github.com/wandb/wandb/pull/13719)
- SDK debug logs no longer include API keys from run settings or credentials from system metrics requests (@dmitryduev in https://github.com/wandb/wandb/pull/13629)
- In the experimental C# client, `Session.Authenticate()` now accepts valid API keys for accounts without a default entity and returns an empty string (@dmitryduev in https://github.com/wandb/wandb/pull/13689)
