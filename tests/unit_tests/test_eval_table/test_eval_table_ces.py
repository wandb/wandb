"""Unit tests for the CES-backed wandb.EvalTable."""

from __future__ import annotations

import json
import os
import pathlib
from collections.abc import Iterable
from typing import Any
from unittest.mock import DEFAULT, MagicMock

import numpy as np
import pytest
import wandb
from wandb.errors import Error, UsageError
from wandb.proto import wandb_base_pb2 as bpb
from wandb.proto import wandb_eval_table_pb2 as etpb
from wandb.sdk.data_types._dtypes import AnyType
from wandb.sdk.data_types.eval_table import _writer_ces as ces


@pytest.fixture
def run(mock_run):
    return mock_run(settings={"entity": "e", "project": "p", "mode": "online"})


@pytest.fixture(autouse=True)
def default_eval_table_server_feature_enabled(monkeypatch):
    monkeypatch.setattr(
        "wandb.apis.public.service_api.ServiceApi.feature_enabled",
        lambda self, feature: True,
    )


def _sent(deliver: MagicMock) -> list[etpb.EvalTableData]:
    """Return the tables sent to wandb-core."""
    return [call.args[0].table for call in deliver.call_args_list]


def _value(value: etpb.EvalTableValue) -> Any:
    """Decode a typed value, parsing W&B media JSON."""
    kind = value.WhichOneof("value")
    if kind is None:
        return None
    if kind == "bool_value":
        return value.bool_value
    if kind == "int_value":
        return value.int_value
    if kind == "number_value":
        return value.number_value
    if kind == "string_value":
        return value.string_value
    return json.loads(value.wandb_media_json)


def _named(names: list[str], values: Iterable[etpb.EvalTableValue]) -> dict[str, Any]:
    return dict(zip(names, map(_value, values), strict=True))


def _rows(request: etpb.EvalTableData) -> list[dict[str, Any]]:
    """Decode the request's typed rows into dicts keyed by column name."""
    inputs = [
        field.name
        for field in request.dataset_fields
        if field.source == etpb.EvalTableField.SOURCE_INPUT
    ]
    outputs = [
        field.name
        for field in request.dataset_fields
        if field.source == etpb.EvalTableField.SOURCE_OUTPUT
    ]
    scorers = [scorer.name for scorer in request.scorers]

    rows = []
    for row in request.rows:
        decoded = {"input": None, "output": None, "scores": _named(scorers, row.scores)}
        if row.HasField("input"):
            decoded["input"] = _named(inputs, row.input.values)
        if row.HasField("output"):
            decoded["output"] = _named(outputs, row.output.values)
        if row.example_key:
            decoded["example_key"] = row.example_key
        rows.append(decoded)
    return rows


def _upload_error(
    code: bpb.ErrorInfo.ErrorCode,
    message: str,
) -> etpb.UploadEvalTableResponse:
    """Return wandb-core's response for an EvalTable upload that failed."""
    return etpb.UploadEvalTableResponse(error=bpb.ErrorInfo(code=code, message=message))


