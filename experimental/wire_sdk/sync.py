"""Synchronous W&B-style calls with one bounded FIFO and event loop per run."""

from __future__ import annotations

import asyncio
import os
from collections import deque
from collections.abc import Mapping
from concurrent.futures import ThreadPoolExecutor
from contextvars import ContextVar
from dataclasses import dataclass
from threading import RLock

from . import _snapshot, _value
from . import init as _init
from . import login as _login

_client = ContextVar("wire_sdk_client", default=None)


@dataclass(frozen=True)
class Settings:
    mode: str = "online"
    x_primary: bool = True
    x_label: str | None = None
    x_update_finish_state: bool | None = None


def login(*, key=None, host=None, base_url=None, verify=True):
    """Authenticate in the caller's context, also from notebooks with a running loop."""
    if host and base_url and host != base_url:
        raise ValueError("Conflicting host and base_url")
    _client.set(None)
    auth = _login(key=key, base_url=base_url or host, verify=verify)
    with ThreadPoolExecutor(1) as pool:
        _client.set(pool.submit(asyncio.run, auth).result())
    return True


def init(*, settings=None, **kwargs):
    settings = settings or Settings()
    kwargs.setdefault("mode", settings.mode)
    kwargs.setdefault("dir", os.environ.get("WANDB_DIR", "."))
    kwargs.setdefault("batch_size", 16)
    kwargs.setdefault("save_run_files", True)
    flag = settings.x_update_finish_state
    kwargs.setdefault(
        "update_finish_state", settings.x_primary if flag is None else flag
    )
    if kwargs.get("tags") is not None:
        kwargs["tags"] = _value(kwargs["tags"])
    client = _client.get()
    start = (
        client.init if client and not {"api_key", "base_url"} & kwargs.keys() else _init
    )
    return Run(start(**kwargs), settings)


class _Fields(Mapping):
    def __init__(self, run, source):
        self._run, self._source = run, source

    def __getitem__(self, key):
        self._run._drain()
        return _value(self._source[key])

    def __iter__(self):
        self._run._drain()
        return iter(tuple(self._source))

    def __len__(self):
        self._run._drain()
        return len(self._source)

    def __setitem__(self, key, value):
        self.update({key: value})

    def update(self, data, *, allow_val_change=False):
        self._run._submit(
            self._source.update, _snapshot(data), allow_val_change=allow_val_change
        )


def _metadata(key):
    def get(run):
        run._drain()
        return getattr(run._inner, key)

    def set_value(run, value):
        run._submit(run._inner.update, **{key: _value(value)})

    return property(get, set_value)


class Run:
    name = _metadata("name")
    tags = _metadata("tags")
    notes = _metadata("notes")

    def __init__(self, start, settings):
        self.settings = settings
        self._pool = ThreadPoolExecutor(1, thread_name_prefix="wire-sdk")
        self._loop = asyncio.Runner()
        self._lock = RLock()
        self._pending = deque()
        self._error = None
        self._closed = False
        try:
            self._inner = self._pool.submit(self._loop.run, start).result()
        except BaseException:
            self._shutdown()
            raise
        self.config = _Fields(self, self._inner.config)
        self.summary = _Fields(self, self._inner.summary)

    def __getattr__(self, name):
        if name in (
            "id",
            "entity",
            "project",
            "path",
            "group",
            "job_type",
            "resumed",
            "journal_path",
        ):
            return getattr(self._inner, name)
        raise AttributeError(name)

    @property
    def step(self):
        self._drain()
        return self._inner.step

    def _write(self, method, args, kwargs):
        # Stop on the first error. Never retry an ambiguous HTTP write.
        if self._error is None:
            try:
                return self._loop.run(method(*args, **kwargs))
            except BaseException as exc:
                self._error = exc

    def _submit(self, method, *args, **kwargs):
        with self._lock:
            if self._closed:
                raise RuntimeError("Run already finished")
            if len(self._pending) == 128:
                self._pending.popleft().result()
            future = self._pool.submit(self._write, method, args, kwargs)
            self._pending.append(future)
            return future

    def _drain(self):
        with self._lock:
            while self._pending:
                self._pending.popleft().result()
            if self._error is not None:
                raise self._error

    def log(self, data, step=None, commit=None):
        self._submit(self._inner.log, _snapshot(data), step=step, commit=commit)

    def save(self, path, base_path=None, policy="now"):
        result = self._submit(self._inner.save, path, base_path, policy)
        self._drain()
        return result.result()

    def define_metric(self, name, **options):
        self._submit(self._inner.define_metric, name, **options)

    def mark_preempting(self):
        self._submit(self._inner.mark_preempting)

    def flush(self):
        self._submit(self._inner.flush)
        self._drain()

    def _shutdown(self):
        self._closed = True
        if hasattr(self, "_inner") and self._inner._journal:
            self._inner._journal.close()
        self._pool.submit(self._loop.close).result()
        self._pool.shutdown()

    def finish(self, exit_code=0):
        with self._lock:
            if not self._closed:
                try:
                    self._submit(self._inner.finish, exit_code=exit_code)
                    self._drain()
                finally:
                    self._shutdown()

    def __enter__(self):
        return self

    def __exit__(self, exc_type, exc, tb):
        self.finish(exit_code=int(exc_type is not None))
