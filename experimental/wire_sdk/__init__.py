"""Async run calls to GraphQL and FileStream. Python 3.12+, standard library only."""

from __future__ import annotations

import asyncio
import json
import math
import os
import secrets
import time
from collections.abc import Mapping
from urllib.parse import quote

from . import policy
from .journal import Journal
from .transport import Transport

DEFAULT_URL = "https://api.forge.coreweave.com"


def _json(data):
    return json.dumps(data, separators=(",", ":"), allow_nan=False)


def _value(v):
    if isinstance(v, Mapping):
        return _snapshot(v)
    if isinstance(v, (list, tuple)):
        return [_value(item) for item in v]
    if not isinstance(v, (float, int, str, bool)) and v is not None:
        if getattr(v, "shape", None) == ():
            return _value(v.item())
        raise TypeError(f"Unsupported value {type(v).__name__}")
    if isinstance(v, float) and not math.isfinite(v):
        raise ValueError("Expected a finite number")
    return v


def _snapshot(data):
    if not isinstance(data, Mapping):
        raise TypeError("Expected a mapping with nonempty string keys")
    result = {}
    for k, v in data.items():
        if not isinstance(k, str) or not k:
            raise TypeError("Expected nonempty string keys")
        result[k] = _value(v)
    return result


def _merge(old, patch):
    merged = old.copy()
    for key, value in patch.items():
        if isinstance(value, dict) and isinstance(old.get(key), dict):
            value = _merge(old[key], value)
        merged[key] = value
    return merged


def _part(name):
    if not name or name in (".", "..") or "/" in name or "\\" in name:
        raise ValueError("Invalid run path component")
    return quote(name, safe="")


def _tail(bucket, key):
    lines = json.loads(bucket.get(key) or "[]")
    return json.loads(lines[-1]) if lines else {}


def _fields(**args):
    return {policy.FIELDS[k]: v for k, v in args.items() if v is not None}


def _log_plan(shared, pending, cursor, step, commit):
    """Index the finite model in training order, including argument omission."""
    relation = 0 if step is None else 2 + (step > cursor) - (step < cursor)
    flag = 0 if commit is None else 1 + commit
    return policy.LOG[shared * 24 + pending * 12 + relation * 3 + flag]


async def _graphql(http, op, variables):
    body = dict(query=policy.DOCUMENTS[op], operationName=op, variables=variables)
    return (await http.post("/graphql", body))["data"]


class Client:
    def __init__(self, url, key):
        self._url, self._key = url, key
        self.entity = None

    async def graphql(self, selector, variables):
        """Send a named query or mutation, including its normal server-side effects."""
        from .operations import payload

        http = Transport(self._url, self._key)
        body = payload(selector, variables)
        return (await http.post("/graphql", body))["data"]

    async def init(
        self,
        *,
        project="uncategorized",
        entity=None,
        id=None,
        mode="online",
        resume=None,
        config=None,
        name=None,
        group=None,
        job_type=None,
        tags=None,
        notes=None,
        update_finish_state=True,
        batch_size=1,
        dir=None,
        save_run_files=False,
    ) -> Run:
        if mode not in ("online", "shared") or resume not in (
            None,
            "allow",
            "must",
            "never",
        ):
            raise ValueError("Unsupported mode or resume policy")
        if resume == "must" and not id:
            raise ValueError("resume='must' needs an id")
        run_id = secrets.token_hex(4) if id is None else id
        entity = entity or self.entity or os.environ.get("WANDB_ENTITY")
        if not entity or not project:
            raise ValueError("Pass entity or use verified login")
        identity = _fields(project=project, entity=entity, id=run_id)
        shared = mode == "shared"
        http = Transport(self._url, self._key, shared=shared)
        run = Run(http, identity, shared, update_finish_state, batch_size)
        run._save_run_files = save_run_files
        for op in policy.INIT[resume is not None].gql:
            if op == "RunResumeStatus":
                result = await _graphql(http, op, identity)
                run._restore((result["model"] or {}).get("bucket"), resume)
            else:
                run._meta.update(
                    _fields(
                        name=name,
                        group=group,
                        job_type=job_type,
                        tags=tags,
                        notes=notes,
                    )
                )
                run.config._data.update(_snapshot({} if config is None else config))
                await run._upsert(op)
        run._start_journal(dir)
        return run


def _credentials(url):
    import netrc

    origin = url.rstrip("/")
    if origin not in (DEFAULT_URL, "https://api.wandb.ai"):
        return None
    if key := os.environ.get("WANDB_API_KEY"):
        return key
    try:
        entries = netrc.netrc(os.environ.get("NETRC")).hosts
    except (OSError, netrc.NetrcParseError):
        return None
    entry = entries.get(origin.removeprefix("https://")) or entries.get("api.wandb.ai")
    return entry[2] if entry else None