def test_ces_eval_table_sends_upload_request(
    deliver_upload_eval_table,
    run,
):
    et = wandb.EvalTable(
        columns=["prompt", "truth", "answer", "confidence", "correct"],
        data=[
            ["2+2", "4", "4", 1, True],
            ["2+3", "5", "4", 0.25, False],
        ],
        input_columns=["prompt", "truth"],
        output_columns=["answer", "confidence"],
        score_columns=["correct"],
        backend="ces",
    )

    run.log({"math_eval": et})

    [request] = _sent(deliver_upload_eval_table)
    assert request.name == "math_eval"
    assert list(request.dataset_fields) == [
        etpb.EvalTableField(
            source=etpb.EvalTableField.SOURCE_INPUT,
            name="prompt",
            value_type=etpb.EVAL_TABLE_VALUE_TYPE_STRING,
        ),
        etpb.EvalTableField(
            source=etpb.EvalTableField.SOURCE_INPUT,
            name="truth",
            value_type=etpb.EVAL_TABLE_VALUE_TYPE_STRING,
        ),
        etpb.EvalTableField(
            source=etpb.EvalTableField.SOURCE_OUTPUT,
            name="answer",
            value_type=etpb.EVAL_TABLE_VALUE_TYPE_STRING,
        ),
        etpb.EvalTableField(
            source=etpb.EvalTableField.SOURCE_OUTPUT,
            name="confidence",
            value_type=etpb.EVAL_TABLE_VALUE_TYPE_NUMBER,
        ),
    ]
    assert list(request.scorers) == [
        etpb.EvalTableScorer(
            name="correct",
            value_type=etpb.EVAL_TABLE_VALUE_TYPE_BOOLEAN,
        ),
    ]
    assert _rows(request) == [
        {
            "input": {"prompt": "2+2", "truth": "4"},
            "output": {"answer": "4", "confidence": 1},
            "scores": {"correct": True},
        },
        {
            "input": {"prompt": "2+3", "truth": "5"},
            "output": {"answer": "4", "confidence": 0.25},
            "scores": {"correct": False},
        },
    ]
    assert et.to_json(run) == {
        "_type": "eval-table-ces",
        "schema_version": 1,
        "ncols": 5,
        "nrows": 2,
        "log_mode": "IMMUTABLE",
        "evaluation_version_id": "evaluation-version-1",
        "dataset_id": "dataset-1",
    }
    assert run._telemetry_obj.feature.eval_table is True
    assert run._telemetry_obj.feature.eval_table_ces is True
    assert run._telemetry_obj.feature.eval_table_weave is False


def test_ces_eval_table_in_offline_run_omits_dataset_ids(
    deliver_upload_eval_table,
    mock_run,
    monkeypatch,
):
    run = mock_run(settings={"mode": "offline"})
    feature_enabled = MagicMock()
    monkeypatch.setattr(
        "wandb.apis.public.service_api.ServiceApi.feature_enabled",
        feature_enabled,
    )
    deliver_upload_eval_table.return_value.wait_or.return_value = (
        etpb.UploadEvalTableResponse(evaluation_version_id="evaluation-version-1")
    )
    et = wandb.EvalTable(
        columns=["prompt", "answer"],
        data=[["2+2", "4"]],
        input_columns=["prompt"],
        output_columns=["answer"],
        backend="ces",
    )

    run.log({"math_eval": et})

    [request] = _sent(deliver_upload_eval_table)
    assert request.name == "math_eval"
    feature_enabled.assert_not_called()
    assert et.to_json(run) == {
        "_type": "eval-table-ces",
        "schema_version": 1,
        "ncols": 2,
        "nrows": 1,
        "log_mode": "IMMUTABLE",
        "evaluation_version_id": "evaluation-version-1",
    }


def test_ces_eval_table_sends_large_tables_in_a_rows_file(
    deliver_upload_eval_table,
    run,
    monkeypatch,
):
    monkeypatch.setattr(ces, "_ROWS_FILE_THRESHOLD_BYTES", 0)
    et = wandb.EvalTable(
        columns=["value"],
        data=[["a"], ["b"]],
        output_columns=["value"],
        backend="ces",
    )

    run.log({"eval": et})

    [request] = _sent(deliver_upload_eval_table)
    assert not request.rows
    rows_file_path = pathlib.Path(request.wandb_rows_file_path)
    assert rows_file_path.parent == pathlib.Path(run.sync_dir, "tmp", "eval-tables")
    assert not rows_file_path.exists()


@pytest.mark.parametrize(
    ("value", "encoded"),
    [(127, b"\x7f"), (128, b"\x80\x01"), (300, b"\xac\x02")],
)
def test_encode_varint(value, encoded):
    assert ces._encode_varint(value) == encoded


