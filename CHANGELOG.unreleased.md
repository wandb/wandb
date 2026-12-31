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

- The experimental Rust SDK can sign in to W&B and log metrics, config and summaries for online and offline runs through `wandb-core` (@dmitryduev in https://github.com/wandb/wandb/pull/12166, https://github.com/wandb/wandb/pull/13682, https://github.com/wandb/wandb/pull/13683, https://github.com/wandb/wandb/pull/13684, https://github.com/wandb/wandb/pull/13685, https://github.com/wandb/wandb/pull/13686)
- `Run.log_event()` records structured events for chart overlays (experimental; requires a W&B server that accepts run events) (@kr-igor in https://github.com/wandb/wandb/pull/13396)

### Fixed

- `wandb.Table.add_column()` no longer changes the original list of column names or other tables created from it (@dmitryduev in https://github.com/wandb/wandb/pull/13750)
