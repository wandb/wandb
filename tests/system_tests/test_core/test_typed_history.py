from __future__ import annotations

import os
from collections.abc import Callable
from typing import Any

import pytest
import requests
import wandb

from tests.fixtures.wandb_backend_spy import WandbBackendSpy
from tests.fixtures.wandb_backend_spy.spy import _FILESTREAM_PROTO_CONTENT_TYPE

_ENV_VAR = "WANDB_TEST_FILESTREAM_PROTO_V1"
_VALID_MODES = frozenset({"unsupported", "accepted", "advertised"})

_SERVER_FEATURES_QUERY = """
query ServerFeaturesQuery {
  serverInfo {
    features {
      name
      isEnabled
    }
  }
}
"""

_TEST_SEQUENCE: list[tuple[dict[str, Any], int | None]] = [
    ({"i": 42, "f": 3.5, "b": True, "s": "hello", "n": None}, None),
    ({"big": 2**53 + 1, "neg_big": -(2**53 + 3), "whole_f": 1.0}, None),
    (
        {
            "nan": float("nan"),
            "pos_inf": float("inf"),
            "neg_inf": float("-inf"),
        },
        None,
    ),
    (
        {
            "nested": {"a": 1, "b": [2, "three", None]},
            "arr": [1, 2.5, False],
        },
        None,
    ),
    ({"only_late": "appeared", "i": 99}, 10),
    ({"i": 100, "f": -0.25, "b": False}, None),
]


def _fetch_server_features(base_url: str, api_key: str) -> list[dict[str, Any]]:
    resp = requests.post(
        f"{base_url.rstrip('/')}/graphql",
        json={"query": _SERVER_FEATURES_QUERY},
        auth=("api", api_key),
        timeout=30,
    )
    resp.raise_for_status()
    return list(resp.json()["data"]["serverInfo"]["features"])


def _feature_is_enabled(features: list[dict[str, Any]], name: str) -> bool:
    return any(f.get("name") == name and bool(f.get("isEnabled")) for f in features)


def _media_type(content_type: str) -> str:
    return content_type.split(";", 1)[0].strip().lower()


def _log_sequence(
    run: wandb.Run,
    rows: list[tuple[dict[str, Any], int | None]],
) -> None:
    for data, step in rows:
        if step is None:
            run.log(data)
        else:
            run.log(data, step=step, commit=True)


def _read_stored_history(
    user: str,
    entity: str,
    project: str,
    run_id: str,
) -> tuple[list[dict[str, Any]], int]:
    api_run = wandb.Api(api_key=user).run(f"{entity}/{project}/{run_id}")
    rows = list(api_run.scan_history(use_cache=False))
    line_count = api_run._attrs["historyLineCount"]
    return rows, line_count


@pytest.fixture
def filestream_proto_v1_mode(local_wandb_backend, user: str) -> str:
    declared = os.environ.get(_ENV_VAR, "").strip()
    if declared:
        assert declared in _VALID_MODES, (
            f"Unexpected {_ENV_VAR}={declared!r}; expected one of {sorted(_VALID_MODES)}"
        )
        return declared

    features = _fetch_server_features(local_wandb_backend.base_url, user)
    if _feature_is_enabled(features, "FILESTREAM_PROTO_V1"):
        return "advertised"
    return "accepted"


@pytest.fixture
def stub_server_features(
    local_wandb_backend,
    user: str,
    wandb_backend_spy: WandbBackendSpy,
    filestream_proto_v1_mode: str,
) -> Callable[[dict[str, bool]], None]:
    real_features: list[dict[str, Any]] | None = None

    def _stub(overrides: dict[str, bool]) -> None:
        nonlocal real_features
        if (
            overrides.get("FILESTREAM_PROTO_V1") is True
            and filestream_proto_v1_mode == "unsupported"
        ):
            raise AssertionError(
                "Cannot stub FILESTREAM_PROTO_V1=True when server mode is unsupported"
            )
        if real_features is None:
            real_features = _fetch_server_features(local_wandb_backend.base_url, user)

        by_name = {f["name"]: bool(f["isEnabled"]) for f in real_features}
        by_name.update(overrides)
        features = [{"name": k, "isEnabled": v} for k, v in by_name.items()]

        gql = wandb_backend_spy.gql
        wandb_backend_spy.stub_gql(
            gql.Matcher(operation="ServerFeaturesQuery"),
            gql.Constant(content={"data": {"serverInfo": {"features": features}}}),
        )

    return _stub


