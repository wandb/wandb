"""Build an importable zipapp containing just the client and an offline demo."""

import sys
from pathlib import Path
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

RUNTIME = (
    "__init__.py",
    "transport.py",
    "policy.py",
    "sync.py",
    "journal.py",
    "metrics/__init__.py",
    "metrics/policy.py",
    "operations/__init__.py",
    "operations/catalog.json",
    "uploads/__init__.py",
)


def build(path):
    root = Path(__file__).parent
    with ZipFile(path, "w") as archive:
        archive.writestr(
            ZipInfo("__main__.py"),
            "from wire_sdk.__main__ import asyncio, demo\nasyncio.run(demo())\n",
        )
        for name in (*RUNTIME, "__main__.py"):
            src = root / name
            archive.writestr(
                ZipInfo(f"wire_sdk/{name}"),
                src.read_bytes(),
                compress_type=ZIP_DEFLATED,
                compresslevel=9,
            )
    sys.stdout.write(f"{path}  {path.stat().st_size} bytes\n")


if __name__ == "__main__":
    build(Path(sys.argv[1]))
