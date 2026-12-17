"""Replay held-out calls on loopback and compare observable HTTP effects."""

import argparse
import asyncio
import json
import sys
from pathlib import Path

from experimental import wire_sdk as wb

from .backend import Backend
from .capture import normalize


async def _replay(calls, url):
    client = await wb.login(key="a" * 40, base_url=url, verify=False)
    for call in calls:
        op = call["op"]
        if op == "login":
            client = await wb.login(key="a" * 40, base_url=url, verify=call["verify"])
        elif op == "init":
            run = await client.init(**call["args"])
        elif op == "log":
            await run.log(call["data"], step=call["step"], commit=call["commit"])
        elif op == "config":
            await run.config.update(call["data"])
        elif op == "summary":
            await run.summary.update(call["data"])
        elif op == "update":
            await run.update(**call["data"])
        elif op == "preempt":
            await run.mark_preempting()
        elif op == "finish":
            await run.finish(exit_code=call["code"])
        else:
            raise ValueError(f"Unknown captured call {op}")


def _record_stream(segment, request):
    if segment is None or request["path"] != segment["path"]:
        raise ValueError(f"Unexpected stream {request['path']}")
    for name, chunk in request.get("files", {}).items():
        lines = enumerate(chunk["content"], start=chunk["offset"])
        if name == "wandb-history.jsonl":
            # Keep every write in order, including repeated offsets.
            segment["history"].extend(lines)
        elif name == "wandb-summary.json":
            for line in lines:
                segment["summary"] = line
    for key in ("preempting", "complete", "exitcode"):
        if key in request:
            segment["signals"].append((key, request[key]))


def _effects(wire):
    """Retain segment boundaries while allowing different HTTP batching."""
    effects = []
    segment = None
    for request in wire:
        if request.get("op") in ("Viewer", "RunResumeStatus"):
            effects.append(request)
            segment = None
        elif request.get("op") == "UpsertBucket":
            fields = request["variables"]
            path = "/files/{entity}/{project}/{name}/file_stream".format(**fields)
            if segment is None or segment["path"] != path:
                segment = dict(
                    path=path,
                    create=fields,
                    metadata={},
                    history=[],
                    summary=None,
                    signals=[],
                )
                effects.append(segment)
            # Core often upserts the same config again just to update telemetry.
            segment["metadata"].update(fields)
        else:
            _record_stream(segment, request)
            if request.get("complete"):
                segment = None
    return effects


async def evaluate(path: Path) -> dict:
    """Compare every held-out trace in a fresh server with no SDK dependency."""
    tests = [t for t in json.loads(path.read_text())["traces"] if t["split"] == "test"]
    if not tests:
        raise ValueError("Missing held-out traces")
    failures = {}
    requests = 0
    rows = 0
    for test in tests:
        expected = _effects(test["wire"])
        rows += sum(len(segment.get("history", [])) for segment in expected)
        with Backend() as server:
            try:
                await _replay(test["calls"], server.url)
                actual = _effects(normalize(server.requests, {}))
                if actual != expected:
                    failures[test["case"]] = dict(expected=expected, actual=actual)
            except Exception as exc:
                failures[test["case"]] = f"{type(exc).__name__}: {exc}"
            requests += len(server.requests)
    return dict(
        cases=len(tests),
        calls=sum(len(test["calls"]) for test in tests),
        history_rows=rows,
        raw_sdk_requests=sum(test["requests"] for test in tests),
        raw_model_requests=requests,
        semantic_matches=len(tests) - len(failures),
        failures=failures,
    )


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "path", nargs="?", type=Path, default=Path(__file__).with_name("traces.json")
    )
    report = asyncio.run(evaluate(parser.parse_args().path))
    sys.stdout.write(json.dumps(report, indent=2) + "\n")
    sys.exit(int(bool(report["failures"])))
