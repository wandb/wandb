"""Recover copy templates from HTTP traces, train a network, then compile its output."""

from __future__ import annotations

import itertools
import json
import sys
from collections import Counter
from pathlib import Path

from .capture import MARK

HERE = Path(__file__).resolve().parent
OPS = ("log", "finish", "login", "init", "config", "summary", "update", "preempt")
BITS = (False, True)


def states():
    """Order defines the index into the deployed byte string."""
    for args in itertools.product(BITS, BITS, range(4), (None, False, True)):
        yield ("log", *args, False)
    for shared, pending, flag in itertools.product(BITS, repeat=3):
        yield ("finish", shared, pending, 0, None, flag)
    for op in OPS[2:]:
        for flag in BITS if op in ("login", "init") else (False,):
            yield (op, False, False, 0, None, flag)


def features(state):
    op, shared, pending, relation, commit, flag = state
    return [
        int(bit)
        for bit in (
            *(op == item for item in OPS),
            shared,
            pending,
            *(relation == i for i in range(4)),
            commit is None,
            commit is False,
            commit is True,
            flag,
        )
    ]


def _source(markers, marker):
    """Recover a copy pointer even when two logs overwrite the same metric."""
    if not markers:
        return ""
    if marker not in markers:
        return "P"
    return "D" if len(markers) == 1 else "M"


def _origins(segment):
    """Find all contributing calls per HTTP history row, even after overwrites."""
    rows = [
        row
        for req in segment
        for row in req.get("files", {})
        .get("wandb-history.jsonl", {})
        .get("content", ())
    ]
    groups = [{key for key in row if key.startswith(MARK)} for row in rows]
    accepted = set().union(*groups)
    numbered = set().union(
        *(g for row, g in zip(rows, groups, strict=True) if "_step" in row)
    )
    return groups, accepted, numbered


def _history(segment, calls, args, summary):
    """Line up batched HTTP rows with log calls using the training-only markers."""
    groups, accepted, numbered = _origins(segment)
    pending = set()
    for call in calls:
        if call["op"] not in ("log", "finish"):
            continue
        finish = call["op"] == "finish"
        marker = call.get("marker")
        step, cursor = call.get("step"), call.get("cursor", 0)
        relation = 0 if step is None else 2 + (step > cursor) - (step < cursor)
        state = (
            call["op"],
            args["mode"] == "shared",
            bool(pending),
            relation,
            call.get("commit"),
            finish and args["update_finish_state"],
        )
        pending |= {marker} & accepted
        seen = pending if finish else pending.intersection(call["seen"])
        sent = "".join(_source(g, marker) for g in groups if g & seen)
        pending = pending - seen
        yield (
            state,
            dict(
                rows=sent,
                keep=_source(pending, marker),
                numbered=marker in numbered,
                summary=summary and (bool(sent) or finish),
                complete=finish and any(r.get("complete") for r in segment),
            ),
        )


def _run_examples(calls, segment):
    args = calls[0]["args"]
    queries = [r["op"] for r in segment if "op" in r]
    first = queries.index("UpsertBucket") + 1
    yield (
        ("init", False, False, 0, None, bool(args.get("resume"))),
        dict(gql=tuple(queries[:first])),
    )
    summary = any("wandb-summary.json" in req.get("files", {}) for req in segment)
    yield from _history(segment, calls, args, summary)
    for call in calls:
        op = call["op"]
        state = (op, False, False, 0, None, False)
        if op in ("update", "config"):
            yield state, dict(gql=(queries[first],))
        elif op == "summary":
            yield state, dict(summary=summary)
        elif op == "preempt":
            yield state, dict(preempting=any(r.get("preempting") for r in segment))


def examples(trace):
    """Split the trace at finish calls, including runs that resume the same ID."""
    wire, calls = trace["wire"], trace["calls"]
    if calls[0]["op"] == "login":
        yield (
            ("login", False, False, 0, None, calls[0]["verify"]),
            dict(gql=tuple(r["op"] for r in wire)),
        )
        return
    stops = (i + 1 for i, call in enumerate(calls) if call["op"] == "finish")
    start = offset = 0
    for stop, end in zip(stops, trace["ends"], strict=True):
        yield from _run_examples(calls[start:stop], wire[offset:end])
        start, offset = stop, end


