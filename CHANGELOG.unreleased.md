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
- `wandb.Video` accepts an `audio` argument, a `wandb.Audio` that becomes the audio track of the logged video (@geoffhardy in https://github.com/wandb/wandb/pull/13522)
- `wandb.Audio` can be created from a `BytesIO` holding an encoded audio file (@geoffhardy in https://github.com/wandb/wandb/pull/13522)

### Fixed

- Referencing `run.settings` no longer raises an error if `stop_fn` or similar settings are set to non-pickleable values (@timoffex in https://github.com/wandb/wandb/pull/13520)
- `wandb.Audio` accepts `float16` arrays and PyTorch tensors that require gradients, and no longer writes corrupted audio for arrays with non-native byte order (@geoffhardy in https://github.com/wandb/wandb/pull/13522)
