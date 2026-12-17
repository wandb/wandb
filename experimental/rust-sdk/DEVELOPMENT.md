# Developing the experimental Rust SDK

Run the following from `experimental/rust-sdk` with the release workflow's Rust toolchain (1.88.0). Browser tests use loopback sockets and synthetic credentials. The optional TLS backend needs a C toolchain.

```sh
cargo fmt --check
cargo clippy --locked --all-targets --all-features -- -D warnings
cargo test --locked --all-features
cargo doc --locked --no-deps --all-features
cargo publish --locked --dry-run
```

Build the service from this checkout to test the current protocol.

```sh
export WANDB_CORE_PATH="$PWD/target/wandb-core"
(cd ../../core && go build -mod=vendor -o "$WANDB_CORE_PATH" ./cmd/wandb-core)
cargo test --locked --test offline -- --ignored
WANDB_MODE=offline cargo run --locked --example basic
```

The experimental client job runs the offline tests against the built Python
wheel. It also runs the basic example online against the local test server,
checking config, history, summary, tags and exit code. With that server running,
use `nox -s experimental_tests-3.14 -- tests/system_tests/test_experimental/test_client_rust.py`
from the repository root.

## Protocol changes

After editing `wandb/proto`, run `nox -s proto-rust` at the repository root
or `./tools/generate-proto.sh` here with protoc 34.1 installed. Commit the
generated `src/wandb_internal.rs`. It is private to keep the public API
independent of protobuf versions.

## Releases

The SDK release workflow sets the crate version and lockfile in the release
commit. Stable version numbers match Python. A Python development version
such as `0.31.4.dev1` maps to Cargo's `0.31.4-dev.1`. Test and prerelease
workflow runs skip crates.io.

A crate owner must configure [trusted publishing](https://crates.io/docs/trusted-publishing)
for the `wandb` crate, GitHub repository `wandb/wandb`, workflow
`release-sdk.yml`, environment `release`. Then set the repository variable
`WANDB_PUBLISH_RUST` to `true`. The publish job runs after the stable PyPI
upload, checks the version and tests the prepared commit, and uses a
short-lived crates.io token. Verify the version on crates.io before retrying
a failed upload because published versions are immutable.
