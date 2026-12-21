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

### Changed

- `EvalTable`s backed by the CoreWeave Evaluation Service can now have up to 100,000 rows instead of 10,000 (@kelu-wandb in https://github.com/wandb/wandb/pull/13415)

### Added

- `EvalTable` accepts a `key_column` that identifies each row's example, so evaluation comparisons match rows by that column's values instead of by their inputs or position. See: https://docs.wandb.ai/models/evaltables (@kelu-wandb in https://github.com/wandb/wandb/pull/13382)
- `Run.log_event()` records structured events for chart overlays (experimental; requires a W&B server that accepts run events) (@kr-igor in https://github.com/wandb/wandb/pull/13396)
