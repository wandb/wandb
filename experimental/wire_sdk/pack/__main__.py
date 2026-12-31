"""Measure both grammars on tracked production files, including all archive overhead."""

import argparse
import json
import re
import subprocess
import sys
import zlib
from pathlib import Path

from . import decode, encode

ROOT = Path(__file__).resolve().parents[3]
SKIP = re.compile(
    r"/(?:vendor|proto|_generated|[^/]*test|testfixtures|gqlmock|monitor|systemmetrics)/"
    r"|(?:_test|_gen|\.pb)\.go$|/(?:generate|updatestats|testhelpers)\.go$"
)


def sources():
    roots = ["wandb", "core/cmd/wandb-core", "core/internal", "core/pkg"]
    names = subprocess.check_output(["git", "ls-files", "-z", *roots], cwd=ROOT)
    paths = names.decode().split("\0")
    return {
        path: (ROOT / path).read_bytes()
        for path in paths
        if path.endswith((".py", ".go")) and not SKIP.search(path)
    }


def measure(files, out=None):
    content = b"".join(files.values())
    paths = [(path, len(data)) for path, data in files.items()]
    framed = json.dumps(paths, separators=(",", ":")).encode() + b"\n" + content
    report = {
        "python_files": sum(p.endswith(".py") for p in files),
        "go_files": sum(p.endswith(".go") for p in files),
        "source_bytes": len(content),
        "source_with_manifest_bytes": len(framed),
        "zlib_bytes": len(zlib.compress(framed, 9)),
    }
    for kind in ("exact", "templates"):
        blob, stats = encode(files, templates=kind == "templates")
        if decode(blob) != files:
            raise RuntimeError(f"Failed {kind} round trip")
        report[kind] = dict(stats, verified_files=len(files))
        if out is not None:
            out.mkdir(parents=True, exist_ok=True)
            with (out / f"{kind}.wpk").open("xb") as dest:
                dest.write(blob)
    return report


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", type=Path, help="Optionally save verified archives")
    sys.stdout.write(
        json.dumps(measure(sources(), parser.parse_args().out), indent=2) + "\n"
    )