def training_traces(data):
    return (trace for trace in data["traces"] if trace["split"] in ("train", "probe"))


def dataset(data):
    labels, counts = {}, Counter()
    for trace in training_traces(data):
        for state, plan in examples(trace):
            plan = {k: v for k, v in plan.items() if v}
            if labels.setdefault(state, plan) != plan:
                raise ValueError(
                    f"Contradictory requests for {state}: {labels[state]}, {plan}"
                )
            counts[trace["split"]] += 1
    if labels.keys() != set(states()):
        raise ValueError(f"Missing traces for {set(states()) - labels.keys()}")
    templates, targets = [], []
    for state in states():
        if labels[state] not in templates:
            templates.append(labels[state])
        targets.append(templates.index(labels[state]))
    return templates, targets, counts


def _creations(data):
    for t in training_traces(data):
        if t["calls"][0]["op"] != "init":
            continue
        yield (
            t["calls"][0]["args"],
            next(r["variables"] for r in t["wire"] if r.get("op") == "UpsertBucket"),
        )


def bindings(data):
    """Infer variable names by matching unique values in creation calls and requests."""
    fields = {}
    for args, variables in _creations(data):
        for target, value in variables.items():
            candidates = [k for k, v in args.items() if v == value]
            if len(candidates) != 1:
                continue
            key = candidates[0]
            if fields.setdefault(key, target) != target:
                raise ValueError(f"Inconsistent binding for {key}")
    return fields


def compile_policy(model, docs):
    from .network import predict

    # A byte per state, addressed directly from raw control arguments.
    code = bytes(65 + predict(model["net"], features(s)) for s in states())
    lines = [
        '"""Generated by train.py. A 64-byte model, plus its HTTP template dictionary."""',
        "",
        "from typing import NamedTuple",
        "",
        "",
        "# fmt: off",
        "class Plan(NamedTuple):",
        "    rows: str = ''",
        "    keep: str = ''",
        "    numbered: bool = False",
        "    summary: bool = False",
        "    complete: bool = False",
        "    preempting: bool = False",
        "    gql: tuple[str, ...] = ()",
        "",
        "",
        "DOCUMENTS = {",
    ]
    for key, value in sorted(docs.items()):
        lines.append(f"    {key!r}: {' '.join(value.split())!r},")
    lines += [
        "}",
        f"FIELDS = {model['fields']!r}",
        "",
        "# P = prior buffer, D = input data, M = merged copy.",
        "PLANS = (",
    ]
    for i, plan in enumerate(model["templates"]):
        params = ", ".join(f"{k}={v!r}" for k, v in plan.items())
        lines.append(f"    Plan({params}),  # {chr(65 + i)}")
    lines += [
        ")",
        f"CODE = {code!r}",
        "DECODED = tuple(PLANS[byte - ord('A')] for byte in CODE)",
        "LOG, FINISH = DECODED[:48], DECODED[48:56]",
        "LOGIN, INIT = DECODED[56:58], DECODED[58:60]",
        "CONFIG, SUMMARY, UPDATE, PREEMPT = DECODED[60:]",
        "# fmt: on",
    ]
    return "\n".join(lines) + "\n"


def train():
    from .network import fit, predict

    data = json.loads((HERE / "traces.json").read_text())
    templates, targets, counts = dataset(data)
    xs = [features(s) for s in states()]
    net = fit(xs, targets)
    if [predict(net, x) for x in xs] != targets:
        raise ValueError("Export aborted. Not every template was recovered.")
    model = dict(net=net, templates=templates, fields=bindings(data))
    code = compile_policy(model, data["docs"])
    (HERE / "model.json").write_text(json.dumps(model, separators=(",", ":")) + "\n")
    (HERE / "policy.py").write_text(code)
    sys.stdout.write(
        f"{dict(counts)}, {len(targets)} states, {len(templates)} templates, exact export\n"
    )


if __name__ == "__main__":
    train()
