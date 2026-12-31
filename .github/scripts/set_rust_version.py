"""Set the experimental Rust SDK version for a stable release or the next dev bump."""

import re
import sys
from pathlib import Path


def set_version(contents: str, sdk_version: str) -> str:
    r"""Update only the wandb package in Cargo.toml or Cargo.lock.

    >>> crate = 'name = "wandb"\nversion = "0.31.4-dev.1"\n'
    >>> dep = 'name = "rand"\nversion = "0.9.2"\n'
    >>> stable = set_version(dep + crate, "0.31.4")
    >>> stable == dep + 'name = "wandb"\nversion = "0.31.4"\n'
    True
    >>> set_version(stable, "0.31.5.dev1") == dep + crate.replace("0.31.4", "0.31.5")
    True
    >>> set_version(dep, "0.31.4")
    Traceback (most recent call last):
        ...
    ValueError: Expected exactly one wandb package, found 0
    """
    if not re.fullmatch(r"\d+\.\d+\.\d+(?:\.dev\d+)?", sdk_version):
        raise ValueError(f"Unexpected SDK version {sdk_version!r}")

    version = sdk_version.replace(".dev", "-dev.")
    updated, count = re.subn(
        r'^name = "wandb"\nversion = "[^"\n]+"$',
        f'name = "wandb"\nversion = "{version}"',
        contents,
        flags=re.MULTILINE,
    )
    if count != 1:
        raise ValueError(f"Expected exactly one wandb package, found {count}")
    return updated


if __name__ == "__main__":
    root = Path("experimental/rust-sdk")
    for path in (root / "Cargo.toml", root / "Cargo.lock"):
        path.write_text(set_version(path.read_text(), sys.argv[1]))