def test_ces_eval_table_sends_rows_in_a_file_only_over_the_threshold(
    deliver_upload_eval_table,
    run,
    monkeypatch,
):
    def log(key: str) -> etpb.EvalTableData:
        run.log(
            {
                key: wandb.EvalTable(
                    columns=["value"],
                    data=[["a"], ["b"]],
                    output_columns=["value"],
                    backend="ces",
                )
            }
        )
        return _sent(deliver_upload_eval_table)[-1]

    rows_bytes = sum(row.ByteSize() for row in log("inline").rows)
    monkeypatch.setattr(ces, "_ROWS_FILE_THRESHOLD_BYTES", rows_bytes)
    at_threshold = log("at_threshold")
    monkeypatch.setattr(ces, "_ROWS_FILE_THRESHOLD_BYTES", rows_bytes - 1)
    over_threshold = log("over_threshold")

    assert len(at_threshold.rows) == 2
    assert not at_threshold.wandb_rows_file_path
    assert not over_threshold.rows
    assert over_threshold.wandb_rows_file_path


def test_ces_eval_table_deletes_rows_file_if_writing_it_fails(
    deliver_upload_eval_table,
    run,
    monkeypatch,
    mocker,
):
    monkeypatch.setattr(ces, "_ROWS_FILE_THRESHOLD_BYTES", 0)
    mocker.patch.object(ces, "_write_wandb_rows_file", side_effect=OSError("disk full"))
    et = wandb.EvalTable(
        columns=["value"],
        data=[[1]],
        output_columns=["value"],
        backend="ces",
    )
    et.bind_to_run(run, "eval", 7)

    with pytest.raises(OSError, match="disk full"):
        et.to_json(run)

    deliver_upload_eval_table.assert_not_called()
    assert os.listdir(pathlib.Path(run.sync_dir, "tmp", "eval-tables")) == []


def test_ces_eval_table_keeps_upload_error_if_removing_rows_file_fails(
    deliver_upload_eval_table,
    run,
    monkeypatch,
):
    monkeypatch.setattr(ces, "_ROWS_FILE_THRESHOLD_BYTES", 0)
    deliver_upload_eval_table.return_value.wait_or.return_value = _upload_error(
        bpb.ErrorInfo.UNKNOWN, "failed"
    )

    def remove_rows_file(request: etpb.UploadEvalTableRequest) -> Any:
        os.remove(request.table.wandb_rows_file_path)
        return DEFAULT

    deliver_upload_eval_table.side_effect = remove_rows_file
    et = wandb.EvalTable(
        columns=["value"],
        data=[[1]],
        output_columns=["value"],
        backend="ces",
    )
    et.bind_to_run(run, "eval", 7)

    with pytest.raises(Error, match="failed"):
        et.to_json(run)


def test_ces_eval_table_without_inputs_keys_rows_by_position(
    deliver_upload_eval_table,
    run,
):
    et = wandb.EvalTable(
        columns=["answer", "correct"],
        data=[["4", True], ["5", False]],
        score_columns=["correct"],
        backend="ces",
    )

    run.log({"eval": et})

    [request] = _sent(deliver_upload_eval_table)
    assert _rows(request) == [
        {
            "input": None,
            "output": {"answer": "4"},
            "scores": {"correct": True},
            "example_key": "1",
        },
        {
            "input": None,
            "output": {"answer": "5"},
            "scores": {"correct": False},
            "example_key": "2",
        },
    ]


def test_ces_eval_table_keys_rows_by_key_column(deliver_upload_eval_table, run):
    et = wandb.EvalTable(
        columns=["id", "question", "answer"],
        data=[["q1", "2+2", "4"], ["q2", "3+3", "6"], ["q2", "3+3", "5"]],
        input_columns=["question"],
        key_column="id",
        backend="ces",
    )

    run.log({"eval": et})

    [request] = _sent(deliver_upload_eval_table)
    assert _rows(request) == [
        {
            "input": {"question": "2+2"},
            "output": {"answer": "4"},
            "scores": {},
            "example_key": "q1",
        },
        {
            "input": {"question": "3+3"},
            "output": {"answer": "6"},
            "scores": {},
            "example_key": "q2",
        },
        {
            "input": {"question": "3+3"},
            "output": {"answer": "5"},
            "scores": {},
            "example_key": "q2",
        },
    ]