def _require_proto_support(mode: str) -> None:
    if mode == "unsupported":
        pytest.skip("Server does not support FILESTREAM_PROTO_V1")


def _configure_proto_v1_on(
    mode: str,
    stub_server_features: Callable[[dict[str, bool]], None],
) -> None:
    _require_proto_support(mode)
    if mode == "accepted":
        stub_server_features(
            {"FILESTREAM_PROTO_V1": True, "TYPED_SYSTEM_METRICS": False}
        )


def test_server_feature_guard(local_wandb_backend, user: str):
    declared = os.environ.get(_ENV_VAR, "").strip()
    if not declared:
        pytest.skip(f"{_ENV_VAR} is not set")
    assert declared in _VALID_MODES, f"Unexpected {_ENV_VAR}={declared!r}"

    features = _fetch_server_features(local_wandb_backend.base_url, user)
    advertised = _feature_is_enabled(features, "FILESTREAM_PROTO_V1")
    assert advertised == (declared == "advertised"), (
        f"{_ENV_VAR}={declared!r} does not match server FILESTREAM_PROTO_V1={advertised}"
    )


def test_wire_format_jsonl_when_proto_advertised(
    wandb_backend_spy: WandbBackendSpy,
    filestream_proto_v1_mode: str,
    stub_server_features: Callable[[dict[str, bool]], None],
):
    _configure_proto_v1_on(filestream_proto_v1_mode, stub_server_features)

    with wandb.init(
        settings=wandb.Settings(x_file_stream_history_encoding="jsonl"),
    ) as run:
        _log_sequence(run, _TEST_SEQUENCE)

    with wandb_backend_spy.freeze() as snapshot:
        content_types = {
            _media_type(ct) for ct in snapshot.file_stream_content_types(run_id=run.id)
        }
        assert content_types == {"application/json"}
        assert snapshot.typed_history_chunks(run_id=run.id) == []
        assert len(snapshot.history(run_id=run.id)) == len(_TEST_SEQUENCE)


def test_wire_format_proto_setting_when_server_off(
    user: str,
    wandb_backend_spy: WandbBackendSpy,
    filestream_proto_v1_mode: str,
    stub_server_features: Callable[[dict[str, bool]], None],
):
    if filestream_proto_v1_mode == "advertised":
        stub_server_features(
            {"FILESTREAM_PROTO_V1": False, "TYPED_SYSTEM_METRICS": False}
        )

    with wandb.init(
        settings=wandb.Settings(x_file_stream_history_encoding="proto+v1"),
    ) as run:
        _log_sequence(run, _TEST_SEQUENCE)

    with wandb_backend_spy.freeze() as snapshot:
        content_types = {
            _media_type(ct) for ct in snapshot.file_stream_content_types(run_id=run.id)
        }
        assert content_types == {"application/json"}
        assert snapshot.typed_history_chunks(run_id=run.id) == []
        assert len(snapshot.history(run_id=run.id)) == len(_TEST_SEQUENCE)

    rows, line_count = _read_stored_history(user, run.entity, run.project, run.id)
    assert len(rows) == len(_TEST_SEQUENCE)
    assert line_count == len(_TEST_SEQUENCE)


@pytest.mark.skip(reason="Waiting for wandb/core#63336")
@pytest.mark.parametrize("history_encoding", ["jsonl", "proto+v1"])
def test_wire_format_with_typed_system_metrics(
    history_encoding: str,
    wandb_backend_spy: WandbBackendSpy,
    filestream_proto_v1_mode: str,
    stub_server_features: Callable[[dict[str, bool]], None],
):
    _require_proto_support(filestream_proto_v1_mode)
    stub_server_features({"FILESTREAM_PROTO_V1": True, "TYPED_SYSTEM_METRICS": True})

    with wandb.init(
        settings=wandb.Settings(x_file_stream_history_encoding=history_encoding),
    ) as run:
        _log_sequence(run, _TEST_SEQUENCE)

    with wandb_backend_spy.freeze() as snapshot:
        content_types = {
            _media_type(ct) for ct in snapshot.file_stream_content_types(run_id=run.id)
        }
        assert content_types == {_FILESTREAM_PROTO_CONTENT_TYPE}
