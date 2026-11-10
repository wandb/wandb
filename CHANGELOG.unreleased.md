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
- `Registry.import_from_huggingface()` imports a Hugging Face model repo into a registry collection server-side, with `Api.check_huggingface_source()`, `Api.huggingface_import()`, and `Api.huggingface_imports()` to check, monitor, and list imports. (@gdecarvalhovaz-lgtm in https://github.com/wandb/wandb/pull/13352)

### Deprecated

- The `Run.start_time` property is deprecated and will be removed in a future version (@timoffex in https://github.com/wandb/wandb/pull/13533)

### Removed

- The `Run.starting_step` property, which was private, is removed. You can instead read `Run.step` immediately after `wandb.init()` (@timoffex in https://github.com/wandb/wandb/pull/13533)

### Fixed

- Referencing `run.settings` no longer raises an error if `stop_fn` or similar settings are set to non-pickleable values (@timoffex in https://github.com/wandb/wandb/pull/13520)
- Fixed `run.log()` modifying dicts nested in the logged dict: nested media and DataFrames were replaced with their serialized form, and nested custom charts were removed (@dmitryduev in https://github.com/wandb/wandb/pull/13517)
- `Registry.save()` no longer saves other staged changes when a rename is rejected, such as when the name is already taken (@gdecarvalhovaz-lgtm in https://github.com/wandb/wandb/pull/13376)
