"""Compare source footprints on disk. No claims of behavior or feature parity."""

import ast
import json
import re
import subprocess
import sys
from pathlib import Path

from .build import RUNTIME

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
SKIP = re.compile(
    r"/(?:vendor|proto|_generated|[^/]*test|gqlmock)/|(?:_test|_gen|\.pb)\.go$|/generate\.go$"
)
LIFECYCLE = re.compile(
    r"core/(cmd/wandb-core|pkg/server|pkg/leveldb)/|core/internal/wbapi/authhandler\.go$"
    r"|core/internal/(runconfig|runhandle|runhistory|runmetric|runsummary|runupserter|"
    r"metricruntime|runbranch|sharedmode|stream|runwork|filestream|filestreamstats|api|"
    r"clients|httplayers|featurechecker|mailbox|settings|transactionlog)/"
    r"|wandb/sdk/wandb_(init|run|config|summary|metric|setup|settings|login)\.py$"
    r"|wandb/sdk/((lib/wbauth|lib/service|interface|mailbox)/|lib/identity\.py$)"
)
# Count only selected function bodies/signatures for the narrower comparison.
DIRECT = {
    "wandb/sdk/wandb_login.py": "login _login _use_explicit_key _verify_login",
    "wandb/sdk/wandb_init.py": "init maybe_login",
    "wandb/sdk/wandb_run.py": "log _log _partial_history_callback _config_callback _summary_update_callback finish _finish _on_finish",
    "wandb/sdk/interface/interface.py": "publish_partial_history",
    "core/internal/runbranch/resume.go": "UpdateForResume processResponse",
    "core/internal/runupserter/runupserter.go": "InitRun lockedDoUpsert lockedUpdateFromUpsert",
    "core/internal/stream/handler.go": "handleRequestPartialHistory handlePartialHistoryAsync handlePartialHistorySync flushPartialHistory updateSummary",
    "core/internal/stream/sender.go": "sendHistory sendSummary sendConfig sendExit",
    "core/internal/filestream/filestreamstate.go": "popHistory popSummary Build",
    "core/internal/filestream/filestreamimpl.go": "send prepareRequest",
}


def _go_spans(text, selected):
    # gofmt places the closing brace of each of these functions in column 1.
    pattern = r"^func (?:\([^\n]*?\) )?(\w+)\(.*?^}"
    spans = {}
    for match in re.finditer(pattern, text, re.M | re.S):
        if match[1] in selected:
            start = text.count("\n", 0, match.start()) + 1
            spans[match[1]] = range(start, start + len(match[0].splitlines()))
    return spans


def sloc(path: Path, methods: str = "") -> int:
    text = path.read_text(encoding="utf-8")
    python = path.suffix == ".py"
    prefix = "#" if python else "//"
    source = enumerate(text.splitlines(), 1)
    lines = {i for i, s in source if s.strip() and not s.lstrip().startswith(prefix)}
    selected = set(methods.split())
    spans = {}
    if python:
        for node in ast.walk(ast.parse(text)):
            match node:
                case ast.Expr(value=ast.Constant(value=str())):
                    lines.difference_update(range(node.lineno, node.end_lineno + 1))
                case ast.FunctionDef(name=name) if name in selected:
                    body = range(node.lineno, node.end_lineno + 1)
                    spans.setdefault(name, set()).update(body)
    elif selected:
        spans = _go_spans(text, selected)
    if selected != spans.keys():
        raise ValueError(f"Missing in {path}: {selected - spans.keys()}")
    return len(lines & set().union(*spans.values())) if selected else len(lines)


def measure() -> dict:
    roots = ["wandb", "core/cmd/wandb-core", "core/internal", "core/pkg"]
    files = subprocess.check_output(["git", "ls-files", *roots], cwd=ROOT, text=True)
    counts = {}
    for p in files.splitlines():
        if p.endswith((".py", ".go")) and not SKIP.search(p):
            counts[p] = sloc(ROOT / p)
    lifecycle = [n for p, n in counts.items() if LIFECYCLE.match(p)]
    direct = sum(sloc(ROOT / p, names) for p, names in DIRECT.items())
    names = [n for n in RUNTIME if n.endswith(".py")]
    runtime = {n: sloc(HERE / n) for n in names if (HERE / n).exists()}
    model = HERE / "model.json"
    return {
        "basis": "Nonblank lines excluding full-line # or // comments and Python standalone strings. Tracked SDK files on disk, excluding generated, vendor and tests.",
        "caveat": "Nested scopes, unequal features. Counts do not establish safe deletions.",
        "selected_functions_sloc": direct,
        "lifecycle_and_infrastructure_sloc": sum(lifecycle),
        "lifecycle_files": len(lifecycle),
        "python_package_and_go_core_including_leet_sloc": sum(counts.values()),
        "prototype_runtime_sloc": sum(runtime.values()),
        "prototype_files": runtime,
        "model_bytes": model.stat().st_size if model.exists() else None,
    }


if __name__ == "__main__":
    sys.stdout.write(json.dumps(measure(), indent=2) + "\n")