def test_ces_eval_table_keys_rows_by_integer_key_column(
    deliver_upload_eval_table,
    run,
):
    et = wandb.EvalTable(
        columns=["id", "answer"],
        data=[[7, "4"], [np.int64(8), "6"]],
        key_column="id",
        backend="ces",
    )

    run.log({"eval": et})

    [request] = _sent(deliver_upload_eval_table)
    assert [row.example_key for row in request.rows] == ["7", "8"]


@pytest.mark.parametrize(
    ("input_columns", "output_columns", "fields"),
    [
        ([], [], [("SOURCE_OUTPUT", "answer")]),
        (["id"], [], [("SOURCE_INPUT", "id"), ("SOURCE_OUTPUT", "answer")]),
        ([], ["answer", "id"], [("SOURCE_OUTPUT", "answer"), ("SOURCE_OUTPUT", "id")]),
    ],
)
def test_ces_eval_table_logs_key_column_only_in_listed_roles(
    deliver_upload_eval_table,
    run,
    input_columns,
    output_columns,
    fields,
):
    et = wandb.EvalTable(
        columns=["id", "answer"],
        data=[["q1", "4"]],
        input_columns=input_columns,
        output_columns=output_columns,
        key_column="id",
        backend="ces",
    )

    run.log({"eval": et})

    [request] = _sent(deliver_upload_eval_table)
    assert [
        (etpb.EvalTableField.Source.Name(f.source), f.name)
        for f in request.dataset_fields
    ] == fields
    assert request.rows[0].example_key == "q1"


def test_ces_eval_table_infers_key_column_as_a_column(deliver_upload_eval_table, run):
    et = wandb.EvalTable(
        data=[["2+2", "4", "q1"]],
        input_columns=["question"],
        output_columns=["answer"],
        key_column="id",
        backend="ces",
    )

    run.log({"eval": et})

    assert et.columns == ["question", "answer", "id"]
    [request] = _sent(deliver_upload_eval_table)
    assert _rows(request) == [
        {
            "input": {"question": "2+2"},
            "output": {"answer": "4"},
            "scores": {},
            "example_key": "q1",
        },
    ]


@pytest.mark.parametrize(
    ("key", "message"),
    [
        (1.0, "strings or integers, but row 1 has a float"),
        (True, "strings or integers, but row 1 has a bool"),
        (None, "strings or integers, but row 1 has a NoneType"),
        ("", "empty string in row 1"),
        ("k" * 2049, "at most 2048 characters, but row 1 has 2049"),
    ],
)
def test_ces_eval_table_rejects_invalid_keys_before_network(
    deliver_upload_eval_table,
    run,
    key,
    message,
):
    et = wandb.EvalTable(
        columns=["id", "answer"],
        data=[[key, "4"]],
        key_column="id",
        backend="ces",
    )

    with pytest.raises(UsageError, match=message):
        run.log({"eval": et})

    deliver_upload_eval_table.assert_not_called()


@pytest.mark.parametrize(
    ("columns", "data", "score_columns", "message"),
    [
        (
            ["answer", "correct"],
            [["4", True]],
            ["correct"],
            "key column 'id' does not exist",
        ),
        (
            ["id", "answer"],
            [["q1", True]],
            ["id"],
            "key column 'id' cannot be a score column",
        ),
        (["id"], [["q1"]], [], "key column 'id' is its only column"),
    ],
)
def test_ces_eval_table_rejects_invalid_key_columns_before_network(
    deliver_upload_eval_table,
    run,
    columns,
    data,
    score_columns,
    message,
):
    et = wandb.EvalTable(
        columns=columns,
        data=data,
        score_columns=score_columns,
        key_column="id",
        backend="ces",
    )

    with pytest.raises(UsageError, match=message):
        run.log({"eval": et})

    deliver_upload_eval_table.assert_not_called()


