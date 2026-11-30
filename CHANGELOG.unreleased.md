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

- `wandb.Api().artifact(...)` now defers fetching an artifact's collection membership aliases until `Artifact.aliases` is accessed, then fetches them in 1,000-alias pages (@ibindlish in https://github.com/wandb/wandb/pull/13183)

### Removed

- Removed the private `x_server_side_derived_summary` setting (@timoffex in https://github.com/wandb/wandb/pull/13466)

### Fixed

- The Launch agent frees a job's slot even when reporting the job's failure to W&B errors, so it keeps picking up new jobs (@nicholaspun-wandb in https://github.com/wandb/wandb/pull/13331)
- `Api.artifacts()` and the other public API artifact lookups (artifact types, artifact collections, collection aliases and `Artifact.files()`) say which project, artifact type, collection or version was not found or is not accessible, instead of `Unable to parse ... response data` or `Could not find artifact type` (@mrobers1982 in https://github.com/wandb/wandb/pull/13350)
