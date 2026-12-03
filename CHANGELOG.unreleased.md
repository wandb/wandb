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

- `wandb.Video` now accepts optional `audio_data` and `audio_sample_rate` arguments to encode raw video arrays/tensors with synchronized audio directly without saving to disk first; for batched arrays a single audio track spans the tiled grid video (@geoffhardy in https://github.com/wandb/wandb/pull/13484)

### Changed

- `wandb.Api().artifact(...)` now defers fetching an artifact's collection membership aliases until `Artifact.aliases` is accessed, then fetches them in 1,000-alias pages (@ibindlish in https://github.com/wandb/wandb/pull/13183)

### Removed

- Removed the private `x_server_side_derived_summary` setting (@timoffex in https://github.com/wandb/wandb/pull/13466)