def test_ces_eval_table_stubs_media_until_native_support_exists(
    deliver_upload_eval_table,
    mock_wandb_log,
    run,
):
    histogram = wandb.Histogram([1, 2, 3])
    table = wandb.EvalTable(
        columns=["histogram"],
        data=[[histogram]],
        backend="ces",
    )

    run.log({"media_eval": table})

    [request] = _sent(deliver_upload_eval_table)
    rows = _rows(request)
    assert rows[0]["output"]["histogram"] == "[wandb.Histogram not yet supported]"
    mock_wandb_log.assert_warned("wandb.Histogram values are not yet supported")


@pytest.mark.parametrize("unsupported_media_mode", ["stub", "raise"])
def test_ces_eval_table_writes_supported_media(
    monkeypatch,
    deliver_upload_eval_table,
    run,
    unsupported_media_mode,
):
    from PIL import Image as PILImage

    recorder = MagicMock()
    monkeypatch.setattr(ces, "get_telemetry_recorder", lambda: recorder)
    image = wandb.Image(PILImage.new("RGB", (2, 2), color="red"))
    et = wandb.EvalTable(
        columns=["image"],
        data=[[image]],
        backend="ces",
        unsupported_media_mode=unsupported_media_mode,
    )

    run.log({"media_eval": et})

    [request] = _sent(deliver_upload_eval_table)
    rows = _rows(request)
    image_value = rows[0]["output"]["image"]
    assert image_value["_type"] == "image-file"
    assert image_value["path"].startswith("media/eval_tables/images/")
    assert request.dataset_fields[0].wandb_media_type == "image-file"
    assert [call.args[0] for call in recorder.increment_counter.call_args_list] == [
        "eval_table_ces_media_write"
    ]
    recorder.log.assert_not_called()


def test_ces_writer_validates_cells_during_construction():
    nested_table = wandb.Table(columns=["value"], data=[[1]])

    with pytest.raises(TypeError, match="does not support nested Tables"):
        wandb.EvalTable(
            columns=["table"],
            data=[[nested_table]],
            backend="ces",
        )


def test_ces_eval_table_rejects_total_row_count_before_upload(
    deliver_upload_eval_table,
    run,
    monkeypatch,
):
    monkeypatch.setattr(ces, "_MAX_ROWS_PER_TABLE", 2)
    et = wandb.EvalTable(
        columns=["value"],
        data=[[1], [2], [3]],
        output_columns=["value"],
        backend="ces",
    )

    with pytest.raises(UsageError, match="at most 2 rows per table"):
        run.log({"eval": et})

    deliver_upload_eval_table.assert_not_called()


def test_ces_eval_table_sends_values_as_typed_cells(
    deliver_upload_eval_table,
    run,
):
    et = wandb.EvalTable(
        columns=["prompt", "passed", "count", "ratio", "note", "grade"],
        data=[["a", True, 3, 0.5, None, 1], ["b", False, 4, 1.5, "x", 2.5]],
        input_columns=["prompt"],
        output_columns=["passed", "count", "ratio", "note"],
        score_columns=["grade"],
        backend="ces",
    )

    run.log({"typed_eval": et})

    [request] = _sent(deliver_upload_eval_table)
    assert [
        (
            [value.WhichOneof("value") for value in row.input.values],
            [value.WhichOneof("value") for value in row.output.values],
            [value.WhichOneof("value") for value in row.scores],
        )
        for row in request.rows
    ] == [
        (
            ["string_value"],
            ["bool_value", "int_value", "number_value", None],
            # The grade column widens to number but keeps its integer.
            ["int_value"],
        ),
        (
            ["string_value"],
            ["bool_value", "int_value", "number_value", "string_value"],
            ["number_value"],
        ),
    ]
    assert _rows(request) == [
        {
            "input": {"prompt": "a"},
            "output": {"passed": True, "count": 3, "ratio": 0.5, "note": None},
            "scores": {"grade": 1},
        },
        {
            "input": {"prompt": "b"},
            "output": {"passed": False, "count": 4, "ratio": 1.5, "note": "x"},
            "scores": {"grade": 2.5},
        },
    ]


