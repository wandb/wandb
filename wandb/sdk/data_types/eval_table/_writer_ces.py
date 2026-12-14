from __future__ import annotations

import contextlib
import gzip
import itertools
import logging
import math
import os
import pathlib
import tempfile
from collections.abc import Iterable, Iterator, Mapping, Sequence
from dataclasses import dataclass
from typing import IO, TYPE_CHECKING, Any

import wandb
from wandb.analytics import get_telemetry_recorder
from wandb.analytics.opentelemetry.opentelemetry_proxy import LowCardinalityAttributes
from wandb.errors import UsageError
from wandb.proto import wandb_eval_table_pb2 as etpb
from wandb.sdk.data_types.base_types.media import Media
from wandb.sdk.data_types.base_types.wb_value import WBValue
from wandb.sdk.data_types.eval_table import _media_ces
from wandb.sdk.data_types.eval_table._writer import WriteResult, WriteRow
from wandb.sdk.data_types.table import Table
from wandb.sdk.lib.paths import LogicalPath

if TYPE_CHECKING:
    from wandb.sdk.data_types.table import ColumnKey, LogMode
    from wandb.sdk.wandb_run import Run as LocalRun


_logger = logging.getLogger(__name__)

# Tables with more serialized row bytes than this send their rows to
# wandb-core in a file. wandb-core streams the file, but holds inline rows in
# memory several times over until the upload ends.
_ROWS_FILE_THRESHOLD_BYTES = 64 << 20  # 64 MiB

# Each byte of a varint holds 7 bits of the value, low bits first, and sets
# its high bit if more bytes follow.
_VARINT_PAYLOAD_BITS = 7
_VARINT_PAYLOAD_MASK = 0x7F
_VARINT_CONTINUATION_BIT = 0x80

# Evaluations request-schema limits.
_MAX_DATASET_FIELDS = 10_000
_MAX_DATASET_FIELD_NAME_LENGTH = 512
_MAX_EVAL_TABLE_NAME_LENGTH = 256
# Fails fast on runaway tables.
_MAX_ROWS_PER_TABLE = 100_000
_MAX_SCORERS = 256
_MAX_SCORER_NAME_LENGTH = 256
# EvalTableValue.int_value is an int64.
_MIN_INT64 = -(2**63)
_MAX_INT64 = 2**63 - 1

_ValueType = etpb.EvalTableValueType.ValueType
_FieldSource = etpb.EvalTableField.Source.ValueType


def _type_name(value_type: _ValueType) -> str:
    """Return a value type's name for messages, like "number"."""
    name = etpb.EvalTableValueType.Name(value_type)
    return name.removeprefix("EVAL_TABLE_VALUE_TYPE_").lower()


def _source_name(source: _FieldSource) -> str:
    """Return a field source's name for messages, like "input"."""
    name = etpb.EvalTableField.Source.Name(source)
    return name.removeprefix("SOURCE_").lower()


@dataclass(frozen=True)
class _CESFieldType:
    """Track a column's value schema and build its CES field declaration."""

    value_type: _ValueType
    media_type: _media_ces.MediaType | None = None

    def declaration(self, source: _FieldSource, name: str) -> etpb.EvalTableField:
        """Build the CES field declaration for this observed column type."""
        result = etpb.EvalTableField(
            source=source,
            name=name,
            value_type=self.value_type,
        )
        if self.media_type is not None:
            result.wandb_media_type = self.media_type
        return result


@dataclass(frozen=True)
class _BoundRun:
    run: LocalRun
    eval_table_key: str


def _example_key(
    key_column_value: str | None,
    *,
    has_inputs: bool,
    row_number: int,
) -> str:
    """Return a row's CES example key, or "" for CES to derive it.

    A row from a table with a key column uses its value. Otherwise, CES derives
    the example key of a row with inputs from a hash of its whole input, so
    comparisons match rows with equal inputs. A row without inputs is keyed by
    its 1-indexed position.
    """
    if key_column_value is not None:
        return key_column_value
    if has_inputs:
        return ""
    return str(row_number)


def _number_cell(value: float, column: ColumnKey) -> etpb.EvalTableValue:
    """Return a float's typed cell, null for NaN."""
    if math.isnan(value):
        # JSON has no NaN literal; send null while retaining numeric schema.
        return etpb.EvalTableValue()
    if not math.isfinite(value):
        raise UsageError(
            f"CES EvalTable column {column!r} contains a non-finite number."
        )
    return etpb.EvalTableValue(number_value=value)


