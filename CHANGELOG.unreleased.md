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

- The private `Run.starting_step` property has been removed and `Run.start_time` is deprecated. Outside shared mode, read `run.step` immediately after `wandb.init()` to get the starting step.
- If you use `http://api.forge.coreweave.com` as your server address, switch to `https://api.forge.coreweave.com`.
- Launch agents in secure mode now reject jobs that set `resource_args.kubernetes.configFile`. Configure Kubernetes on the agent instead.

### Added

- System metrics
  - Choose which system metrics to record with `x_stats_keep` (default `["*"]`) and `x_stats_drop` (default `[]`). For example, `wandb.Settings(x_stats_drop=["host.network"])` excludes network readings even if `x_stats_keep` selects them (@dmitryduev in https://github.com/wandb/wandb/pull/13674, https://github.com/wandb/wandb/pull/13675, https://github.com/wandb/wandb/pull/13676)
  - Local `.wandb` files now include process CPU time on Linux and macOS. For NVIDIA GPUs in MIG mode, they also record memory use per instance when available (@dmitryduev in https://github.com/wandb/wandb/pull/13302, https://github.com/wandb/wandb/pull/13314, https://github.com/wandb/wandb/pull/13339, https://github.com/wandb/wandb/pull/13617)
- `run.summary.items()` returns all key-value pairs in a live run's summary. Use `dict(run.summary.items())` to copy it in one read, even for large summaries (@dmitryduev in https://github.com/wandb/wandb/pull/13546)
- `wandb.Video("clip.mp4", audio=wandb.Audio("speech.wav"))` adds or replaces the audio track without changing the original file. `wandb.Audio` also accepts encoded audio in an `io.BytesIO` buffer (@geoffhardy in https://github.com/wandb/wandb/pull/13522)
- `Settings.clone()` and `copy.deepcopy()` make independent copies of mutable settings while preserving callbacks (@timoffex in https://github.com/wandb/wandb/pull/13520)
- New W&B LEET commands print local run data as JSON. Single-run commands default to the newest run and accept `--run` to select another by name or ID.
  - `wandb leet runs` lists runs newest first, with their states, last steps, tags and notes. Filter with `--state failed,crashed` or compare metrics with `--summary-keys 'val/loss,train/*'` (@dmitryduev in https://github.com/wandb/wandb/pull/13235)
  - `wandb leet summary` shows a run's state, configuration, latest metric values and last 50 console lines (@dmitryduev in https://github.com/wandb/wandb/pull/13236)
  - `wandb leet history --keys 'train/loss,val/*'` prints matching metrics by step. Use `--follow` to stream new rows or `--bins N` to see the minimum, maximum, average and last value in each bin (@dmitryduev in https://github.com/wandb/wandb/pull/13568, https://github.com/wandb/wandb/pull/13234, https://github.com/wandb/wandb/pull/13569, https://github.com/wandb/wandb/pull/13570)
  - `wandb leet system` shows the last 10 samples of system metrics such as CPU, memory and GPU usage. Use `--since 10m` to select a time range or `--bins N` to summarize the samples (@dmitryduev in https://github.com/wandb/wandb/pull/13237)
  - `wandb leet console` prints console output without terminal escape sequences. Use `--grep` to filter lines or `--follow` to stream new ones (@dmitryduev in https://github.com/wandb/wandb/pull/13571)
- On Linux and macOS, `wandb leet symon` shows each live run's step, step rate, latest loss or other metric, and CPU and memory usage. Press `1` to toggle the runs pane or drag its border to resize it (@dmitryduev in https://github.com/wandb/wandb/pull/13023, https://github.com/wandb/wandb/pull/13024)

### Changed

- On W&B Server 0.86.4 or later with alias pagination enabled, `Artifact.link()` and `Artifact.save()` no longer fetch all aliases up front. The SDK fetches them in pages of 1,000 when you access `Artifact.aliases` (@ibindlish in https://github.com/wandb/wandb/pull/13250, https://github.com/wandb/wandb/pull/13258)
- For projects with incremental summary updates enabled, the SDK reduces upload traffic by sending only the changes to a run's summary. Other projects still receive the full summary (@vas28r13 in https://github.com/wandb/wandb/pull/13342)

### Deprecated

- `Run.start_time` is deprecated and will be removed in a future release. It now reports when you called `wandb.init()`, even when resuming a run (@timoffex in https://github.com/wandb/wandb/pull/13533)

### Removed

- The private `Run.starting_step` property has been removed. Outside `mode="shared"`, use `run.step` immediately after `wandb.init()` instead (@timoffex in https://github.com/wandb/wandb/pull/13533)

### Fixed

- `wandb init` once again lists up to 10 projects to choose from instead of crashing at the prompt. This was a regression in 0.30.0 (@dmitryduev in https://github.com/wandb/wandb/pull/13577, https://github.com/wandb/wandb/pull/13579)
- With W&B Server 0.88.0 or later, a live run can retry uploads for up to two hours if a proxy returns HTTP 404 during an outage. Previously, uploads stopped for the rest of the run (@guanw in https://github.com/wandb/wandb/pull/13461)
- Interrupting `run.finish()` no longer causes `wandb sync` to report a broken run or the SDK to crash with `sync_tensorboard=True` (@timoffex in https://github.com/wandb/wandb/pull/13694, https://github.com/wandb/wandb/pull/13695)
- `run.log()` no longer modifies nested dictionaries you pass to it. Previously it replaced media and DataFrames with their serialized values and removed custom charts (@dmitryduev in https://github.com/wandb/wandb/pull/13517)
- `key in run.summary` and `for key in run.summary` no longer raise an error on live runs (@dmitryduev in https://github.com/wandb/wandb/pull/13547)
- Run history
  - `Run.scan_history()` no longer returns the same step twice when part of a run's history is archived (@jstack-wandb in https://github.com/wandb/wandb/pull/13636)
  - `Run.scan_history()` and `wandb leet <run-url>` no longer read partial history files after interrupted downloads or while another process is downloading the same run (@dmitryduev in https://github.com/wandb/wandb/pull/13554)
- `wandb.Api()` closes idle server connections after 90 seconds. Previously, creating and discarding API objects could leave connections open and tie up memory (@dmitryduev in https://github.com/wandb/wandb/pull/13615)
- System metrics are now timestamped when sampling starts. Previously, slow collection shifted timestamps by the time it took to gather each sample (@dmitryduev in https://github.com/wandb/wandb/pull/13343)
- W&B LEET now charts nested metrics such as `stats.count` that it previously mistook for media fields (@dmitryduev in https://github.com/wandb/wandb/pull/13566)
- Run settings
  - Reading `run.settings` no longer fails when a callback such as `stop_fn` can't be pickled (@timoffex in https://github.com/wandb/wandb/pull/13520)
  - `wandb.Settings` keeps its previous values if you try to set conflicting values for `resume`, `resume_from` or `fork_from` (@dmitryduev in https://github.com/wandb/wandb/pull/13611)
- Artifacts and registries
  - `Artifact.download(skip_cache=True)` no longer changes where concurrent or later downloads in the same process save their files (@dmitryduev in https://github.com/wandb/wandb/pull/13624)
  - `Registry.save()` no longer saves other pending changes when a rename fails, for example because the name is already taken (@gdecarvalhovaz-lgtm in https://github.com/wandb/wandb/pull/13376)
  - The `OnLinkArtifact` example no longer uses an unsupported alias filter. To trigger an automation when an alias is assigned, use `OnAddArtifactAlias` (@matthoare117-wandb in https://github.com/wandb/wandb/pull/13661)
- `wandb sweep` now reports invalid state changes, such as trying to pause a pending sweep with `--pause`, without a stack trace (@nathancy-wandb in https://github.com/wandb/wandb/pull/13351)
- Importing `wandb` and exporting logs no longer trigger deprecation warnings from OpenTelemetry 1.46 (@dmitryduev in https://github.com/wandb/wandb/pull/13719)
- In the experimental C# client, `Session.Authenticate()` now accepts valid API keys for accounts without a default entity and returns an empty string (@dmitryduev in https://github.com/wandb/wandb/pull/13689)

### Security

- Credentials and connections
  - SDK debug logs no longer include API keys from run settings or credentials from system metrics requests (@dmitryduev in https://github.com/wandb/wandb/pull/13629)
  - Retried API requests no longer forward credentials if redirected outside the configured server URL (@dmitryduev in https://github.com/wandb/wandb/pull/13628)
  - The SDK requires HTTPS for CoreWeave Forge API addresses such as `https://api.forge.coreweave.com`, as it already did for `https://api.wandb.ai` (@dmitryduev in https://github.com/wandb/wandb/pull/13660)
  - The local W&B service now authenticates incoming TCP connections on `localhost` (@dmitryduev in https://github.com/wandb/wandb/pull/13627)
- Artifacts and files
  - Loading a table or media object no longer loads saved scikit-learn, PyTorch or Keras models it references. You can still load a model explicitly with `Artifact.get()` (@dmitryduev in https://github.com/wandb/wandb/pull/13632)
  - Downloads from W&B artifact storage now fail if the file's checksum differs from its manifest entry. The SDK checks the file before caching it or placing it in the download directory (@dmitryduev in https://github.com/wandb/wandb/pull/13626)
  - Artifact downloads reject symbolic links that point outside the download directory. Artifact and run file downloads also reject paths that start with a Windows drive letter after normalization (@dmitryduev in https://github.com/wandb/wandb/pull/13625, https://github.com/wandb/wandb/pull/13693)
  - New artifact cache files respect the process's `umask`. Previously, some files were writable by all users (@dmitryduev in https://github.com/wandb/wandb/pull/13630)
- Launch agents in secure mode reject jobs that override the agent's Kubernetes configuration with `resource_args.kubernetes.configFile` (@dmitryduev in https://github.com/wandb/wandb/pull/13620)