def test_ces_eval_table_rejects_integers_outside_int64(
    deliver_upload_eval_table,
    run,
):
    et = wandb.EvalTable(
        columns=["count"],
        data=[[2**63]],
        output_columns=["count"],
        backend="ces",
    )

    with pytest.raises(UsageError, match="outside the 64-bit range"):
        run.log({"eval": et})

    deliver_upload_eval_table.assert_not_called()
    assert run._telemetry_obj.feature.eval_table is False
    assert run._telemetry_obj.feature.eval_table_ces is False
    assert run._telemetry_obj.feature.eval_table_weave is False


def test_ces_eval_table_infers_python_and_numpy_integers(
    deliver_upload_eval_table,
    run,
):
    et = wandb.EvalTable(
        columns=["python_int", "numpy_int", "numeric"],
        data=[[1, np.int64(2), np.int64(3)], [4, np.int32(5), np.float64(6.5)]],
        output_columns=["python_int", "numpy_int", "numeric"],
        backend="ces",
    )

    run.log({"typed_eval": et})

    [request] = _sent(deliver_upload_eval_table)
    assert list(request.dataset_fields) == [
        etpb.EvalTableField(
            source=etpb.EvalTableField.SOURCE_OUTPUT,
            name="python_int",
            value_type=etpb.EVAL_TABLE_VALUE_TYPE_INTEGER,
        ),
        etpb.EvalTableField(
            source=etpb.EvalTableField.SOURCE_OUTPUT,
            name="numpy_int",
            value_type=etpb.EVAL_TABLE_VALUE_TYPE_INTEGER,
        ),
        etpb.EvalTableField(
            source=etpb.EvalTableField.SOURCE_OUTPUT,
            name="numeric",
            value_type=etpb.EVAL_TABLE_VALUE_TYPE_NUMBER,
        ),
    ]


def test_ces_eval_table_classifies_integer_valued_floats_as_numbers(
    deliver_upload_eval_table,
    run,
):
    et = wandb.EvalTable(
        columns=["value"],
        data=[[1.0], [2.0], [3.0]],
        output_columns=["value"],
        backend="ces",
    )

    run.log({"typed_eval": et})

    [request] = _sent(deliver_upload_eval_table)
    assert list(request.dataset_fields) == [
        etpb.EvalTableField(
            source=etpb.EvalTableField.SOURCE_OUTPUT,
            name="value",
            value_type=etpb.EVAL_TABLE_VALUE_TYPE_NUMBER,
        ),
    ]


def test_ces_eval_table_serializes_nan_as_typed_null(deliver_upload_eval_table, run):
    et = wandb.EvalTable(
        columns=["value"],
        data=[[float("nan")]],
        output_columns=["value"],
        backend="ces",
    )

    run.log({"nan_eval": et})

    [request] = _sent(deliver_upload_eval_table)
    assert list(request.dataset_fields) == [
        etpb.EvalTableField(
            source=etpb.EvalTableField.SOURCE_OUTPUT,
            name="value",
            value_type=etpb.EVAL_TABLE_VALUE_TYPE_NUMBER,
        ),
    ]
    assert _rows(request)[0]["output"] == {"value": None}


@pytest.mark.parametrize(
    ("data", "message"),
    [
        ([[None], [None]], "all-null"),
        ([[float("inf")]], "non-finite"),
        ([[{"nested": True}]], "only primitive values"),
    ],
)
def test_ces_eval_table_rejects_invalid_columns_before_upload(
    deliver_upload_eval_table,
    run,
    data,
    message,
):
    et = wandb.EvalTable(
        columns=["value"],
        data=data,
        backend="ces",
    )
    with pytest.raises(UsageError, match=message):
        run.log({"invalid_eval": et})

    deliver_upload_eval_table.assert_not_called()


def test_ces_eval_table_rejects_mixed_column_types_on_construction():
    with pytest.raises(TypeError, match="incompatible types"):
        wandb.EvalTable(
            columns=["value"],
            data=[["x"], [1]],
            backend="ces",
        )


