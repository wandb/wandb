"""A loopback-only W&B test server. No proxying, credentials or persistent storage."""

from __future__ import annotations

import gzip
import json
import re
import threading
from collections import defaultdict
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import unquote, urlsplit


class Backend:
    """Record decoded requests and simulate the run operations used in these tests."""

    def __init__(self):
        self.requests: list[tuple[str, dict]] = []
        # Convenience view for tests using unique IDs. The wire protocol scopes
        # IDs by entity and project, including when looking up a run to resume.
        self.runs: dict[str, dict] = {}
        self._buckets: dict[str, dict] = {}
        self._files = defaultdict(dict)
        self._writers = defaultdict(dict)
        self._lock = threading.RLock()

    def __enter__(self) -> Backend:
        backend = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def _writer(self, path):
                if self.headers.get("X-WANDB-USE-ASYNC-FILESTREAM") != "true":
                    return None
                field = (
                    "X-WANDB-CLIENT-ID"
                    if path == "/graphql"
                    else "X-WANDB-ASYNC-CLIENT-ID"
                )
                writer = self.headers.get(field)
                if not writer:
                    raise ValueError("Missing shared writer ID")
                return writer

            def do_POST(self):
                path = unquote(urlsplit(self.path).path)
                data = self.rfile.read(int(self.headers.get("Content-Length", 0)))
                try:
                    if self.headers.get("Content-Encoding") == "gzip":
                        data = gzip.decompress(data)
                    result = backend._post(path, json.loads(data), self._writer(path))
                except (KeyError, ValueError, TypeError, OSError):
                    self.send_error(400, "Unsupported test request")
                    return
                response = json.dumps(result).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(response)))
                self.end_headers()
                self.wfile.write(response)

            def do_PUT(self):
                # Discard uploads to our own synthetic CreateRunFiles URL.
                if self.path != "/upload":
                    self.send_error(404)
                    return
                self.rfile.read(int(self.headers.get("Content-Length", 0)))
                self.send_response(200)
                self.end_headers()

        self._server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.url = f"http://127.0.0.1:{self._server.server_port}"
        self._thread = threading.Thread(
            target=self._server.serve_forever, args=(0.05,), daemon=True
        )
        self._thread.start()
        return self

    def __exit__(self, *args):
        self._server.shutdown()
        self._server.server_close()
        self._thread.join()

    @contextmanager
    def freeze(self):
        """Allow system tests to use their existing snapshot assertions."""
        with self._lock:
            yield self

    def completed(self, run_id: str) -> bool:
        with self._lock:
            return self.runs[run_id].get("complete", False)

    def was_ever_preempting(self, run_id: str) -> bool:
        with self._lock:
            return self.runs[run_id].get("preempting", False)

    def exit_code(self, run_id: str) -> int | None:
        with self._lock:
            return self.runs[run_id].get("exitcode")

    def history(self, run_id: str) -> dict[int, dict]:
        with self._lock:
            lines = self._files[self.runs[run_id]["id"]].get("wandb-history.jsonl", {})
            return {offset: json.loads(lines[offset]) for offset in sorted(lines)}

    def writer_offsets(self, run_id: str) -> dict[str, dict[int, int]]:
        """Map each shared writer's private offsets to arrival-order history rows."""
        with self._lock:
            writers = self._writers[self.runs[run_id]["id"]]
            return {key: offsets.copy() for key, offsets in writers.items()}

    def summary(self, run_id: str) -> dict:
        with self._lock:
            return json.loads(self.runs[run_id].get("summaryMetrics", "{}"))

    def config(self, run_id: str) -> dict:
        with self._lock:
            wrapped = json.loads(self.runs[run_id].get("config", "{}"))
            return {k: v["value"] for k, v in wrapped.items() if k != "_wandb"}

    def _post(self, path: str, body: dict, writer: str | None = None) -> dict:
        with self._lock:
            self.requests.append((path, body))
            if path == "/graphql":
                match = re.search(r"\b(?:query|mutation)\s+(\w+)", body["query"])
                op = body.get("operationName") or (match and match[1])
                data = self._graphql(op, body.get("variables") or {})
                if writer and op == "UpsertBucket":
                    storage_id = data["upsertBucket"]["bucket"]["id"]
                    self._writers[storage_id].setdefault(writer, {})
                return {"data": data}
            stream = re.fullmatch(r"/files/([^/]+/[^/]+/[^/]+)/file_stream", path)
            if not stream:
                raise ValueError("Unknown POST path")
            self._stream(stream[1], body, writer)
            return {}

    def _stream(self, storage_id: str, body: dict, writer: str | None) -> None:
        run = self._buckets[storage_id]
        # A shared stream must identify a writer registered via GraphQL.
        offsets = self._writers[storage_id][writer] if writer else None
        for name, chunk in body.get("files", {}).items():
            lines = self._files[storage_id].setdefault(name, {})
            writes = enumerate(chunk["content"], chunk["offset"])
            if offsets is not None and name == "wandb-history.jsonl":
                self._write_shared(lines, writes, offsets)
            else:
                lines.update(writes)
            if name == "wandb-summary.json" and lines:
                run["summaryMetrics"] = lines[max(lines)]
        if "complete" in body:
            run["complete"] = body["complete"]
            run["exitcode"] = body.get("exitcode")
        if body.get("preempting"):
            run["preempting"] = True

    @staticmethod
    def _write_shared(lines, writes, offsets):
        # Replaying the same local offset replaces only that writer's row.
        next_row = max(lines, default=-1) + 1
        for local, line in writes:
            if local not in offsets:
                offsets[local] = next_row
                next_row += 1
            lines[offsets[local]] = line

    def _bucket(self, storage_id: str) -> dict:
        run = self._buckets[storage_id]
        result = {
            **run,
            "project": {"name": run["project"], "entity": {"name": run["entity"]}},
            "wandbConfig": '{"t":1}',
        }
        for key, filename in (
            ("history", "wandb-history.jsonl"),
            ("events", "wandb-events.jsonl"),
            ("log", "output.log"),
        ):
            lines = self._files[storage_id].get(filename, {})
            result[f"{key}LineCount"] = max(lines, default=-1) + 1
            # A tail is a JSON-encoded array of JSON-encoded lines.
            result[f"{key}Tail"] = json.dumps([lines[max(lines)]] if lines else [])
        return result

    def _run_request(self, op: str, params: dict) -> dict:
        entity = params.get("entity") or params.get("entityName") or "test"
        project = params.get("project") or params.get("modelName") or "uncategorized"
        storage_id = params.get("id") or f"{entity}/{project}/{params['name']}"
        inserted = storage_id not in self._buckets
        if op == "RunResumeStatus":
            bucket = None if inserted else self._bucket(storage_id)
            return {"model": {"bucket": bucket}}
        if inserted:
            self._buckets[storage_id] = dict(
                id=storage_id,
                name=params["name"],
                project=project,
                entity=entity,
                config="{}",
                summaryMetrics="{}",
            )
        run = self._buckets[storage_id]
        run.update({k: v for k, v in params.items() if v is not None})
        self.runs[run["name"]] = run
        return {
            "upsertBucket": {
                "inserted": inserted,
                "bucket": self._bucket(storage_id),
            }
        }

    def _graphql(self, op: str, variables: dict) -> dict:
        if op in ("UpsertBucket", "RunResumeStatus"):
            return self._run_request(op, variables.get("input", variables))
        if op in ("ServerInfo", "ServerFeaturesQuery"):
            return {"serverInfo": {"features": [], "cliVersionInfo": {}}}
        if op == "Viewer":
            return {
                "viewer": {
                    "id": "test",
                    "entity": "test",
                    "username": "test",
                    "flags": "{}",
                }
            }
        if op == "RunStoppedStatus":
            return {"project": {"run": {"stopped": False}}}
        if op == "ProjectAcceptsSummaryDelta":
            return {"project": {"acceptsSummaryDelta": False}}
        if op == "CreateRunFiles":
            files = [
                {"name": name, "uploadUrl": self.url + "/upload"}
                for name in variables["files"]
            ]
            return {
                "createRunFiles": {
                    "runID": variables["run"],
                    "uploadHeaders": [],
                    "files": files,
                }
            }
        if op == "MarkRunFilesUploaded":
            return {"markRunFilesUploaded": {"success": True}}
        raise ValueError(f"Unsupported GraphQL operation {op}")
