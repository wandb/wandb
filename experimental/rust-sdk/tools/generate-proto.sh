#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")/.."
export PATH="$HOME/.local/bin:$PATH"
cargo run --locked --no-default-features --example build_proto
