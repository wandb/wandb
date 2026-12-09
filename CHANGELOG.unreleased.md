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

- `EvalTable` takes `key_column`, which names a column that identifies each row's example, so that eval comparisons match rows by its values instead of by their inputs or position (@kelu-wandb in https://github.com/wandb/wandb/pull/13382)
- Offline runs can log `EvalTable`, and `wandb sync` uploads the tables (@kelu-wandb in https://github.com/wandb/wandb/pull/13405)
- The `Settings.clone()` method for safely deep-copying `wandb.Settings`. It can also be cloned with `copy.deepcopy()` (@timoffex in https://github.com/wandb/wandb/pull/13520)
- The `run.summary.items()` method, which returns all (key, value) pairs of a run's summary. Use `dict(run.summary.items())` to copy the summary, because `dict(run.summary)` runs in quadratic time (@dmitryduev in https://github.com/wandb/wandb/pull/13546)

### Changed

- `Artifact.link()` now defers fetching the linked artifact's membership aliases until `Artifact.aliases` is accessed, then fetches them in pages (@ibindlish in https://github.com/wandb/wandb/pull/13250)
- `Artifact.save()` now defers fetching the updated artifact's membership aliases until `Artifact.aliases` is accessed, then fetches them in pages (@ibindlish in https://github.com/wandb/wandb/pull/13258)
- `run.log()` now raises an error for a CES `EvalTable` media cell of 3.5 MB or more, instead of logging the cell as null with a warning (@kelu-wandb in https://github.com/wandb/wandb/pull/13328)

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
- A live run keeps attempting to upload run data during temporary W&B server outages. This feature requires server version >=0.88.0 (@guanw in https://github.com/wandb/wandb/pull/13461)
