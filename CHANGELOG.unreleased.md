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

### Fixed

- Linking an artifact to a registry that doesn't exist now appends a hint explaining how to create it with `wandb.Api().create_registry()` or in CoreWeave Forge (@mrobers1982 in https://github.com/wandb/wandb/pull/13330)
