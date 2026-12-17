"""Build an importable zipapp containing just the client and an offline demo."""

import sys
from pathlib import Path
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo


def build(path):
    root = Path(__file__).parent
    with ZipFile(path, "w") as archive:
        archive.writestr(
            ZipInfo("__main__.py"),
            "from wire_sdk.__main__ import asyncio, demo\nasyncio.run(demo())\n",
        )
        for name in ("__init__", "transport", "policy", "sync", "journal", "__main__"):
            src = root / f"{name}.py"
            archive.writestr(
                ZipInfo(f"wire_sdk/{src.name}"),
                src.read_bytes(),
                compress_type=ZIP_DEFLATED,
                compresslevel=9,
            )
    sys.stdout.write(f"{path}  {path.stat().st_size} bytes\n")


if __name__ == "__main__":
    build(Path(sys.argv[1]))
