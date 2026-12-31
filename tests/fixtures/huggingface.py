from __future__ import annotations

from typing import Any


def import_fragment_dict(
    state: str = "RUNNING",
    phase: str | None = "DOWNLOADING",
    events: list[dict[str, Any]] | None = None,
    **overrides: Any,
) -> dict[str, Any]:
    fragment: dict[str, Any] = {
        "__typename": "RegistryHuggingFaceImport",
        "id": "aW1wb3J0OjEyMw==",
        "state": state,
        "phase": phase,
        "errorCode": None,
        "errorMessage": None,
        "stats": None,
        "createdAt": "2026-01-01T00:00:00Z",
        "terminalAt": None,
        "hfRepoId": "org/model",
        "hfRequestedRevision": "main",
        "hfResolvedRevision": None,
        "entity": {"name": "my-team"},
        "project": {"name": "huggingface-imports"},
        "registryProject": {"name": "wandb-registry-my-registry"},
        "registryCollectionName": "my-collection",
        "artifact": None,
        "artifactRef": None,
        "registryRef": None,
        "events": {"edges": [{"node": e} for e in (events or [])]},
    }
    fragment.update(overrides)
    return fragment
