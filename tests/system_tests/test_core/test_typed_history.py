from __future__ import annotations

import math
import os
import subprocess
import sys
import time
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

_IGNORED_KEYS = frozenset({"_timestamp", "_runtime"})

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


def _assert_values_equal(expected: Any, actual: Any, path: str) -> None:
    assert type(actual) is type(expected), (
        f"type mismatch at {path}: expected {type(expected).__name__} ({expected!r}), "
        f"got {type(actual).__name__} ({actual!r})"
    )
    if isinstance(expected, float) and math.isnan(expected):
        assert math.isnan(actual), f"expected NaN at {path}, got {actual!r}"
        return
    if isinstance(expected, dict):
        assert set(actual.keys()) == set(expected.keys()), (
            f"key mismatch at {path}: expected {sorted(expected)}, got {sorted(actual)}"
        )
        for key in expected:
            _assert_values_equal(expected[key], actual[key], f"{path}.{key}")
        return
    if isinstance(expected, list):
        assert len(actual) == len(expected), (
            f"length mismatch at {path}: expected {len(expected)}, got {len(actual)}"
        )
        for idx, (exp_item, act_item) in enumerate(zip(expected, actual, strict=True)):
            _assert_values_equal(exp_item, act_item, f"{path}[{idx}]")
        return
    assert actual == expected, f"value mismatch at {path}: {expected!r} != {actual!r}"


def _assert_history_equal(
    expected_rows: list[dict[str, Any]],
    actual_rows: list[dict[str, Any]],
) -> None:
    assert len(actual_rows) == len(expected_rows), (
        f"row count mismatch: expected {len(expected_rows)}, got {len(actual_rows)}"
    )
    for idx, (exp_row, act_row) in enumerate(
        zip(expected_rows, actual_rows, strict=True)
    ):
        exp_filtered = {k: v for k, v in exp_row.items() if k not in _IGNORED_KEYS}
        act_filtered = {k: v for k, v in act_row.items() if k not in _IGNORED_KEYS}
        _assert_values_equal(exp_filtered, act_filtered, f"row[{idx}]")


def _assert_typed_history_chunks(
    chunks: list[tuple[int, int]],
    *,
    expected_rows: int,
    start_offset: int = 0,
    min_chunks: int = 1,
) -> None:
    assert len(chunks) >= min_chunks, (
        f"expected at least {min_chunks} typed history chunk(s), got {chunks}"
    )
    next_offset = start_offset
    for offset, row_count in chunks:
        assert offset == next_offset, (
            f"non-contiguous typed history chunk offset: expected {next_offset}, got {chunks}"
        )
        assert row_count > 0, f"expected positive row_count in {chunks}"
        next_offset += row_count
    assert next_offset - start_offset == expected_rows, (
        f"typed history row count mismatch: expected {expected_rows}, got {chunks}"
    )


def _wait_for_history_upload(
    spy: WandbBackendSpy,
    run_id: str,
    *,
    typed: bool,
    timeout: float = 10.0,
) -> None:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        with spy.freeze() as snapshot:
            if run_id in snapshot.run_ids():
                if typed and snapshot.typed_history_chunks(run_id=run_id):
                    return
                if not typed and snapshot.history(run_id=run_id):
                    return
        time.sleep(0.05)
    raise AssertionError(
        f"Timed out waiting for first {'typed' if typed else 'jsonl'} history chunk"
    )


def _log_sequence(
    run: wandb.Run,
    rows: list[tuple[dict[str, Any], int | None]],
    *,
    spy: WandbBackendSpy | None = None,
    typed: bool = False,
    split_after: int | None = None,
) -> None:
    for idx, (data, step) in enumerate(rows):
        if step is None:
            run.log(data)
        else:
            run.log(data, step=step, commit=True)
        if split_after is not None and idx + 1 == split_after and spy is not None:
            _wait_for_history_upload(spy, run.id, typed=typed)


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