def _serialized_rows_if_large(
    rows: Iterable[etpb.EvalTableRow],
) -> Iterator[bytes] | None:
    """Return rows' serialized messages if they total over the rows file threshold.

    Returns None for smaller tables, whose rows stay inline. Each row is
    serialized once, and checking the size holds at most the threshold's worth
    of messages.
    """
    rows_iter = iter(rows)
    messages: list[bytes] = []
    total_bytes = 0
    for row in rows_iter:
        message = row.SerializeToString()
        messages.append(message)
        total_bytes += len(message)
        if total_bytes > _ROWS_FILE_THRESHOLD_BYTES:
            return itertools.chain(
                messages,
                (row.SerializeToString() for row in rows_iter),
            )
    return None


@contextlib.contextmanager
def _move_large_rows_to_wandb_rows_file(
    table_data: etpb.EvalTableData,
    run: LocalRun,
) -> Iterator[None]:
    """Move a large table's `rows` to a file at its `wandb_rows_file_path`.

    The W&B rows file is in the run's `tmp` directory and is deleted when the
    context exits. That is safe because wandb-core finishes reading it before
    it responds.
    """
    messages = _serialized_rows_if_large(table_data.rows)
    if messages is None:
        yield
        return

    staging_dir = pathlib.Path(run.sync_dir, "tmp", "eval-tables")
    staging_dir.mkdir(parents=True, exist_ok=True)
    file = tempfile.NamedTemporaryFile(
        dir=staging_dir,
        suffix=".rows.pb.gz",
        delete=False,
    )
    try:
        with file:
            _write_wandb_rows_file(file, messages)
        del table_data.rows[:]
        table_data.wandb_rows_file_path = file.name
        yield
    finally:
        # A failure to remove the file, such as on Windows if wandb-core
        # still has it open after an interrupt, is logged rather than raised,
        # so that it can't replace the upload's result or error. The file then
        # stays in the run's `tmp` directory.
        try:
            os.remove(file.name)
        except OSError as e:
            _logger.warning("Failed to remove W&B rows file %s: %s", file.name, e)


def _write_wandb_rows_file(file: IO[bytes], messages: Iterable[bytes]) -> None:
    """Write serialized rows gzipped, each preceded by its size as a varint.

    This is protobuf's length-delimited encoding.
    """
    # The file is local and deleted after the upload, so favor speed.
    with gzip.open(file, mode="wb", compresslevel=1) as rows_file:
        for message in messages:
            rows_file.write(_encode_varint(len(message)))
            rows_file.write(message)


def _encode_varint(value: int) -> bytes:
    """Encode a non-negative integer as a protobuf varint."""
    # Python protobuf has no public writer for length-delimited messages.
    encoded = bytearray()
    while value > _VARINT_PAYLOAD_MASK:
        encoded.append((value & _VARINT_PAYLOAD_MASK) | _VARINT_CONTINUATION_BIT)
        value >>= _VARINT_PAYLOAD_BITS
    encoded.append(value)
    return bytes(encoded)