async def login(*, key=None, base_url=None, verify=True) -> Client:
    """Return an isolated session. Credentials never go to disk or into the model."""
    if type(verify) is not bool:
        raise TypeError("verify must be boolean")
    url = base_url or os.environ.get("WANDB_BASE_URL", DEFAULT_URL)
    if key is None:
        key = _credentials(url)
    if not key or len(key.strip()) < 40:
        raise ValueError("Provide a W&B API key, explicitly for custom endpoints")
    client = Client(url, key.strip())
    http = Transport(url, key.strip())
    for op in policy.LOGIN[verify].gql:
        viewer = (await _graphql(http, op, {})).get("viewer")
        if not viewer:
            raise PermissionError("Authentication failed")
        client.entity = viewer.get("entity")
    return client


async def init(*, api_key=None, base_url=None, **kwargs) -> Run:
    client = await login(
        key=api_key, base_url=base_url, verify=not kwargs.get("entity")
    )
    return await client.init(**kwargs)


class _Fields(Mapping):
    def __init__(self, run, plan):
        self._run, self._plan, self._data = run, plan, {}

    def __iter__(self):
        return iter(self._data)

    def __len__(self):
        return len(self._data)

    def __getitem__(self, key):
        return self._data[key]

    async def update(self, data, *, allow_val_change=False):
        async with self._run._lock:
            self._run._check()
            patch = _snapshot(data)
            if self is self._run.config and not allow_val_change:
                for k in patch.keys() & self._data.keys():
                    if self._data[k] != patch[k]:
                        raise ValueError(
                            "Use allow_val_change=True to replace a config value"
                        )
            if self._run._journal:
                write = (
                    self._run._journal.config
                    if self is self._run.config
                    else self._run._journal.summary
                )
                write(patch)
            self._data.update(patch)
            await self._run._send(self._plan)


