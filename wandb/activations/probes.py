"""probes.jsonl contains one ProbeRow per line. File order defines probe_index.

Example lines:
    {"id":"geo-1","text":"The capital of France is"}
    {"messages":[{"role":"system","content":"Be brief."},
                 {"role":"user","content":"What is 1+1?"}]}
"""

from __future__ import annotations

import json
from collections.abc import Iterator, Mapping
from pathlib import Path
from typing import Any, TypedDict

_ARTIFACT_TYPE = "activation_probe_set"
_FILE = "probes.jsonl"


class Message(TypedDict):
    role: str
    content: str


class _ProbeFields(TypedDict, total=False):
    id: str
    label: str
    metadata: dict[str, Any]


class TextProbe(_ProbeFields):
    text: str


class ChatProbe(_ProbeFields):
    messages: list[Message]


ProbeRow = TextProbe | ChatProbe


def _validate_messages(probe: str, messages: Any) -> None:
    if not isinstance(messages, list) or not messages:
        raise ValueError(f"{probe}: expected a non-empty messages list")
    for i, msg in enumerate(messages):
        if not isinstance(msg, dict) or msg.keys() != {"role", "content"}:
            raise ValueError(
                f"{probe}: messages[{i}] must contain exactly role and content"
            )
        if not isinstance(msg["role"], str) or not isinstance(msg["content"], str):
            raise TypeError(f"{probe}: messages[{i}] needs string role and content")


class ProbeSet:
    """Ordered probe collection for in-memory, JSONL, or W&B Artifact use."""

    def __init__(self) -> None:
        self._lines: list[str] = []
        self._ids: set[str] = set()

    def add_text(
        self,
        text: str,
        *,
        id: str | None = None,
        label: str | None = None,
        metadata: dict[str, Any] | None = None,
    ) -> None:
        self._add({"text": text}, id, label, metadata)

    def add_chat(
        self,
        messages: list[Message],
        *,
        id: str | None = None,
        label: str | None = None,
        metadata: dict[str, Any] | None = None,
    ) -> None:
        self._add({"messages": messages}, id, label, metadata)

    def _add(
        self,
        row: ProbeRow,
        id: str | None,
        label: str | None,
        metadata: dict[str, Any] | None,
    ) -> None:
        if id is not None:
            row["id"] = id
        if label is not None:
            row["label"] = label
        if metadata is not None:
            row["metadata"] = metadata
        self._append(row)

    def _append(self, row: Mapping[str, Any]) -> None:
        probe = f"Probe {len(self._lines)}"
        if not isinstance(row, dict) or ("text" in row) == ("messages" in row):
            raise ValueError(f"{probe}: expected exactly one of text or messages")
        schema = TextProbe if "text" in row else ChatProbe
        unknown = row.keys() - schema.__annotations__.keys()
        if unknown:
            raise ValueError(f"{probe}: unknown fields {sorted(unknown)}")
        for key in ("text", "label", "id"):
            if key in row and not isinstance(row[key], str):
                raise ValueError(f"{probe}: {key} must be a string")
        if "metadata" in row and not isinstance(row["metadata"], dict):
            raise ValueError(f"{probe}: metadata must be an object")
        if "messages" in row:
            _validate_messages(probe, row["messages"])
        if row.get("id") in self._ids:
            raise ValueError(f"{probe}: duplicate id {row['id']!r}")
        self._lines.append(json.dumps(row, ensure_ascii=False, allow_nan=False))
        if "id" in row:
            self._ids.add(row["id"])

    def __len__(self) -> int:
        return len(self._lines)

    def __iter__(self) -> Iterator[ProbeRow]:
        return map(json.loads, self._lines)

    def to_jsonl(self, path: str | Path) -> Path:
        """Write probes to a local JSONL file for version control or offline reuse."""
        if not self._lines:
            raise ValueError("Cannot save an empty probe set")
        dest = Path(path)
        dest.parent.mkdir(parents=True, exist_ok=True)
        with dest.open("w", encoding="utf-8") as f:
            for line in self._lines:
                f.write(line + "\n")
        return dest

    @classmethod
    def from_jsonl(cls, path: str | Path) -> ProbeSet:
        """Read and validate a local probes.jsonl file without W&B network access."""
        src = Path(path)
        probes = cls()
        with src.open("r", encoding="utf-8") as f:
            for i, line in enumerate(f, 1):
                stripped = line.strip()
                if not stripped:
                    continue
                try:
                    probes._append(json.loads(stripped))
                except (ValueError, TypeError) as exc:
                    raise ValueError(f"{src} line {i}: {exc}") from exc
        if not probes._lines:
            raise ValueError(f"{src}: empty probe set")
        return probes

    def log(
        self,
        name: str,
        *,
        run: Any | None = None,
        aliases: list[str] | None = None,
    ) -> str:
        """Optionally log probes as a versioned W&B Artifact for team sharing."""
        import wandb

        if not self._lines:
            raise ValueError("Cannot log an empty probe set")
        artifact = wandb.Artifact(
            name, type=_ARTIFACT_TYPE, metadata={"schema_version": 1}
        )
        with artifact.new_file(_FILE, mode="w", encoding="utf-8") as f:
            for line in self._lines:
                f.write(line + "\n")
        target = run if run is not None else wandb
        log_kwargs: dict[str, Any] = {}
        if aliases is not None:
            log_kwargs["aliases"] = list(aliases)
        logged = target.log_artifact(artifact, **log_kwargs)
        active_run = run if run is not None else getattr(wandb, "run", None)
        if not bool(getattr(active_run, "offline", False)) and hasattr(logged, "wait"):
            logged.wait()
        return str(getattr(logged, "qualified_name", None) or name)

    @classmethod
    def load(cls, ref: str, *, run: Any | None = None) -> ProbeSet:
        """Read and validate a versioned probe Artifact before running model forwards."""
        if run is None:
            import wandb

            source: Any = wandb
        else:
            source = run
        artifact = source.use_artifact(ref, type=_ARTIFACT_TYPE)
        if artifact.metadata.get("schema_version") != 1:
            raise ValueError(f"{ref}: expected probe set schema_version 1")
        return cls.from_jsonl(artifact.get_entry(_FILE).download())
