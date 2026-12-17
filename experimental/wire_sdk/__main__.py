"""ROFL. Print real request bodies with a fake network and no credentials."""

import asyncio
import json
import sys
from unittest.mock import patch

from . import Transport, login


async def preview(self, path, body):
    if "--json" in sys.argv:
        sys.stdout.write(json.dumps({"path": path, "body": body}) + "\n")
    else:
        op = body.get("operationName", "")
        history = body.get("files", {}).get("wandb-history.jsonl")
        if history:
            op = f"history[{history['offset']}] {history['content'][0]}"
        if body.get("complete"):
            op = f"finish({body['exitcode']})"
        sys.stdout.write(f"POST {path}  {op}\n")
    return {
        "data": {
            "viewer": {"entity": "team"},
            "upsertBucket": {"bucket": {"name": "r1"}},
        }
    }


async def demo():
    with patch.object(Transport, "post", preview):
        client = await login(key="a" * 40, base_url="https://example.invalid")
        async with await client.init(project="rofl", id="r1") as run:
            await run.log({"loss": 0.125}, commit=False)
            await run.log({"accuracy": 0.98})


if __name__ == "__main__":
    asyncio.run(demo())
