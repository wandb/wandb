# Developing the experimental Rust SDK

Published crates include the target's service executable. Source checkouts build it from the vendored Go module in `core/` so protocol changes can be tested before a release. Install Go as specified in `core/go.mod` and Rust 1.88. The optional browser login needs a C toolchain. Run the following in `experimental/rust-sdk`.

```sh
cargo fmt --all --check
cargo clippy --locked --all-targets --all-features -- -D warnings
cargo test --locked --all-features
cargo doc --locked --all-features --no-deps
WANDB_MODE=offline cargo run --locked --example basic
```

To test a custom build, set `WANDB_CORE_PATH` to its absolute path. The integration tests also use its `leet history` command to inspect the log. Disabling default features skips the bundled service build.

```sh
export WANDB_CORE_PATH="$PWD/target/wandb-core"
(cd ../../core && go build -mod=vendor -o "$WANDB_CORE_PATH" ./cmd/wandb-core)
cargo test --locked --no-default-features --test offline -- --ignored
```

The experimental client job exercises the override with the Python wheel's core and checks online config, history, summary, tags and exit code against the local test server. With the server running, use `nox -s experimental_tests-3.14 -- tests/system_tests/test_experimental/test_client_rust.py` at the repository root.

## Protocol changes

After editing `wandb/proto`, run `nox -s proto-rust` at the repository root or `./tools/generate-proto.sh` here with protoc 34.1 installed. Commit the generated `src/wandb_internal.rs`. It is private to keep the public API independent of protobuf versions.

## Packaging

Cargo selects one target dependency. In the repository, each dependency points at a small workspace package in `tools/core` that builds the local service. When Cargo packages `wandb` it removes the path and retains the exact version constraint. Each published target crate contains a compressed executable and license notices. Its build script unpacks the service using Rust. The application embeds that executable, so you can move it out of the Cargo build directory.

To prepare one target package, run these commands at the repository root. Replace `macos` with `linux` (glibc) or `windows` and `aarch64` with `x86_64` as needed.

```sh
python3 -m experimental.rust-sdk.tools.package_core macos aarch64
cargo package --manifest-path experimental/rust-sdk/target/wandb-core-macos-aarch64/Cargo.toml
```

For development versions that have no published platform packages, the Rust CI job patches crates.io resolution to use the local workspace packages when it verifies `cargo package`.

## Releases

The release workflow updates the workspace, all six target pins and the lockfile together. Stable version numbers match Python. A development version such as `0.32.2.dev1` maps to Cargo's `0.32.2-dev.1`. Test and prerelease workflows skip crates.io.

Configure [trusted publishing](https://crates.io/docs/trusted-publishing) for `wandb` and each `wandb-core-{os}-{arch}` crate using repository `wandb/wandb`, workflow `release-sdk.yml` and environment `release`. Then set the repository variable `WANDB_PUBLISH_RUST` to `true`. After the stable PyPI upload, the workflow publishes the six service crates from the prepared commit. It tests the packaged SDK against those versions, runs the offline example and publishes `wandb` last. Check crates.io before retrying any failed upload. Published versions are immutable.
