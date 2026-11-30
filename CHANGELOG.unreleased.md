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
- Launch now accepts only positive integer values for `docker.user_id` when building job images, and rejects other values before the build starts (@nicholaspun-wandb in https://github.com/wandb/wandb/pull/13487)

### Removed

- Removed the private `x_server_side_derived_summary` setting (@timoffex in https://github.com/wandb/wandb/pull/13466)

### Fixed

- The Launch agent frees a job's slot even when reporting the job's failure to W&B errors, so it keeps picking up new jobs (@nicholaspun-wandb in https://github.com/wandb/wandb/pull/13331)
- Fixed system metrics collection hanging and leaving an unkillable process behind when a mounted file system other than the monitored ones stops responding (@dmitryduev in https://github.com/wandb/wandb/pull/13496)
- Fixed `wandb.setup()` hanging instead of raising an error when the W&B service fails to start (@dmitryduev in https://github.com/wandb/wandb/pull/13502)
- Launch now accepts only `MAJOR.MINOR` or `MAJOR.MINOR.PATCH` Python versions from job runtimes and launch specs when building job images, and rejects other values before the build starts (@nicholaspun-wandb in https://github.com/wandb/wandb/pull/PRNUM)
- Launch now accepts only `MAJOR.MINOR` or `MAJOR.MINOR.PATCH` Python versions from job runtimes and launch specs when building job images, and rejects other values before the build starts (@nicholaspun-wandb in https://github.com/wandb/wandb/pull/13488)
- Launch reports a clear error when a job's Python version is malformed, before it generates the job's Dockerfile (@nicholaspun-wandb in https://github.com/wandb/wandb/pull/13488)
