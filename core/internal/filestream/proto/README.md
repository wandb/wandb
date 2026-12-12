# Filestream wire schema

`wandb_filestream_v1.proto` defines the protobuf payload for
`application/vnd.wandb.filestream.proto+v1`.

## Compatibility

Changes to a published wire schema must remain binary wire-compatible
(enforced by `.github/workflows/check-proto-wire.yml` using `buf.yaml`'s
`WIRE` rules).

A non-additive wire change is a new file, `wandb_filestream_v2.proto`, in
package `wandb.filestream.v2` for `application/vnd.wandb.filestream.proto+v2`.
Do not make breaking changes in `wandb_filestream_v1.proto`.

Gorilla keeps a vendored copy of this file; see
`services/gorilla/api/filestream/README.md` in `wandb/core` for re-pinning and
adding a new version.
