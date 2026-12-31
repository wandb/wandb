"""Unit tests for ProbeSet (in-memory, local JSONL, and W&B Artifact paths)."""

from __future__ import annotations

import io
from collections.abc import Iterator
from contextlib import contextmanager
from pathlib import Path
from types import SimpleNamespace
from typing import Any

import pytest
import wandb
from wandb.activations.probes import Message, ProbeSet


class _FakeArtifact:
    def __init__(
        self, name: str, type: str, metadata: dict[str, Any] | None = None
    ) -> None:
        self.name = name
        self.type = type
        self.metadata = metadata or {}
        self.qualified_name = f"acme/demo/{name}:v0"
        self.files: dict[str, str] = {}
        self.waited = False

    @contextmanager
    def new_file(
        self, name: str, mode: str = "w", encoding: str = "utf-8"
    ) -> Iterator[io.StringIO]:
        buf = io.StringIO()
        yield buf
        self.files[name] = buf.getvalue()

    def wait(self) -> _FakeArtifact:
        self.waited = True
        return self


class _FakeRun:
    def __init__(self, *, offline: bool = False) -> None:
        self.entity = "acme"
        self.project = "demo"
        self.offline = offline
        self.logged: list[tuple[_FakeArtifact, Any]] = []

    def log_artifact(
        self, artifact: _FakeArtifact, aliases: Any = None
    ) -> _FakeArtifact:
        self.logged.append((artifact, aliases))
        return artifact

    def use_artifact(self, ref: str, type: str | None = None) -> Any:
        raise NotImplementedError


def test_probeset_in_memory_and_jsonl_roundtrip(tmp_path: Path) -> None:
    ps = ProbeSet()
    ps.add_text(
        "hello world", id="p0", label="greet", metadata={"category": "greeting"}
    )
    ps.add_chat(
        [
            Message(role="system", content="be concise"),
            Message(role="user", content="2+2?"),
        ],
        id="p1",
        metadata={"category": "math"},
    )
    assert len(ps) == 2

    out = tmp_path / "probes.jsonl"
    ps.to_jsonl(out)

    loaded = ProbeSet.from_jsonl(out)
    rows = list(loaded)
    assert len(rows) == 2
    assert rows[0]["text"] == "hello world"
    assert rows[0]["id"] == "p0"
    assert rows[0]["label"] == "greet"
    assert rows[0]["metadata"] == {"category": "greeting"}
    assert rows[1]["messages"] == [
        {"role": "system", "content": "be concise"},
        {"role": "user", "content": "2+2?"},
    ]
    assert rows[1]["metadata"] == {"category": "math"}


def test_probeset_validation_errors(tmp_path: Path) -> None:
    ps = ProbeSet()
    with pytest.raises(ValueError, match="non-empty messages"):
        ps.add_chat([])
    with pytest.raises(TypeError, match="string role and content"):
        ps.add_chat([{"role": 123, "content": "hi"}])  # type: ignore[list-item]
    # Custom, empty, and "all" roles are accepted without restriction.
    ps.add_chat(
        [
            {"role": "developer", "content": "follow policy"},
            {"role": "", "content": "unlabeled turn"},
            {"role": "all", "content": "global turn"},
        ]
    )
    ps.add_text("ok", id="dup")
    with pytest.raises(ValueError, match="duplicate id"):
        ps.add_text("again", id="dup")

    bad_jsonl = tmp_path / "bad.jsonl"
    bad_jsonl.write_text('{"text": "x", "unknown": 1}\n', encoding="utf-8")
    with pytest.raises(ValueError, match="unknown fields"):
        ProbeSet.from_jsonl(bad_jsonl)

    both_jsonl = tmp_path / "both.jsonl"
    both_jsonl.write_text(
        '{"text": "x", "messages": [{"role": "user", "content": "hi"}]}\n',
        encoding="utf-8",
    )
    with pytest.raises(ValueError, match="expected exactly one of text or messages"):
        ProbeSet.from_jsonl(both_jsonl)

    with pytest.raises(ValueError, match="Cannot save an empty probe set"):
        ProbeSet().to_jsonl(tmp_path / "never.jsonl")

    empty_jsonl = tmp_path / "empty.jsonl"
    empty_jsonl.write_text("\n", encoding="utf-8")
    with pytest.raises(ValueError, match="empty probe set"):
        ProbeSet.from_jsonl(empty_jsonl)


def test_probeset_log_online_and_offline(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(wandb, "Artifact", _FakeArtifact)
    monkeypatch.setattr(wandb, "run", None)

    ps = ProbeSet()
    ps.add_text("probe one")

    online_run = _FakeRun(offline=False)
    ref = ps.log("eval-probes", run=online_run, aliases=["latest"])
    assert ref == "acme/demo/eval-probes:v0"
    assert len(online_run.logged) == 1
    art, aliases = online_run.logged[0]
    assert art.type == "activation_probe_set"
    assert art.waited is True
    assert aliases == ["latest"]
    assert "probes.jsonl" in art.files

    offline_run = _FakeRun(offline=True)
    offline_ref = ps.log("eval-probes", run=offline_run)
    assert offline_ref == "acme/demo/eval-probes:v0"
    offline_art, _ = offline_run.logged[0]
    assert offline_art.waited is False


def test_probeset_load_from_artifact(tmp_path: Path) -> None:
    ps = ProbeSet()
    ps.add_text("alpha")
    ps.add_chat([Message(role="user", content="beta")])
    jsonl_path = ps.to_jsonl(tmp_path / "probes.jsonl")

    class _RunWithArtifact(_FakeRun):
        def use_artifact(self, ref: str, type: str | None = None) -> Any:
            assert ref == "acme/demo/eval-probes:v0"
            assert type == "activation_probe_set"
            return SimpleNamespace(
                metadata={"schema_version": 1},
                get_entry=lambda name: SimpleNamespace(
                    download=lambda: str(jsonl_path)
                ),
            )

    loaded = ProbeSet.load("acme/demo/eval-probes:v0", run=_RunWithArtifact())
    rows = list(loaded)
    assert len(rows) == 2
    assert rows[0]["text"] == "alpha"
    assert rows[1]["messages"] == [{"role": "user", "content": "beta"}]

    class _RunWithUnsupportedVersion(_FakeRun):
        def use_artifact(self, ref: str, type: str | None = None) -> Any:
            return SimpleNamespace(
                metadata={"schema_version": 2},
                get_entry=lambda name: SimpleNamespace(
                    download=lambda: str(jsonl_path)
                ),
            )

    with pytest.raises(ValueError, match="schema_version 1"):
        ProbeSet.load("acme/demo/eval-probes:v1", run=_RunWithUnsupportedVersion())
