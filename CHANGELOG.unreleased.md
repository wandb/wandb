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

### Deprecated

- The `Run.start_time` property is deprecated and will be removed in a future version (@timoffex in https://github.com/wandb/wandb/pull/13533)

### Removed

- The `Run.starting_step` property, which was private, is removed. You can instead read `Run.step` immediately after `wandb.init()` (@timoffex in https://github.com/wandb/wandb/pull/13533)

### Fixed

- Building artifacts from several threads at once, for example listing artifact collections in parallel with `wandb.Api`, could raise `KeyError` from the artifact instance cache (@sarankumar1325 in https://github.com/wandb/wandb/pull/13262)
- `Artifact.link()` and `Run.link_artifact()` warn when the target collection name contains `:` (for example `my-coll:prod`) and point to the `aliases` argument for adding aliases (@mrobers1982 in https://github.com/wandb/wandb/pull/13321)
- `Api.automations()` lists push notification automations (@nicholaspun-wandb in https://github.com/wandb/wandb/pull/13282)
- Installing `wandb` from source on Android (Termux) now builds for Android instead of failing on a glibc Linux Rust target (@dmitryduev in https://github.com/wandb/wandb/pull/13289)
- Launch agents in secure mode now reject jobs with SageMaker or Vertex resource arguments (@nicholaspun-wandb in https://github.com/wandb/wandb/pull/13202)
- In LEET, a remote run opened before it logged any history did not update its state, summary or system metrics while it was running (@dmitryduev in https://github.com/wandb/wandb/pull/13221)
- `wandb leet symon` scaled the GPU PCIe and NVLink throughput charts and the Trainium memory charts by 1024³ on top of the bytes that the monitor reports, so their y-axis labels read like `7.67e+09GB/s` instead of `7.67GB/s` (@dmitryduev in https://github.com/wandb/wandb/pull/13191)
- System metrics were not collected when `TMPDIR` was longer than about 60 characters or on a filesystem without Unix socket support (@dmitryduev in https://github.com/wandb/wandb/pull/13200)
- System metrics were not collected when the temp directory was missing or not writable (@dmitryduev in https://github.com/wandb/wandb/pull/13204)
- Reduced artifact upload request batch sizes to lower the risk of backend timeouts when logging artifacts with many files (@pinglei in https://github.com/wandb/wandb/pull/13198).
- `File.download()` no longer fails with `invalid URL escape` when a file name contains a `%` (@jacobromero in https://github.com/wandb/wandb/pull/13177)
- `wandb.watch` histograms are now correctly displayed for parameters and gradients where all values are identical (@jacobromero in https://github.com/wandb/wandb/pull/13260)
- `wandb sync` of an offline run now uploads the run's artifacts, such as tables and models, to the entity and project the run is synced to, including with `--entity` and `--project` (@pinglei in https://github.com/wandb/wandb/pull/13280)
- The Launch agent frees a job's slot even when reporting the job's failure to W&B errors, so it keeps picking up new jobs (@nicholaspun-wandb in https://github.com/wandb/wandb/pull/13331)
- Referencing `run.settings` no longer raises an error if `stop_fn` or similar settings are set to non-pickleable values (@timoffex in https://github.com/wandb/wandb/pull/13520)
- Fixed `run.log()` modifying dicts nested in the logged dict: nested media and DataFrames were replaced with their serialized form, and nested custom charts were removed (@dmitryduev in https://github.com/wandb/wandb/pull/13517)
- `Registry.save()` no longer saves other staged changes when a rename is rejected, such as when the name is already taken (@gdecarvalhovaz-lgtm in https://github.com/wandb/wandb/pull/13376)
