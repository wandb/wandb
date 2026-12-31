"""Collect license notices for the crates linked into a wandb-symon binary."""

import json
import subprocess
from pathlib import Path

_TARGETS = {
    "linux": "unknown-linux-gnu",
    "macos": "apple-darwin",
    "windows": "pc-windows-msvc",
}
_NOTICE_NAMES = ("LICENSE", "LICENCE", "NOTICE", "COPYING", "COPYRIGHT", "UNLICENSE")


def _cargo(command: str, *args: str) -> str:
    return subprocess.check_output(
        ["cargo", command, "--locked", "--color=never", *args], cwd="symon", text=True
    )


def write_notices(path: Path, target: str, arch: str) -> None:
    """Write notices for one release target using the checked-in symon lockfile."""
    triple = f"{arch}-{_TARGETS[target]}"
    metadata = json.loads(
        _cargo("metadata", "--format-version=1", "--filter-platform", triple)
    )
    # Metadata includes test and build dependencies. Ask Cargo for the runtime
    # tree, skip the root (symon) and strip its marker for repeated dependencies.
    tree = _cargo(
        "tree", "--target", triple, "--edges=normal,no-proc-macro", "--prefix=none"
    )
    linked = {line.removesuffix(" (*)") for line in tree.splitlines()[1:]}
    with path.open("wb") as out:
        for package in metadata["packages"]:
            name = f"{package['name']} v{package['version']}"
            if name not in linked:
                continue
            linked.remove(name)

            # Some crates only include the license expression and repository.
            license_id = package["license"] or package["license_file"]
            repository = package["repository"] or ""
            out.write(f"\n{name} ({license_id})\n{repository}\n".encode())
            root = Path(package["manifest_path"]).parent
            for file in sorted(root.rglob("*")):
                if file.name.upper().startswith(_NOTICE_NAMES) and file.is_file():
                    out.write(f"\n{file.relative_to(root).as_posix()}\n\n".encode())
                    out.write(file.read_bytes())
                    out.write(b"\n")

    if linked:
        raise ValueError(f"Missing cargo metadata for {sorted(linked)}")