class Run:
    def __init__(self, http, identity, shared, update, batch):
        if type(batch) is not int or batch < 1 or type(update) is not bool:
            raise ValueError(
                "Expected positive batch_size and boolean update_finish_state"
            )
        self._http, self._identity = http, identity
        self.id, self.project, self.entity = (
            identity["name"],
            identity["project"],
            identity["entity"],
        )
        self.path = "/".join(map(_part, (self.entity, self.project, self.id)))
        self._shared, self._update, self._batch = shared, update, batch
        self._lock = asyncio.Lock()
        self._closed = self.resumed = False
        self._save_run_files = False
        self._journal = self.journal_path = None
        self._metrics = None
        self._meta, self._lines, self._pending = {}, [], None
        self._offset = self._cursor = 0
        self._start = time.monotonic()
        self.config, self.summary = (
            _Fields(self, policy.CONFIG),
            _Fields(self, policy.SUMMARY),
        )

    def _start_journal(self, directory):
        if directory is None:
            return
        self._journal = Journal(
            directory,
            entity=self.entity,
            project=self.project,
            run_id=self.id,
            name=self.name,
            group=self.group,
            job_type=self.job_type,
            tags=self.tags,
            notes=self.notes,
            config=self.config,
            resumed=self.resumed,
            shared=self._shared,
            update_finish_state=self._update,
            segment_id=self._http._shared_id,
        )
        self.journal_path = self._journal.path

    async def __aenter__(self):
        self._check()
        return self

    async def __aexit__(self, exc_type, exc, tb):
        await self.finish(exit_code=int(exc_type is not None))

    def _check(self):
        if self._closed:
            raise RuntimeError("Run finished or request failed")

    @property
    def step(self):
        if self._shared:
            raise ValueError("Shared steps are assigned by the server")
        return self._cursor

    @property
    def name(self):
        return self._meta.get("displayName")

    @property
    def notes(self):
        return self._meta.get("notes")

    @property
    def tags(self):
        return tuple(self._meta.get("tags") or ())

    @property
    def group(self):
        return self._meta.get("groupName")

    @property
    def job_type(self):
        return self._meta.get("jobType")

    def _restore(self, bucket, resume):
        if not bucket or "t" not in json.loads(bucket.get("wandbConfig") or "{}"):
            if resume == "must":
                raise ValueError("Run does not exist")
            return
        if bucket["name"] != self.id:
            raise RuntimeError("Unexpected resume ID")
        if resume == "never":
            raise ValueError("Run already exists")
        self.resumed = True
        self._offset = bucket["historyLineCount"]
        summary = json.loads(bucket.get("summaryMetrics") or "{}")
        config = json.loads(bucket.get("config") or "{}")
        self.config._data = {k: v["value"] for k, v in config.items() if k != "_wandb"}
        self.summary._data = {k: v for k, v in summary.items() if k != "_wandb"}
        self._meta = {
            k: bucket[k]
            for k in ("displayName", "tags", "notes")
            if bucket.get(k) is not None
        }

        history = _tail(bucket, "historyTail")
        self._cursor = max(
            self._offset, history.get("_step", -1) + 1, summary.get("_step", -1) + 1
        )
        self._start -= max(
            summary.get("_wandb", {}).get("runtime", 0),
            summary.get("_runtime", 0),
            history.get("_runtime", 0),
            _tail(bucket, "eventsTail").get("_runtime", 0),
        )

    async def _upsert(self, op):
        cfg = {k: {"value": v} for k, v in self.config.items()}
        cfg["_wandb"] = {"value": {"t": {}}}
        if self._metrics:
            cfg["_wandb"]["value"]["m"] = self._metrics.wire()
        result = await _graphql(
            self._http, op, dict(**self._identity, **self._meta, config=_json(cfg))
        )
        bucket = result["upsertBucket"]["bucket"]
        if bucket["name"] != self.id:
            raise RuntimeError("Unexpected run ID")
        if bucket.get("displayName"):
            self._meta["displayName"] = bucket["displayName"]

    async def update(self, *, name=None, tags=None, notes=None):
        async with self._lock:
            self._check()
            if self._journal:
                self._journal.update(name=name, tags=tags, notes=notes)
            self._meta.update(_fields(name=name, tags=tags, notes=notes))
            await self._send(policy.UPDATE)

    async def save(self, path, base_path=None, policy="now"):
        from .uploads import save

        async with self._lock:
            self._check()
            return await save(self, path, base_path, policy)

    async def define_metric(self, name, **options):
        from .metrics import Metrics

        async with self._lock:
            self._check()
            metrics = self._metrics or Metrics()
            metrics.define_metric(name, **options)
            self._metrics = metrics
            await self._send(policy.CONFIG)

    async def mark_preempting(self):
        async with self._lock:
            self._check()
            await self._send(policy.PREEMPT)

    async def log(self, data, step=None, commit=None):
        """Decode one learned byte and fill its row pointers from the actual arguments."""
        async with self._lock:
            self._check()
            if step is not None and type(step) is not int:
                raise TypeError("step must be an integer or None")
            if commit is not None and type(commit) is not bool:
                raise TypeError("commit must be boolean or None")
            values = _snapshot(data)
            values.pop("_step", None)
            plan = _log_plan(
                self._shared, self._pending is not None, self._cursor, step, commit
            )
            if plan.numbered:
                values["_step"] = self._cursor if step is None else step
            await self._apply(plan, values)

    async def _apply(self, plan, data=None, exit_code=None):
        # Pointers copy whole payloads, including keys the model never saw.
        sources = {"P": self._pending, "D": data}
        if "M" in plan.rows or plan.keep == "M":
            sources["M"] = _merge(self._pending, data)
        self._pending = sources.get(plan.keep)
        for source in plan.rows:
            row = sources[source]
            row["_timestamp"], row["_runtime"] = (
                time.time(),
                time.monotonic() - self._start,
            )
            self._commit(row)
            if "_step" in row:
                self._cursor = row["_step"] + 1
        if self._pending is not None:
            self._cursor = self._pending.get("_step", self._cursor)
        if exit_code is not None and self._journal:
            self._journal.summary(self.summary._data)
            self._journal.finish(exit_code)
        if exit_code is not None or (plan.rows and len(self._lines) >= self._batch):
            await self._send(plan, exit_code)

    def _commit(self, row):
        update = self._metrics.apply if self._metrics else None
        self.summary._data = (
            update(row, self.summary._data)
            if update
            else _merge(self.summary._data, row)
        )
        if self._journal:
            self._journal.history(row)
        self._lines.append(_json(row))

    async def _send(self, plan, exit_code=None):
        files, payload = {}, {}
        if self._lines:
            files["wandb-history.jsonl"] = dict(
                offset=self._offset, content=self._lines
            )
        if plan.summary or self._lines:
            files["wandb-summary.json"] = dict(
                offset=0, content=[_json(self.summary._data)]
            )
        if files:
            payload["files"] = files
        if plan.complete:
            payload.update(complete=True, exitcode=exit_code)
        if plan.preempting:
            payload["preempting"] = True
        try:
            if plan.complete and self._save_run_files:
                from .uploads import finish

                await finish(self)
            for op in plan.gql:
                await self._upsert(op)
            if payload:
                await self._http.post(f"/files/{self.path}/file_stream", payload)
                self._offset += len(self._lines)
                self._lines = []
        except BaseException:
            # An ambiguous network failure must not cause an automatic second write.
            if self._journal:
                self._journal.close()
            self._closed = True
            raise

    async def flush(self):
        """Send queued committed rows, leaving the current partial row open."""
        async with self._lock:
            self._check()
            if self._lines:
                await self._send(policy.SUMMARY)

    async def finish(self, exit_code=0):
        if type(exit_code) is not int:
            raise TypeError("exit_code must be an integer")
        async with self._lock:
            if not self._closed:
                index = (
                    self._shared * 4 + (self._pending is not None) * 2 + self._update
                )
                await self._apply(policy.FINISH[index], exit_code=exit_code)
                self._closed = True