def test_typed_history_wire_format_and_stored_parity(
    user: str,
    wandb_backend_spy: WandbBackendSpy,
    filestream_proto_v1_mode: str,
    stub_server_features: Callable[[dict[str, bool]], None],
):
    _configure_proto_v1_on(filestream_proto_v1_mode, stub_server_features)

    with wandb.init(
        settings=wandb.Settings(
            x_file_stream_history_encoding="jsonl",
            x_file_stream_transmit_interval=1,
        ),
    ) as jsonl_run:
        _log_sequence(
            jsonl_run,
            _TEST_SEQUENCE,
            spy=wandb_backend_spy,
            typed=False,
            split_after=3,
        )

    with wandb.init(
        settings=wandb.Settings(
            x_file_stream_history_encoding="proto+v1",
            x_file_stream_transmit_interval=1,
        ),
    ) as typed_run:
        _log_sequence(
            typed_run,
            _TEST_SEQUENCE,
            spy=wandb_backend_spy,
            typed=True,
            split_after=3,
        )

    with wandb_backend_spy.freeze() as snapshot:
        typed_cts = {
            _media_type(ct)
            for ct in snapshot.file_stream_content_types(run_id=typed_run.id)
        }
        assert typed_cts == {_FILESTREAM_PROTO_CONTENT_TYPE}
        assert snapshot.history(run_id=typed_run.id) == {}
        _assert_typed_history_chunks(
            snapshot.typed_history_chunks(run_id=typed_run.id),
            expected_rows=len(_TEST_SEQUENCE),
            min_chunks=2,
        )

    jsonl_rows, jsonl_count = _read_stored_history(
        user, jsonl_run.entity, jsonl_run.project, jsonl_run.id
    )
    typed_rows, typed_count = _read_stored_history(
        user, typed_run.entity, typed_run.project, typed_run.id
    )
    assert jsonl_count == len(_TEST_SEQUENCE)
    assert typed_count == len(_TEST_SEQUENCE)
    _assert_history_equal(jsonl_rows, typed_rows)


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


@pytest.mark.parametrize(
    ("first_encoding", "second_encoding"),
    [("jsonl", "proto+v1"), ("proto+v1", "jsonl")],
)
def test_resume_across_encodings(
    first_encoding: str,
    second_encoding: str,
    user: str,
    wandb_backend_spy: WandbBackendSpy,
    filestream_proto_v1_mode: str,
    stub_server_features: Callable[[dict[str, bool]], None],
):
    _configure_proto_v1_on(filestream_proto_v1_mode, stub_server_features)

    with wandb.init(
        settings=wandb.Settings(x_file_stream_history_encoding="jsonl"),
    ) as ref_run:
        _log_sequence(ref_run, _TEST_SEQUENCE)

    first_half = _TEST_SEQUENCE[:3]
    second_half = _TEST_SEQUENCE[3:]

    with wandb.init(
        settings=wandb.Settings(x_file_stream_history_encoding=first_encoding),
    ) as run1:
        run_id = run1.id
        entity = run1.entity
        project = run1.project
        _log_sequence(run1, first_half)

    with wandb_backend_spy.freeze() as snap1:
        seg1_cts = [
            _media_type(ct) for ct in snap1.file_stream_content_types(run_id=run_id)
        ]
        seg1_chunks = snap1.typed_history_chunks(run_id=run_id)
        seg1_jsonl = snap1.history(run_id=run_id)

    if first_encoding == "proto+v1":
        assert set(seg1_cts) == {_FILESTREAM_PROTO_CONTENT_TYPE}
        assert seg1_jsonl == {}
        _assert_typed_history_chunks(
            seg1_chunks, expected_rows=len(first_half), start_offset=0
        )
    else:
        assert set(seg1_cts) == {"application/json"}
        assert seg1_chunks == []
        assert len(seg1_jsonl) == len(first_half)

    with wandb.init(
        id=run_id,
        project=project,
        resume="must",
        settings=wandb.Settings(x_file_stream_history_encoding=second_encoding),
    ) as run2:
        _log_sequence(run2, second_half)

    with wandb_backend_spy.freeze() as snap2:
        seg2_cts = [
            _media_type(ct)
            for ct in snap2.file_stream_content_types(run_id=run_id)[len(seg1_cts) :]
        ]
        seg2_chunks = snap2.typed_history_chunks(run_id=run_id)[len(seg1_chunks) :]
        seg2_jsonl = snap2.history(run_id=run_id)

    if second_encoding == "proto+v1":
        assert set(seg2_cts) == {_FILESTREAM_PROTO_CONTENT_TYPE}
        assert len(seg2_jsonl) == len(seg1_jsonl)
        _assert_typed_history_chunks(
            seg2_chunks,
            expected_rows=len(second_half),
            start_offset=len(first_half),
        )
    else:
        assert set(seg2_cts) == {"application/json"}
        assert seg2_chunks == []
        assert len(seg2_jsonl) == len(second_half)

    ref_rows, _ = _read_stored_history(
        user, ref_run.entity, ref_run.project, ref_run.id
    )
    resumed_rows, resumed_count = _read_stored_history(user, entity, project, run_id)
    assert resumed_count == len(_TEST_SEQUENCE)
    _assert_history_equal(ref_rows, resumed_rows)


