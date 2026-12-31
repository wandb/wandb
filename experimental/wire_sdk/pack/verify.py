"""Rebuild the current trusted checkout in isolation and repeat the loopback capture."""

import argparse
import json
import os
import shutil
import subprocess
import sys
from collections import Counter, defaultdict
from pathlib import Path
from tempfile import TemporaryDirectory

from ..train import HERE, bindings, dataset, examples
from . import decode, encode
from .__main__ import ROOT, sources


def _restore(root):
    roots = ["core", "wandb", "tests"]
    subprocess.run(
        ["git", "diff", "--quiet", "HEAD", "--", *roots], cwd=ROOT, check=True
    )
    files = sources()
    archive, _ = encode(files, templates=True)
    restored = decode(archive)
    if restored != files:
        raise RuntimeError("Source verification failed")

    tracked = subprocess.check_output(["git", "ls-files", "-z", *roots], cwd=ROOT)
    for name in tracked.decode().split("\0")[:-1]:
        if name == "core/LICENSE":  # A symlink, unnecessary for this build.
            continue
        source, target = ROOT / name, root / name
        if source.resolve() != source or not source.is_file():
            raise ValueError(f"Expected a regular tracked file: {name}")
        target.parent.mkdir(parents=True, exist_ok=True)
        if name in restored:
            target.write_bytes(restored.pop(name))
        else:
            shutil.copyfile(source, target)
    if restored:
        raise RuntimeError("Some reconstructed files were omitted")
    return set(files)


def _trace_lines():
    hits = defaultdict(set)
    prefix = str(Path.cwd()) + os.sep
    monitor = sys.monitoring

    def record(code, line):
        if code.co_filename.startswith(prefix):
            hits[code.co_filename[len(prefix) :]].add(line)
        return monitor.DISABLE

    monitor.use_tool_id(monitor.COVERAGE_ID, "wire-sdk")
    monitor.register_callback(monitor.COVERAGE_ID, monitor.events.LINE, record)
    monitor.set_events(monitor.COVERAGE_ID, monitor.events.LINE)
    return hits


def _capture():
    # The child process searches the restored tree before its site packages.
    from ..capture import Backend, collect, local_sdk

    settings = dict(WANDB_PROJECT="trace", WANDB_ENTITY="test")
    if "GOCOVERDIR" in os.environ:
        settings["GOCOVERDIR"] = os.environ["GOCOVERDIR"]
        hits = _trace_lines()
    with Backend() as server, local_sdk(server, **settings) as sdk:
        root = Path.cwd() / "wandb"
        if Path(sdk.__file__).resolve() != root / "__init__.py":
            raise RuntimeError("Wrong Python SDK")
        if Path(sdk.util.get_core_path()).resolve() != root / "bin/wandb-core":
            raise RuntimeError("Wrong Go core")
        data = collect(server)
    if "GOCOVERDIR" in settings:
        sys.monitoring.set_events(sys.monitoring.COVERAGE_ID, 0)
        data["python_hits"] = {path: len(lines) for path, lines in hits.items()}
    sys.stdout.write(json.dumps(data))


def _go(root, *args):
    env = dict(PATH=os.environ["PATH"], HOME=str(root))
    cache = subprocess.check_output(["go", "env", "GOCACHE"], text=True).strip()
    subprocess.run(
        ["go", *args],
        cwd=root / "core",
        check=True,
        env=dict(
            env,
            GOCACHE=cache,
            CGO_ENABLED="0",
            GOENV="off",
            GOWORK="off",
            GOPROXY="off",
            GOSUMDB="off",
            GOTOOLCHAIN="local",
            GOTELEMETRY="off",
        ),
    )


def _execute(root, coverage):
    env = dict(PATH=os.environ["PATH"], HOME=str(root))
    binary = root / "wandb/bin/wandb-core"
    binary.parent.mkdir(exist_ok=True)
    flags = ["build", "-mod=vendor", "-buildvcs=false"]
    if coverage:
        (root / "coverage").mkdir()
        env["GOCOVERDIR"] = str(root / "coverage")
        flags.append("-cover")
    _go(
        root,
        *flags,
        "-tags",
        "disable_grpc_modules grpcnotrace",
        "-o",
        binary,
        "./cmd/wandb-core",
    )
    # Only the experiment harness comes from the working checkout.
    harness = root / "experimental/wire_sdk"
    for folder in (HERE, HERE / "pack"):
        for source in folder.glob("*.py"):
            target = harness / source.relative_to(HERE)
            if source.is_symlink():
                raise ValueError("Unexpected symlink in harness")
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(source, target)
    entry = "import sys; sys.path.insert(0, '.'); from experimental.wire_sdk.pack.verify import _capture; _capture()"
    return json.loads(
        subprocess.check_output(
            [sys.executable, "-I", "-B", "-c", entry], cwd=root, env=env
        )
    )


def _reach(root, files, hits):
    # Some Go installations ship cmd/covdata as source only.
    profile = root / "go.cover"
    _go(
        root,
        "run",
        "cmd/covdata",
        "textfmt",
        f"-i={root / 'coverage'}",
        f"-o={profile}",
    )
    included, reached = Counter(), Counter()
    for line in profile.read_text().splitlines()[1:]:
        block, statements, count = line.rsplit(" ", 2)
        path = block.split(":")[0].removeprefix("github.com/wandb/wandb/")
        if path in files:
            included[path] += int(statements)
            if int(count) and int(statements):
                reached[path] += int(statements)
    python = {p: hits[p] for p in files & hits.keys() if p.endswith(".py")}
    if not python or not reached:
        raise RuntimeError("Expected Python and Go coverage in restored sources")
    return dict(
        python_files=sum(p.endswith(".py") for p in files),
        python_files_hit=len(python),
        python_lines_hit=sum(python.values()),
        go_files=sum(p.endswith(".go") for p in files),
        go_files_in_profile=len(included),
        go_files_hit=len(reached),
        go_statements_in_profile=sum(included.values()),
        go_statements_hit=sum(reached.values()),
    )


def _compare(reference, actual):
    if actual["docs"] != reference["docs"] or bindings(actual) != bindings(reference):
        raise RuntimeError("Changed GraphQL documents or variable bindings")
    for a, b in zip(reference["traces"], actual["traces"], strict=True):
        if (a["split"], a["case"]) != (b["split"], b["case"]):
            raise RuntimeError("Case list changed")
        if a["split"] != "test" and list(examples(a)) != list(examples(b)):
            raise RuntimeError(f"Changed labels for {a['case']}")
    templates, labels, counts = dataset(actual)
    if (templates, labels, counts) != dataset(reference):
        raise RuntimeError("Changed training labels")
    return dict(
        cases=Counter(t["split"] for t in actual["traces"]),
        labels=sum(counts.values()),
        states=len(labels),
        templates=len(templates),
        documents=len(actual["docs"]),
        bindings=len(bindings(actual)),
    )


def verify(coverage=False):
    with TemporaryDirectory() as tmp:
        root = Path(tmp).resolve()
        files = _restore(root)
        observed = _execute(root, coverage)
        reference = json.loads((HERE / "traces.json").read_text())
        result = {"restored": len(files), **_compare(reference, observed)}
        if coverage:
            result["coverage"] = _reach(root, files, observed["python_hits"])
        return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--coverage",
        action="store_true",
        help="Collect Python line and Go statement coverage",
    )
    sys.stdout.write(json.dumps(verify(parser.parse_args().coverage), indent=2) + "\n")