def _image_and_audio_values(tmp_path):
    from PIL import Image as PILImage

    image = wandb.Image(PILImage.new("RGB", (2, 2), color="red"))
    audio_path = tmp_path / "sound.wav"
    audio_path.write_bytes(b"audio")
    return [[image], [wandb.Audio(str(audio_path))]]


@pytest.mark.parametrize(
    ("make_data", "message"),
    [
        (lambda tmp_path: [[True], [1]], "mixes 'boolean' and 'integer'"),
        (_image_and_audio_values, "mixes 'image-file' and 'audio-file'"),
    ],
)
def test_ces_eval_table_rejects_mixed_types_with_permissive_dtype_before_upload(
    deliver_upload_eval_table,
    run,
    tmp_path,
    make_data,
    message,
):
    et = wandb.EvalTable(
        columns=["value"],
        data=make_data(tmp_path),
        dtype=AnyType,
        backend="ces",
    )

    with pytest.raises(UsageError, match=message):
        run.log({"mixed_eval": et})

    deliver_upload_eval_table.assert_not_called()


@pytest.mark.parametrize(
    (
        "key",
        "columns",
        "input_columns",
        "output_columns",
        "score_columns",
        "message",
    ),
    [
        ("eval", ["x" * 513], ["x" * 513], None, None, "input column names"),
        ("eval", ["x" * 513], None, ["x" * 513], None, "output column names"),
        ("eval", ["x" * 257], None, None, ["x" * 257], "score column names"),
        ("x" * 257, ["value"], None, None, None, "EvalTable names"),
    ],
)
def test_ces_eval_table_rejects_invalid_name_lengths_before_upload(
    deliver_upload_eval_table,
    run,
    key,
    columns,
    input_columns,
    output_columns,
    score_columns,
    message,
):
    et = wandb.EvalTable(
        columns=columns,
        data=[[1]],
        input_columns=input_columns,
        output_columns=output_columns,
        score_columns=score_columns,
        backend="ces",
    )

    with pytest.raises(UsageError, match=message):
        run.log({key: et})

    deliver_upload_eval_table.assert_not_called()


def test_ces_eval_table_describes_field_limit_as_input_and_output_columns(
    monkeypatch,
    deliver_upload_eval_table,
    run,
):
    monkeypatch.setattr(ces, "_MAX_DATASET_FIELDS", 1)
    et = wandb.EvalTable(
        columns=["prompt", "answer"],
        data=[["question", "response"]],
        input_columns=["prompt"],
        output_columns=["answer"],
        backend="ces",
    )

    with pytest.raises(
        UsageError,
        match="at most 1 input and output columns combined",
    ):
        run.log({"invalid_eval": et})

    deliver_upload_eval_table.assert_not_called()


def test_ces_error_uses_original_integer_column(deliver_upload_eval_table, run):
    et = wandb.EvalTable(
        columns=[3],
        data=[[float("inf")]],
        backend="ces",
    )

    with pytest.raises(UsageError, match="column 3") as exc_info:
        run.log({"invalid_eval": et})

    assert "column '3'" not in str(exc_info.value)
    deliver_upload_eval_table.assert_not_called()


def test_ces_eval_table_upload_error_allows_retry(
    deliver_upload_eval_table,
    run,
):
    wait_or = deliver_upload_eval_table.return_value.wait_or
    wait_or.side_effect = [
        etpb.UploadEvalTableResponse(
            error=bpb.ErrorInfo(code=bpb.ErrorInfo.USAGE, message="failed")
        ),
        wait_or.return_value,
    ]
    et = wandb.EvalTable(
        columns=["value"],
        data=[[1]],
        output_columns=["value"],
        backend="ces",
    )

    with pytest.raises(UsageError, match="^failed$"):
        run.log({"eval": et})
    run.log({"eval": et})

    assert et.to_json(run)["evaluation_version_id"] == "evaluation-version-1"


def test_ces_eval_table_rejects_mixed_type_mode():
    with pytest.raises(UsageError, match="allow_mixed_types=False"):
        wandb.EvalTable(
            columns=["value"],
            data=[[1]],
            allow_mixed_types=True,
            backend="ces",
        )
