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

- `EvalTable` input and output columns support HTML, Bokeh, Object3D point clouds, and PDB and CIF molecules (@domphan-wandb in https://github.com/wandb/wandb/pull/13444)

- `EvalTable` takes `key_column`, which names a column that identifies each row's example, so that eval comparisons match rows by its values instead of by their inputs or position (@kelu-wandb in https://github.com/wandb/wandb/pull/13382)
- On CES servers with image-list support, `EvalTable` input and output columns accept lists of up to 128 images (@domphan-wandb in https://github.com/wandb/wandb/pull/13341)

### Changed

- Hardened how the launch agent prepares a job's files: the job's Dockerfile, build context, dependency files and notebook entrypoint must stay inside the job's source directory, and jobs that point them elsewhere fail with a clear error. Files the agent generates are always written as regular files (@nicholaspun-wandb in https://github.com/wandb/wandb/pull/13486)
- `wandb.setup()` and the first `wandb.init()` in a process return about 180 ms sooner (@dmitryduev in https://github.com/wandb/wandb/pull/13508)
- `wandb.Api().artifact(...)` now defers fetching an artifact's collection membership aliases until `Artifact.aliases` is accessed, then fetches them in 1,000-alias pages (@ibindlish in https://github.com/wandb/wandb/pull/13183)
- `wandb.init()` collects the list of installed packages about 3 times faster, saving about 80 ms per run in an environment with 340 packages (@dmitryduev in https://github.com/wandb/wandb/pull/13509)
- Launch now accepts only positive integer values for `docker.user_id` when building job images, and rejects other values before the build starts (@nicholaspun-wandb in https://github.com/wandb/wandb/pull/13487)
- `Artifact.add_file()` and `Artifact.add_dir()` hash files faster on macOS, where adding 5,000 small files now takes about 1 second instead of 24 (@dmitryduev in https://github.com/wandb/wandb/pull/13512)

### Fixed

- The launch agent removes a job's temporary build context once the image is built or the build fails, instead of leaving it on disk (@nicholaspun-wandb in https://github.com/wandb/wandb/pull/13490)

### Removed

- Removed the private `x_server_side_derived_summary` setting (@timoffex in https://github.com/wandb/wandb/pull/13466)

### Fixed

- The Launch agent frees a job's slot even when reporting the job's failure to W&B errors, so it keeps picking up new jobs (@nicholaspun-wandb in https://github.com/wandb/wandb/pull/13331)
- Fixed `import wandb` failing when `typing_extensions` 4.8 or 4.9 is installed; `wandb` now requires `typing_extensions>=4.10` (@dmitryduev in https://github.com/wandb/wandb/pull/13503)
- Fixed system metrics collection hanging and leaving an unkillable process behind when a mounted file system other than the monitored ones stops responding (@dmitryduev in https://github.com/wandb/wandb/pull/13496)
- Fixed `wandb.setup()` hanging instead of raising an error when the W&B service fails to start (@dmitryduev in https://github.com/wandb/wandb/pull/13502)
- Launch reports a clear error when a job's Python version is malformed, before it generates the job's Dockerfile (@nicholaspun-wandb in https://github.com/wandb/wandb/pull/13488)
- Passing a `bokeh.document.Document` to `wandb.data_types.Bokeh` now creates the media file needed for logging (@domphan-wandb in https://github.com/wandb/wandb/pull/13444)
