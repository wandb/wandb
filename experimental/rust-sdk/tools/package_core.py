"""Package the target's service and the monitor from its W&B release wheel."""

import argparse
import hashlib
import json
import lzma
import re
import shutil
import subprocess
import zipfile
from pathlib import Path

from core.hatch import build_wandb_core

from .symon_notices import write_notices

SDK = Path("experimental/rust-sdk")
TARGETS = {"macos": "darwin", "linux": "linux", "windows": "windows"}
ARCHES = {"x86_64": "amd64", "aarch64": "arm64"}


def read_monitor(wheel: Path, version: str, target: str, arch: str) -> bytes:
    """Reject a wheel for the wrong release, OS, architecture or libc."""
    platform = {
        "linux": rf"manylinux_\d+_\d+_{arch}",
        "macos": rf"macosx_\d+_\d+_{'arm64' if arch == 'aarch64' else arch}",
        "windows": f"win_{ARCHES[arch]}",
    }[target]
    if not re.fullmatch(
        rf"wandb-{re.escape(version)}-py3-none-{platform}\.whl", wheel.name
    ):
        raise ValueError(
            f"Expected a W&B {version} wheel for {target} {arch}, got {wheel.name}"
        )
    suffix = ".exe" if target == "windows" else ""
    with zipfile.ZipFile(wheel) as archive:
        return archive.read(f"wandb/bin/wandb-symon{suffix}")


def package(
    name: str,
    version: str,
    binary: bytes,
    source: str,
    monitor: str | None = None,
) -> Path:
    """Create one executable crate. The core crate re-exports its monitor."""
    dest = SDK / "target" / name
    dest.mkdir(parents=True, exist_ok=True)
    (dest / "binary.xz").write_bytes(lzma.compress(binary))
    shutil.copyfile(SDK / "tools/core/build.rs", dest / "build.rs")
    shutil.copyfile(SDK / "LICENSE", dest / "LICENSE")
    lib = "wandb_core" if monitor else "wandb_symon"
    deps = f'\n[dependencies]\n{monitor} = "={version}"\n' if monitor else ""
    (dest / "Cargo.toml").write_text(f"""[workspace]

[package]
name = "{name}"
version = "{version}"
edition = "2024"
rust-version = "1.88"
license = "MIT"
description = "Embedded {name} for the experimental W&B Rust SDK"
repository = "https://github.com/wandb/wandb"
include = ["lib.rs", "build.rs", "binary.xz", "LICENSE", "NOTICES", "README.md"]

[lib]
name = "{lib}"
path = "lib.rs"
{deps}
[build-dependencies]
lzma-rust2 = {{ version = "0.27", default-features = false, features = ["std", "xz"] }}
""")
    exports = "pub use wandb_symon::BINARY as SYMON;\n" if monitor else ""
    (dest / "lib.rs").write_text(
        'pub static BINARY: &[u8] = include_bytes!(concat!(env!("OUT_DIR"), "/binary"));\n'
        + exports
    )
    digest = hashlib.sha256(binary).hexdigest()
    (dest / "README.md").write_text(f"""# {name}

This crate contains a platform executable for the [experimental W&B Rust SDK](https://crates.io/crates/wandb/{version}). Add `wandb` to your project. Cargo selects the matching service and system monitor automatically.

{source}

Executable SHA-256 `{digest}`
""")
    return dest


def prepare(target: str, arch: str, wheel: Path, wheel_version: str | None) -> None:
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
    if wheel_version and "-dev." not in version:
        raise ValueError("Only development builds may reuse a previous wheel")
    wheel_version = wheel_version or version
    symon = read_monitor(wheel, wheel_version, target, arch)
    monitor = f"wandb-symon-{target}-{arch}"
    dest = package(
        monitor,
        version,
        symon,
        f"From [`{wheel.name}`](https://pypi.org/project/wandb/{wheel_version}/#files) · "
        f"[Monitor source](https://github.com/wandb/wandb/tree/v{wheel_version}/symon)",
    )
    write_notices(dest / "NOTICES", target, arch)

    name = f"wandb-core-{target}-{arch}"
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
    dest = package(
        name,
        version,
        binary.read_bytes(),
        f"[Service source](https://github.com/wandb/wandb/tree/{sha}/core) · "
        f"[Build script](https://github.com/wandb/wandb/blob/{sha}/experimental/rust-sdk/tools/package_core.py)",
        monitor,
    )
    with (dest / "NOTICES").open("wb") as notices:
        vendor = Path("core/vendor")
        for path in sorted(vendor.rglob("*")):
            if (
                path.name.upper().startswith(("LICENSE", "NOTICE", "COPYING"))
                and path.is_file()
            ):
                notices.write(f"\n{path.relative_to(vendor)}\n\n".encode())
                notices.write(path.read_bytes())


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("target", choices=TARGETS)
    parser.add_argument("arch", choices=ARCHES)
    parser.add_argument("wheel", type=Path)
    parser.add_argument(
        "--wheel-version", help="Previous Python release for a development build"
    )
    args = parser.parse_args()
    prepare(args.target, args.arch, args.wheel, args.wheel_version)
