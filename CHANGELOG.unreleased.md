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
- Recognize Backblaze B2 S3-compatible endpoints (`s3.<region>.backblazeb2.com`) and enforce virtual-hosted-style addressing for them, mirroring the existing CoreWeave handling. Also set `user_agent_extra="wandb/<version>"` on every boto3 `Config` built by the S3 storage handler (AWS or otherwise) so server-side request logs can identify the W&B SDK as the caller (@goanpeca in https://github.com/wandb/wandb/pull/11938)

### Changed

- `Artifact.link()` now defers fetching the linked artifact's membership aliases until `Artifact.aliases` is accessed, then fetches them in pages (@ibindlish in https://github.com/wandb/wandb/pull/13250)
- `Artifact.save()` now defers fetching the updated artifact's membership aliases until `Artifact.aliases` is accessed, then fetches them in pages (@ibindlish in https://github.com/wandb/wandb/pull/13258)

### Deprecated

- The `Run.start_time` property is deprecated and will be removed in a future version (@timoffex in https://github.com/wandb/wandb/pull/13533)

### Removed

- The `Run.starting_step` property, which was private, is removed. You can instead read `Run.step` immediately after `wandb.init()` (@timoffex in https://github.com/wandb/wandb/pull/13533)

### Fixed

- Referencing `run.settings` no longer raises an error if `stop_fn` or similar settings are set to non-pickleable values (@timoffex in https://github.com/wandb/wandb/pull/13520)
- Fixed `run.log()` modifying dicts nested in the logged dict: nested media and DataFrames were replaced with their serialized form, and nested custom charts were removed (@dmitryduev in https://github.com/wandb/wandb/pull/13517)
- `Registry.save()` no longer saves other staged changes when a rename is rejected, such as when the name is already taken (@gdecarvalhovaz-lgtm in https://github.com/wandb/wandb/pull/13376)
- A live run keeps attempting to upload run data during temporary W&B server outages. This feature requires server version >=0.88.0 (@guanw in https://github.com/wandb/wandb/pull/13461)
