"""Prepare one target's embedded wandb-core crate from the SDK release commit."""

import argparse
import json
import lzma
import shutil
import subprocess
from pathlib import Path

from core.hatch import build_wandb_core

SDK = Path("experimental/rust-sdk")
TARGETS = {"macos": "darwin", "linux": "linux", "windows": "windows"}
ARCHES = {"x86_64": "amd64", "aarch64": "arm64"}


def prepare(target: str, arch: str) -> None:
    name = f"wandb-core-{target}-{arch}"
    dest = SDK / "target" / name
    dest.mkdir(parents=True, exist_ok=True)
    sha = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
    binary = SDK / "target" / f"{name}.bin"
    build_wandb_core(
        go_binary=Path("go"),
        output_path=binary,
        with_code_coverage=False,
        with_race_detection=False,
        with_cgo=False,
        wandb_commit_sha=sha,
        target_system=TARGETS[target],
        target_arch=ARCHES[arch],
    )
    (dest / "wandb-core.xz").write_bytes(lzma.compress(binary.read_bytes()))
    for filename in ("build.rs", "lib.rs"):
        shutil.copyfile(SDK / "tools" / "core" / filename, dest / filename)
    shutil.copyfile(SDK / "LICENSE", dest / "LICENSE")
    with (dest / "NOTICES").open("wb") as notices:
        vendor = Path("core/vendor")
        for path in sorted(vendor.rglob("*")):
            if (
                path.name.upper().startswith(("LICENSE", "NOTICE", "COPYING"))
                and path.is_file()
            ):
                notices.write(f"\n{path.relative_to(vendor)}\n\n".encode())
                notices.write(path.read_bytes())

    metadata = subprocess.check_output(
        [
            "cargo",
            "metadata",
            "--no-deps",
            "--format-version",
            "1",
            "--manifest-path",
            str(SDK / "Cargo.toml"),
        ],
        text=True,
    )
    version = json.loads(metadata)["packages"][0]["version"]
    (dest / "Cargo.toml").write_text(f"""[workspace]

[package]
name = "{name}"
version = "{version}"
edition = "2024"
rust-version = "1.88"
license = "MIT"
description = "Embedded wandb-core for the experimental W&B Rust SDK ({target} {arch})"
repository = "https://github.com/wandb/wandb"
include = ["lib.rs", "build.rs", "wandb-core.xz", "LICENSE", "NOTICES", "README.md"]

[lib]
name = "wandb_core"
path = "lib.rs"

[build-dependencies]
lzma-rust2 = {{ version = "0.27", default-features = false, features = ["std", "xz"] }}
""")
    (dest / "README.md").write_text(f"""# {name}

This crate contains the {target} {arch} service executable for the [experimental W&B Rust SDK](https://crates.io/crates/wandb/{version}). Add `wandb` to your project. Cargo selects the matching service automatically.

[Service source](https://github.com/wandb/wandb/tree/{sha}/core) · [Build script](https://github.com/wandb/wandb/blob/{sha}/experimental/rust-sdk/tools/package_core.py)
""")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("target", choices=TARGETS)
    parser.add_argument("arch", choices=ARCHES)
    args = parser.parse_args()
    prepare(args.target, args.arch)