class CESWriter:
    """Write an immutable EvalTable through the Evaluations service."""

    def __init__(
        self,
        *,
        unsupported_media_mode: str = "stub",
    ) -> None:
        self._unsupported_media_mode = unsupported_media_mode
        self._bound: _BoundRun | None = None

    def validate_cell_value(self, value: Any, column: ColumnKey) -> None:
        """Validate W&B values before the table is bound or written."""
        if _media_ces.media_type(value) is not None:
            return
        if isinstance(value, WBValue):
            self._validate_wandb_value(value, column)

    def bind_to_run(self, run: LocalRun, key: str) -> None:
        """Bind the run and the history key the table is logged at."""
        # An offline run's entity is resolved by `wandb sync`.
        if not run.offline and (not run.entity or not run.project):
            raise UsageError("CES EvalTable logging requires a W&B entity and project.")
        self._bound = _BoundRun(run=run, eval_table_key=key)

    def write(
        self,
        *,
        name: str,
        rows: Sequence[WriteRow],
        ncols: int,
        log_mode: LogMode,
    ) -> WriteResult:
        """Prepare and persist the CES resources, then return their history value."""
        bound_run = self._require_bound()

        request = self._build_upload_request(
            name=name,
            rows=rows,
            bound_run=bound_run,
        )
        self._record_media_telemetry(request)

        with _move_large_rows_to_wandb_rows_file(request.table, bound_run.run):
            response = bound_run.run._upload_eval_table(request)

        _logger.debug(
            "CES EvalTable recorded evaluation_version_id=%s",
            response.evaluation_version_id,
        )

        history_value: dict[str, Any] = {
            # Frontend dispatches on `_type` and validates the schema version.
            "_type": "eval-table-ces",
            "schema_version": 1,
            "ncols": ncols,
            "nrows": len(rows),
            "log_mode": log_mode,
            "evaluation_version_id": response.evaluation_version_id,
        }
        # Offline runs don't have a dataset ID until `wandb sync`.
        if response.dataset_id:
            history_value["dataset_id"] = response.dataset_id

        return WriteResult(
            history_value=history_value,
            logged_id=response.evaluation_version_id,
        )

    def _require_bound(self) -> _BoundRun:
        if self._bound is None:
            raise UsageError("EvalTable must be logged with run.log().")
        return self._bound

    def _build_upload_request(
        self,
        *,
        name: str,
        rows: Sequence[WriteRow],
        bound_run: _BoundRun,
    ) -> etpb.UploadEvalTableRequest:
        """Validate and encode rows, and infer the column schemas."""
        self._validate_name(
            "EvalTable",
            name,
            max_length=_MAX_EVAL_TABLE_NAME_LENGTH,
        )
        if not rows:
            raise UsageError("CES EvalTable logging requires at least one row.")
        if len(rows) > _MAX_ROWS_PER_TABLE:
            raise UsageError(
                "CES EvalTable logging currently supports at most "
                f"{_MAX_ROWS_PER_TABLE} rows per table."
            )

        dataset_field_types: dict[tuple[_FieldSource, str], _CESFieldType] = {}
        dataset_field_order: dict[tuple[_FieldSource, str], None] = {}
        scorer_types: dict[str, _ValueType] = {}
        scorer_order: dict[str, None] = {}
        encoded_rows: list[etpb.EvalTableRow] = []
        # Deduplicated, as rows can share content-addressed media files.
        upload_media_paths: dict[LogicalPath, None] = {}
        class_label_accumulator = _media_ces.ClassLabelAccumulator()

        for row_number, row in enumerate(rows, start=1):
            inputs = self._normalize_row_input_or_output_values(
                row.inputs,
                source=etpb.EvalTableField.SOURCE_INPUT,
                types=dataset_field_types,
                order=dataset_field_order,
                bound_run=bound_run,
                upload_media_paths=upload_media_paths,
                class_label_accumulator=class_label_accumulator,
            )
            output = None
            if row.output is not None:
                output = self._normalize_row_input_or_output_values(
                    row.output,
                    source=etpb.EvalTableField.SOURCE_OUTPUT,
                    types=dataset_field_types,
                    order=dataset_field_order,
                    bound_run=bound_run,
                    upload_media_paths=upload_media_paths,
                    class_label_accumulator=class_label_accumulator,
                )
            scores = self._normalize_row_score_values(
                row.scores,
                types=scorer_types,
                order=scorer_order,
            )
            encoded_rows.append(
                etpb.EvalTableRow(
                    input=etpb.EvalTableRowValues(values=inputs) if inputs else None,
                    output=(
                        None
                        if output is None
                        else etpb.EvalTableRowValues(values=output)
                    ),
                    scores=scores,
                    example_key=_example_key(
                        row.example_key,
                        has_inputs=bool(inputs),
                        row_number=row_number,
                    ),
                )
            )

        missing_fields = [
            column_name
            for source, column_name in dataset_field_order
            if (source, column_name) not in dataset_field_types
        ]
        missing_scorers = [
            column_name
            for column_name in scorer_order
            if column_name not in scorer_types
        ]
        if missing_fields or missing_scorers:
            missing = sorted({*missing_fields, *missing_scorers})
            raise UsageError(
                "Cannot infer primitive types for all-null EvalTable column(s): "
                f"{missing}."
            )

        if len(dataset_field_order) > _MAX_DATASET_FIELDS:
            raise UsageError(
                "CES EvalTable logging supports at most "
                f"{_MAX_DATASET_FIELDS} input and output columns combined."
            )
        if len(scorer_order) > _MAX_SCORERS:
            raise UsageError(
                f"CES EvalTable logging supports at most {_MAX_SCORERS} score columns."
            )

        dataset_fields = [
            dataset_field_types[(source, column_name)].declaration(source, column_name)
            for source, column_name in dataset_field_order
        ]
        scorers = [
            etpb.EvalTableScorer(
                name=column_name,
                value_type=scorer_types[column_name],
            )
            for column_name in scorer_order
        ]
        class_label_accumulator.flush(bound_run.run)
        return etpb.UploadEvalTableRequest(
            table=etpb.EvalTableData(
                name=name,
                dataset_fields=dataset_fields,
                scorers=scorers,
                rows=encoded_rows,
                upload_media_paths=upload_media_paths,
            )
        )

    def _normalize_row_input_or_output_values(
        self,
        values: Mapping[ColumnKey, Any],
        *,
        source: _FieldSource,
        types: dict[tuple[_FieldSource, str], _CESFieldType],
        order: dict[tuple[_FieldSource, str], None],
        bound_run: _BoundRun,
        upload_media_paths: dict[LogicalPath, None],
        class_label_accumulator: _media_ces.ClassLabelAccumulator,
    ) -> list[etpb.EvalTableValue]:
        """Encode one input/output mapping and accumulate its inferred types."""
        normalized_values: list[etpb.EvalTableValue] = []
        for column, value in values.items():
            name = str(column)
            key = (source, name)
            if key not in order:
                self._validate_name(
                    f"{_source_name(source)} column",
                    name,
                    max_length=_MAX_DATASET_FIELD_NAME_LENGTH,
                )
                order[key] = None
            media_type = _media_ces.media_type(value)
            if media_type is not None:
                normalized = self._normalize_media(
                    value,
                    bound_run,
                    source=source,
                    column_name=name,
                    upload_media_paths=upload_media_paths,
                    class_label_accumulator=class_label_accumulator,
                )
                value_type = _CESFieldType(
                    value_type=etpb.EVAL_TABLE_VALUE_TYPE_JSON,
                    media_type=media_type,
                )
            else:
                normalized, primitive_type = self._normalize_primitive(value, column)
                value_type = (
                    _CESFieldType(primitive_type)
                    if primitive_type is not None
                    else None
                )
            if value_type is not None:
                types[key] = self._merge_field_type(column, types.get(key), value_type)
            normalized_values.append(normalized)
        return normalized_values

    def _normalize_row_score_values(
        self,
        values: Mapping[ColumnKey, Any],
        *,
        types: dict[str, _ValueType],
        order: dict[str, None],
    ) -> list[etpb.EvalTableValue]:
        """Encode one score mapping and accumulate its inferred types."""
        normalized_values: list[etpb.EvalTableValue] = []
        for column, value in values.items():
            name = str(column)
            if name not in order:
                self._validate_name(
                    "score column",
                    name,
                    max_length=_MAX_SCORER_NAME_LENGTH,
                )
                order[name] = None
            if _media_ces.media_type(value) is not None:
                raise UsageError(
                    f"EvalTable score column {column!r} contains unsupported value "
                    f"type {type(value).__name__!r}; only primitive values are supported."
                )
            normalized, value_type = self._normalize_primitive(value, column)
            if value_type is not None:
                types[name] = self._merge_type(column, types.get(name), value_type)
            normalized_values.append(normalized)
        return normalized_values

    def _normalize_media(
        self,
        value: Media,
        bound_run: _BoundRun,
        *,
        source: _FieldSource,
        column_name: str,
        upload_media_paths: dict[LogicalPath, None],
        class_label_accumulator: _media_ces.ClassLabelAccumulator,
    ) -> etpb.EvalTableValue:
        """Return the media's cell.

        Adds the run files that the media references to `upload_media_paths`.
        """
        try:
            media_cell = _media_ces.prepare_media(
                value,
                bound_run.run,
                _media_ces.EvalTableMediaField(
                    eval_table_key=bound_run.eval_table_key,
                    source=(
                        "inputs"
                        if source == etpb.EvalTableField.SOURCE_INPUT
                        else "outputs"
                    ),
                    column_name=column_name,
                ),
                class_label_accumulator=class_label_accumulator,
            )
        except _media_ces.UnsupportedMediaVariantError as error:
            if self._unsupported_media_mode == "raise":
                raise
            wandb.termwarn(error.stub_warning, repeat=False)
            return etpb.EvalTableValue()
        upload_media_paths.update(dict.fromkeys(media_cell.run_files))
        return etpb.EvalTableValue(wandb_media_json=media_cell.media_json)

    def _normalize_primitive(
        self,
        value: Any,
        column: ColumnKey,
    ) -> tuple[etpb.EvalTableValue, _ValueType | None]:
        """Return a value's typed cell and its observed CES primitive type."""
        if isinstance(value, WBValue):
            value = self._normalize_wandb_value(value, column)

        np = wandb.util.np
        if np is not None and isinstance(value, np.generic):
            # float() also converts np.longdouble, overflowing to inf if needed.
            value = float(value) if isinstance(value, np.floating) else value.item()

        if value is None:
            return etpb.EvalTableValue(), None
        if isinstance(value, bool):
            return (
                etpb.EvalTableValue(bool_value=value),
                etpb.EVAL_TABLE_VALUE_TYPE_BOOLEAN,
            )
        if isinstance(value, int):
            if not _MIN_INT64 <= value <= _MAX_INT64:
                raise UsageError(
                    f"CES EvalTable column {column!r} contains an integer outside "
                    "the 64-bit range."
                )
            return (
                etpb.EvalTableValue(int_value=value),
                etpb.EVAL_TABLE_VALUE_TYPE_INTEGER,
            )
        if isinstance(value, float):
            return _number_cell(value, column), etpb.EVAL_TABLE_VALUE_TYPE_NUMBER
        if isinstance(value, str):
            return (
                etpb.EvalTableValue(string_value=value),
                etpb.EVAL_TABLE_VALUE_TYPE_STRING,
            )

        raise UsageError(
            f"CES EvalTable column {column!r} contains unsupported value "
            f"type {type(value).__name__!r}; only primitive values are supported."
        )

    def _validate_name(self, kind: str, name: str, *, max_length: int) -> None:
        if not name or len(name) > max_length:
            raise UsageError(
                f"CES {kind} names must contain between 1 and {max_length} "
                f"characters; got {name!r}."
            )

    def _validate_wandb_value(self, value: WBValue, column: ColumnKey) -> None:
        if isinstance(value, Table):
            raise TypeError(
                f"Column {column!r} contains a {type(value).__name__}; "
                "CES EvalTable logging does not support nested Tables."
            )
        if self._unsupported_media_mode == "raise":
            value_kind = "media" if isinstance(value, Media) else "value"
            raise TypeError(
                f"Column {column!r} contains unsupported wandb {value_kind} type "
                f"{type(value).__name__!r}. CES EvalTable logging does not support "
                "wandb media/value types yet. Pass unsupported_media_mode='stub' "
                "to log a placeholder string instead."
            )

    def _normalize_wandb_value(self, value: WBValue, column: ColumnKey) -> str:
        """Validate or replace an unsupported W&B value with a placeholder."""
        # Keep media adaptation behind one hook so CES-native media can replace
        # the unsupported fallback as its schemas and upload paths are added.
        self._validate_wandb_value(value, column)
        wandb.termwarn(
            f"wandb.{type(value).__name__} values are not yet supported by CES "
            "EvalTable logging. They will be logged as placeholder strings.",
            repeat=False,
        )
        return f"[wandb.{type(value).__name__} not yet supported]"

    def _merge_type(
        self,
        column: ColumnKey,
        existing: _ValueType | None,
        observed: _ValueType,
    ) -> _ValueType:
        """Merge observed types, widening integer and number columns to number."""
        if existing is None or existing == observed:
            return observed
        if {existing, observed} == {
            etpb.EVAL_TABLE_VALUE_TYPE_INTEGER,
            etpb.EVAL_TABLE_VALUE_TYPE_NUMBER,
        }:
            return etpb.EVAL_TABLE_VALUE_TYPE_NUMBER
        # An explicit permissive dtype can bypass Table's usual type check.
        raise UsageError(
            f"CES EvalTable column {column!r} mixes {_type_name(existing)!r} and "
            f"{_type_name(observed)!r} values."
        )

    def _merge_field_type(
        self,
        column: ColumnKey,
        existing: _CESFieldType | None,
        observed: _CESFieldType,
    ) -> _CESFieldType:
        if existing is None or existing == observed:
            return observed
        if existing.media_type is None and observed.media_type is None:
            return _CESFieldType(
                self._merge_type(
                    column,
                    existing.value_type,
                    observed.value_type,
                )
            )
        existing_type = existing.media_type or _type_name(existing.value_type)
        observed_type = observed.media_type or _type_name(observed.value_type)
        raise UsageError(
            f"EvalTable column {column!r} mixes {existing_type!r} and "
            f"{observed_type!r} values."
        )

    def _record_media_telemetry(self, request: etpb.UploadEvalTableRequest) -> None:
        if not any(field.wandb_media_type for field in request.table.dataset_fields):
            return

        get_telemetry_recorder().increment_counter(
            "eval_table_ces_media_write",
            LowCardinalityAttributes(),
        )
