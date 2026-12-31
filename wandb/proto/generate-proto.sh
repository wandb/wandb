#!/usr/bin/env bash
# Generate Python protobuf bindings using a specific protoc version.
#
# Usage:
#   wandb/proto/generate-proto.sh <protoc_version> <output_dir>
#
# Example:
#   wandb/proto/generate-proto.sh 27.0 wandb/proto/v5
#
# Protoc binaries are cached in .protoc/<version>/ at the repo root.

set -euo pipefail

if [ $# -ne 2 ]; then
    echo "Usage: $0 <protoc_version> <output_dir>" >&2
    exit 1
fi

PROTOC_VER="$1"
OUT_DIR="$2"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
PROTOC_CACHE="$REPO_ROOT/.protoc"
PROTOC="$PROTOC_CACHE/$PROTOC_VER/bin/protoc"

PROTO_FILES=(
    wandb/proto/wandb_base.proto
    wandb/proto/wandb_internal.proto
    wandb/proto/wandb_system_metrics.proto
    wandb/proto/wandb_settings.proto
    wandb/proto/wandb_telemetry.proto
    wandb/proto/wandb_otel.proto
    wandb/proto/wandb_server.proto
    wandb/proto/wandb_sweep_scheduler.proto
    wandb/proto/wandb_sync.proto
    wandb/proto/wandb_api.proto
)

# Only protobuf v6 (pinned in uv.lock for CI) needs test-only filestream bindings.
if [ "$OUT_DIR" = "wandb/proto/v6" ]; then
    PROTO_FILES+=(core/internal/filestream/proto/wandb_filestream_v1.proto)
fi

output_dir_for() {
    case "$1" in
        wandb/proto/*)
            echo "$OUT_DIR"
            ;;
        core/internal/filestream/proto/*)
            echo "$REPO_ROOT/tests/system_tests/proto"
            ;;
        *)
            echo "Unknown output directory for proto: $1" >&2
            return 1
            ;;
    esac
}

# ---------------------------------------------------------------------------
# Ensure protoc is cached
# ---------------------------------------------------------------------------

if [ ! -x "$PROTOC" ]; then
    os="$(uname -s)"
    arch="$(uname -m)"
    if [ "$os" = "Darwin" ]; then
        if [ "$arch" = "arm64" ]; then
            os_arch="osx-aarch_64"
        else
            os_arch="osx-x86_64"
        fi
    else
        os_arch="linux-x86_64"
    fi

    echo "[INFO] Downloading protoc $PROTOC_VER..."
    fname="protoc-${PROTOC_VER}-${os_arch}.zip"
    url="https://github.com/protocolbuffers/protobuf/releases/download/v${PROTOC_VER}/${fname}"

    mkdir -p "$PROTOC_CACHE/$PROTOC_VER"
    curl -fsSL -o "/tmp/${fname}" "$url"
    unzip -qo "/tmp/${fname}" -d "$PROTOC_CACHE/$PROTOC_VER"
    rm -f "/tmp/${fname}"
fi

# ---------------------------------------------------------------------------
# Generate
# ---------------------------------------------------------------------------

echo "[INFO] $("$PROTOC" --version) → $OUT_DIR"

for proto_file in "${PROTO_FILES[@]}"; do
    target_dir="$(output_dir_for "$proto_file")"
    proto_dir="${proto_file%/*}"
    top_dir="${proto_file%%/*}"

    mkdir -p "$target_dir"
    "$PROTOC" \
        -I "$REPO_ROOT" \
        "--python_out=$target_dir" \
        "--pyi_out=$target_dir" \
        "$REPO_ROOT/$proto_file"

    # protoc mirrors the import path inside target_dir; move files up.
    if [ -d "$target_dir/$proto_dir" ]; then
        mv -f "$target_dir/$proto_dir/"*pb2* "$target_dir/"
        rm -rf "$target_dir/$top_dir"
    fi
done
