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

- `wandb.Video` accepts an `audio` argument, a `wandb.Audio` that becomes the audio track of the logged video (@geoffhardy in https://github.com/wandb/wandb/pull/13522)
- `wandb.Audio` can be created from a `BytesIO` holding an encoded audio file (@geoffhardy in https://github.com/wandb/wandb/pull/13522)
