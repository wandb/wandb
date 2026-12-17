# Immediate run-file uploads

`await run.save(path, base_path=None, policy="now")` reads one regular file
into memory, uploads the bytes and returns a list containing its run-relative
name. Relative paths start from the current working directory. An absolute
path with no base preserves its last directory. Supply the containing
directory as `base_path` for just the filename. The helper rejects traversal,
symlinks under the base, globs, directories and policies other than `now`.
Use a stable local directory while saving.

The finish helper uploads `config.yaml` with a `value` wrapper per setting
and `wandb-summary.json` from the final run state. Both contain UTF-8 JSON,
which is valid YAML 1.2. Invoke the helper after merging pending logs and
before sending FileStream completion.

The authenticated transport requests URLs with `CreateRunFiles@go` and
reports successful uploads with FileStream's `uploaded` field. Each PUT uses
a fresh connection without API credentials, proxy handling or redirects.
Production uploads require an absolute HTTPS URL with a recognized signature
parameter. TLS verifies the server certificate and hostname. The object
store verifies the signature. Trust the configured API to choose the correct
storage host. Plain HTTP is restricted to paired loopback test endpoints.

This experimental path has no watcher, automatic retries, multipart upload,
deduplication or local journal replay. A failure can leave a partial batch.
Test without any network access using
`python -m unittest experimental.wire_sdk.uploads.test_uploads`.
