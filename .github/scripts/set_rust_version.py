"""Keep the Rust SDK and all six wandb-core packages at the SDK release version."""

import re
import sys
from pathlib import Path


def set_version(contents: str, sdk_version: str) -> str:
    r"""Update the workspace and exact pins in Cargo.toml or packages in Cargo.lock.

    >>> names = [f"wandb-core-{n}" for n in range(6)]
    >>> manifest = '[workspace.package]\nversion = "0.32.1-dev.2"\n' + "".join(
    ...     f'{name} = {{ version = "=0.32.1-dev.2" }}\n' for name in names
    ... )
    >>> set_version(manifest, "0.32.1") == manifest.replace("0.32.1-dev.2", "0.32.1")
    True
    >>> lock = "".join(
    ...     f'name = "{name}"\nversion = "0.32.1"\n' for name in ["wandb", *names]
    ... )
    >>> other = 'name = "rand"\nversion = "0.32.1"\n'
    >>> result = set_version(lock + other, "0.32.2.dev1")
    >>> result == lock.replace("0.32.1", "0.32.2-dev.1") + other
    True
    >>> set_version(other, "0.32.1")
    Traceback (most recent call last):
        ...
    ValueError: Expected 7 Rust SDK versions, found 0
    """
    if not re.fullmatch(r"\d+\.\d+\.\d+(?:\.dev\d+)?", sdk_version):
        raise ValueError(f"Unexpected SDK version {sdk_version!r}")

    version = sdk_version.replace(".dev", "-dev.")
    updated, count = re.subn(
        r'^(\[workspace\.package\]\nversion = "|'
        r'wandb-core-[\w-]+ = \{ [^\n]*version = "=|'
        r'name = "wandb(?:-core-[\w-]+)?"\nversion = ")[^"\n]+',
        rf"\g<1>{version}",
        contents,
        flags=re.MULTILINE,
    )
    if count != 7:
        raise ValueError(f"Expected 7 Rust SDK versions, found {count}")
    return updated


if __name__ == "__main__":
    root = Path("experimental/rust-sdk")
    for path in (root / "Cargo.toml", root / "Cargo.lock"):
        path.write_text(set_version(path.read_text(), sys.argv[1]))

    # The guide doubles as the published crate documentation.
    guide = root / "README.md"
    version = sys.argv[1].replace(".dev", "-dev.")
    updated, count = re.subn(
        r"^cargo add wandb@=\S+$",
        f"cargo add wandb@={version}",
        guide.read_text(),
        flags=re.MULTILINE,
    )
    if count != 1:
        raise ValueError("Expected a single Rust SDK installation command")
    guide.write_text(updated)
