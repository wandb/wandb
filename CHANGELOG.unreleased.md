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

- The `Settings.clone()` method for safely deep-copying `wandb.Settings`. It can also be cloned with `copy.deepcopy()` (@timoffex in https://github.com/wandb/wandb/pull/13520)
- The `run.summary.items()` method, which returns all (key, value) pairs of a run's summary. Use `dict(run.summary.items())` to copy the summary, because `dict(run.summary)` runs in quadratic time (@dmitryduev in https://github.com/wandb/wandb/pull/13546)
- `wandb.Video` accepts an `audio` argument, a `wandb.Audio` that becomes the audio track of the logged video (@geoffhardy in https://github.com/wandb/wandb/pull/13522)
- `wandb.Audio` can be created from a `BytesIO` holding an encoded audio file (@geoffhardy in https://github.com/wandb/wandb/pull/13522)
- `wandb leet history --keys 'train/loss,val/*'` prints the metric series of a run from its local `.wandb` file as one JSON object: the logged rows, or with `--bins N` their min, max, average and last value per bin. `--last`, `--min-step`/`--max-step` and `--after` select rows, and `--follow` keeps printing new rows as a running run writes them (@dmitryduev in https://github.com/wandb/wandb/pull/13234)
- `wandb leet runs` lists the runs of a local wandb directory as one JSON object: how many runs are in each state, then the runs newest first with each run's state, exit code, last step, tags and notes, whether LEET has it selected or pinned, and with `--summary-keys 'val/loss,train/*'` its latest summary values. `--filter` takes the same queries as the runs filter of the LEET sidebar and `--state failed,crashed` keeps the runs in those states (@dmitryduev in https://github.com/wandb/wandb/pull/13235)
- `wandb leet summary` prints a run's state, latest metrics, config, the keys it logged with their last values and its last 50 console lines as one JSON object (@dmitryduev in https://github.com/wandb/wandb/pull/13236)
- `wandb leet console` prints the console output of a run from its local `.wandb` file as one JSON object, with ANSI escapes stripped: `--grep` and `--since` select lines, `--last` keeps the last N of them, `--after` pages through them and `--follow` keeps printing new lines as a running run writes them (@dmitryduev in https://github.com/wandb/wandb/pull/13571)
- `wandb leet system` prints the system metrics of a run (CPU, memory, GPU, disk, network) from its local `.wandb` file as one JSON object: the samples over time, or with `--bins N` their min, max, average and last value per bin with each metric's title and unit. `--keys 'system.gpu.*'`, `--since 10m` and `--last N` select samples (@dmitryduev in https://github.com/wandb/wandb/pull/13237)
- `wandb leet session` steers the LEET a user has open on a wandb directory, so a script or an agent can show what it found: `wandb leet session runs.select --params '{"filter": "cfg.lr>=0.001"}'` selects runs, `filter.set`, `metrics.focus`, `step.goto` and `runs.open` set a filter, focus a chart, put the crosshair on a step and open a run, `action` presses a key binding by name, and `status` reports what LEET shows (@dmitryduev in https://github.com/wandb/wandb/pull/13238)
- `wandb leet runs`, `wandb leet summary` and `wandb leet console` accept the URL of a W&B project or run and read it from the W&B server, so the same JSON works for local and remote runs (@dmitryduev in https://github.com/wandb/wandb/pull/13241)
- `wandb leet history` and `wandb leet system` accept the URL of a W&B run and read its metrics from the W&B server; the system metrics of a remote run come in bins, so pass `--bins N` (@dmitryduev in https://github.com/wandb/wandb/pull/13242)
- `wandb leet mcp` runs an MCP server for W&B runs over stdio, so an agent in an MCP host can list the runs of a wandb directory or of a W&B project on the server you are logged in to, read their metric series, summary, console output and system metrics, and steer the LEET a user has open, with the same JSON as the `wandb leet` commands (@dmitryduev in https://github.com/wandb/wandb/pull/13239)
- In MCP hosts that render apps, the `leet_view` tool of `wandb leet mcp` shows LEET charts: a list of the runs of a wandb directory or a W&B project and a chart per metric for the selected runs, which you can toggle by clicking and which refresh every 15 seconds while a run is still running. The agent sees which runs and metrics you are looking at (@dmitryduev in https://github.com/wandb/wandb/pull/13605)

### Changed

- `Artifact.link()` now defers fetching the linked artifact's membership aliases until `Artifact.aliases` is accessed, then fetches them in pages (@ibindlish in https://github.com/wandb/wandb/pull/13250)
- `Artifact.save()` now defers fetching the updated artifact's membership aliases until `Artifact.aliases` is accessed, then fetches them in pages (@ibindlish in https://github.com/wandb/wandb/pull/13258)

### Deprecated

- The `Run.start_time` property is deprecated and will be removed in a future version (@timoffex in https://github.com/wandb/wandb/pull/13533)

### Removed

- The `Run.starting_step` property, which was private, is removed. You can instead read `Run.step` immediately after `wandb.init()` (@timoffex in https://github.com/wandb/wandb/pull/13533)

### Fixed

- System metrics timestamps no longer shift by the time it took to collect the sample (@dmitryduev in https://github.com/wandb/wandb/pull/13343)
- Referencing `run.settings` no longer raises an error if `stop_fn` or similar settings are set to non-pickleable values (@timoffex in https://github.com/wandb/wandb/pull/13520)
- Fixed `run.log()` modifying dicts nested in the logged dict: nested media and DataFrames were replaced with their serialized form, and nested custom charts were removed (@dmitryduev in https://github.com/wandb/wandb/pull/13517)
- `key in run.summary` and `for key in run.summary` no longer raise `KeyError` (@dmitryduev in https://github.com/wandb/wandb/pull/13547)
- `Registry.save()` no longer saves other staged changes when a rename is rejected, such as when the name is already taken (@gdecarvalhovaz-lgtm in https://github.com/wandb/wandb/pull/13376)
- `wandb init` no longer crashes when it asks which project to use (@dmitryduev in https://github.com/wandb/wandb/pull/13577)
- A `wandb.Api()` object no longer leaves an open connection to the W&B server and its memory behind after it is garbage collected. Connections now close after 90 seconds without use (@dmitryduev in https://github.com/wandb/wandb/pull/13615)
- A live run keeps attempting to upload run data during temporary W&B server outages. This feature requires server version >=0.88.0 (@guanw in https://github.com/wandb/wandb/pull/13461)
- `Run.scan_history()` and `wandb leet <run-url>` no longer read a partly downloaded run history file after a download was interrupted or while another process is downloading it (@dmitryduev in https://github.com/wandb/wandb/pull/13554)
- LEET no longer leaves out metrics logged as nested values named `count`, `size`, `width`, `height`, `path`, `format` or `caption`, which it took for the fields of a media value (@dmitryduev in https://github.com/wandb/wandb/pull/13566)
- Attempting to perform an invalid state change on sweeps (`wandb sweep --pause` on a PENDING sweep, for example), no longer produces an error with a noisy stack trace (@nathancy-wandb in https://github.com/wandb/wandb/pull/13351)
- `wandb leet <directory>` no longer shows an empty workspace for a project directory: when the directory holds no runs but its `wandb` directory does, LEET opens that directory (@dmitryduev in https://github.com/wandb/wandb/pull/13609)
