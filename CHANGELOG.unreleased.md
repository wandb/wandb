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

- Recognize Backblaze B2 S3-compatible endpoints (`s3.<region>.backblazeb2.com`) and enforce virtual-hosted-style addressing for them, mirroring the existing CoreWeave handling. Also set `user_agent_extra="wandb/<version>"` on every boto3 `Config` built by the S3 storage handler (AWS or otherwise) so server-side request logs can identify the W&B SDK as the caller (@goanpeca in https://github.com/wandb/wandb/pull/11938)

### Changed

- `wandb.Api().artifact(...)` now defers fetching an artifact's collection membership aliases until `Artifact.aliases` is accessed, then fetches them in 1,000-alias pages (@ibindlish in https://github.com/wandb/wandb/pull/13183)