def test_resume_across_capability_toggle(
    user: str,
    wandb_backend_spy: WandbBackendSpy,
    filestream_proto_v1_mode: str,
    stub_server_features: Callable[[dict[str, bool]], None],
):
    _require_proto_support(filestream_proto_v1_mode)

    first_half = _TEST_SEQUENCE[:3]
    second_half = _TEST_SEQUENCE[3:]

    stub_server_features({"FILESTREAM_PROTO_V1": False, "TYPED_SYSTEM_METRICS": False})
    with wandb.init(
        settings=wandb.Settings(x_file_stream_history_encoding="proto+v1"),
    ) as run1:
        run_id = run1.id
        entity = run1.entity
        project = run1.project
        _log_sequence(run1, first_half)

    with wandb_backend_spy.freeze() as snap1:
        seg1_cts = [
            _media_type(ct) for ct in snap1.file_stream_content_types(run_id=run_id)
        ]
        assert set(seg1_cts) == {"application/json"}
        assert snap1.typed_history_chunks(run_id=run_id) == []

    stub_server_features({"FILESTREAM_PROTO_V1": True, "TYPED_SYSTEM_METRICS": False})
    with wandb.init(
        id=run_id,
        project=project,
        resume="must",
        settings=wandb.Settings(x_file_stream_history_encoding="proto+v1"),
    ) as run2:
        _log_sequence(run2, second_half)

    with wandb_backend_spy.freeze() as snap2:
        seg2_cts = [
            _media_type(ct)
            for ct in snap2.file_stream_content_types(run_id=run_id)[len(seg1_cts) :]
        ]
        assert set(seg2_cts) == {_FILESTREAM_PROTO_CONTENT_TYPE}
        _assert_typed_history_chunks(
            snap2.typed_history_chunks(run_id=run_id),
            expected_rows=len(second_half),
            start_offset=len(first_half),
        )

    rows, line_count = _read_stored_history(user, entity, project, run_id)
    assert len(rows) == len(_TEST_SEQUENCE)
    assert line_count == len(_TEST_SEQUENCE)


def test_offline_sync_typed_history(
    user: str,
    wandb_backend_spy: WandbBackendSpy,
    filestream_proto_v1_mode: str,
    stub_server_features: Callable[[dict[str, bool]], None],
):
    _configure_proto_v1_on(filestream_proto_v1_mode, stub_server_features)

    project = "typed-history-offline-sync"
    with wandb.init(
        project=project,
        settings=wandb.Settings(x_file_stream_history_encoding="jsonl"),
    ) as ref_run:
        _log_sequence(ref_run, _TEST_SEQUENCE)

    with wandb.init(project=project, mode="offline") as offline_run:
        run_id = offline_run.id
        sync_dir = offline_run.settings.sync_dir
        _log_sequence(offline_run, _TEST_SEQUENCE)

    env = {**os.environ, "WANDB_X_FILE_STREAM_HISTORY_ENCODING": "proto+v1"}
    result = subprocess.run(
        [sys.executable, "-m", "wandb", "sync", sync_dir],
        env=env,
        capture_output=True,
        text=True,
        check=False,
    )
    assert result.returncode == 0, (
        f"wandb sync failed:\n{result.stdout}\n{result.stderr}"
    )

    with wandb_backend_spy.freeze() as snapshot:
        content_types = {
            _media_type(ct) for ct in snapshot.file_stream_content_types(run_id=run_id)
        }
        assert content_types == {_FILESTREAM_PROTO_CONTENT_TYPE}
        assert snapshot.history(run_id=run_id) == {}
        _assert_typed_history_chunks(
            snapshot.typed_history_chunks(run_id=run_id),
            expected_rows=len(_TEST_SEQUENCE),
        )

    ref_rows, _ = _read_stored_history(user, ref_run.entity, project, ref_run.id)
    synced_rows, synced_count = _read_stored_history(user, user, project, run_id)
    assert synced_count == len(_TEST_SEQUENCE)
    _assert_history_equal(ref_rows, synced_rows)


def test_forced_415_downgrades_to_jsonl(
    user: str,
    wandb_backend_spy: WandbBackendSpy,
    filestream_proto_v1_mode: str,
    stub_server_features: Callable[[dict[str, bool]], None],
):
    _configure_proto_v1_on(filestream_proto_v1_mode, stub_server_features)

    with wandb.init(
        settings=wandb.Settings(x_file_stream_history_encoding="jsonl"),
    ) as ref_run:
        _log_sequence(ref_run, _TEST_SEQUENCE)

    wandb_backend_spy.stub_filestream("unsupported media type", status=415, n_times=1)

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

    ref_rows, _ = _read_stored_history(
        user, ref_run.entity, ref_run.project, ref_run.id
    )
    actual_rows, actual_count = _read_stored_history(
        user, run.entity, run.project, run.id
    )
    assert actual_count == len(_TEST_SEQUENCE)
    _assert_history_equal(ref_rows, actual_rows)
