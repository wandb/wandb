from __future__ import annotations

import contextlib
import gzip
import logging
import math
import os
import pathlib
import tempfile
from collections.abc import Iterable, Iterator, Mapping, Sequence
from dataclasses import dataclass
from typing import IO, TYPE_CHECKING, Any, Literal

import wandb
from wandb.analytics import get_telemetry_recorder
from wandb.analytics.opentelemetry.opentelemetry_proxy import LowCardinalityAttributes
from wandb.errors import UsageError
from wandb.proto import wandb_eval_table_pb2 as pb
from wandb.sdk.data_types import _dtypes
from wandb.sdk.data_types.base_types.media import Media
from wandb.sdk.data_types.base_types.wb_value import WBValue
from wandb.sdk.data_types.eval_table import _media_ces
from wandb.sdk.data_types.eval_table._writer import WriteResult, WriteRow
from wandb.sdk.data_types.image import Image
from wandb.sdk.data_types.table import Table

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
_MAX_IMAGES_PER_CELL = 128
# Fails fast on runaway tables.
_MAX_ROWS_PER_TABLE = 10_000
_MAX_SCORERS = 256
_MAX_SCORER_NAME_LENGTH = 256
# EvalTableValue.int_value is an int64.
_MIN_INT64 = -(2**63)
_MAX_INT64 = 2**63 - 1

_ValueType = pb.EvalTableValueType.ValueType
_CESFieldSource = Literal["input", "output"]

_PROTO_FIELD_SOURCES: dict[_CESFieldSource, pb.EvalTableField.Source.ValueType] = {
    "input": pb.EvalTableField.SOURCE_INPUT,
    "output": pb.EvalTableField.SOURCE_OUTPUT,
}


def _type_name(value_type: _ValueType) -> str:
    """Return a value type's name for messages, like "number"."""
    name = pb.EvalTableValueType.Name(value_type)
    return name.removeprefix("EVAL_TABLE_VALUE_TYPE_").lower()


@dataclass(frozen=True)
class _CESFieldType:
    """Track a column's value schema and build its CES field declaration."""

    value_type: _ValueType
    media_type: _media_ces.MediaType | None = None

    def declaration(self, source: _CESFieldSource, name: str) -> pb.EvalTableField:
        """Build the CES field declaration for this observed column type."""
        result = pb.EvalTableField(
            source=_PROTO_FIELD_SOURCES[source],
            name=name,
            value_type=self.value_type,
        )
        if self.media_type is not None:
            result.wandb_media_type = self.media_type
        return result


_IMAGE_LIST_FIELD_TYPE = _CESFieldType(
    pb.EVAL_TABLE_VALUE_TYPE_JSON, _media_ces.IMAGE_LIST_TYPE
)


def _infer_image_list_fields(
    rows: Sequence[WriteRow],
    column_types: Mapping[ColumnKey, _dtypes.Type],
) -> dict[tuple[_CESFieldSource, str], _CESFieldType]:
    """Resolve image-list fields before encoding any empty or missing cells."""
    fields: dict[tuple[_CESFieldSource, str], _CESFieldType] = {}
    # EvalTable partitions every row using the same columns for each role.
    sources: tuple[tuple[_CESFieldSource, Mapping[ColumnKey, Any]], ...] = (
        ("input", rows[0].inputs),
        ("output", rows[0].output or {}),
    )
    for source, columns in sources:
        for column in columns:
            cells = (
                (row.inputs if source == "input" else row.output or {}).get(column)
                for row in rows
            )
            if _is_image_list_column(column_types.get(column), cells):
                fields[source, str(column)] = _IMAGE_LIST_FIELD_TYPE
    return fields


def _is_image_list_column(dtype: _dtypes.Type | None, cells: Iterable[object]) -> bool:
    candidates = (
        [
            member
            for member in dtype.params["allowed_types"]
            if not isinstance(member, _dtypes.NoneType)
        ]
        if isinstance(dtype, _dtypes.UnionType)
        else [dtype]
    )
    if len(candidates) == 1 and isinstance(
        candidate := candidates[0], _dtypes.ListType
    ):
        image_type = type(_dtypes.TypeRegistry.type_from_dtype(Image))
        if isinstance(candidate.params["element_type"], image_type):
            return True

    # Permissive dtypes and lists mutated after add_data can lack an image dtype.
    if dtype is None or any(
        isinstance(candidate, (_dtypes.AnyType, _dtypes.ListType))
        for candidate in candidates
    ):
        return any(isinstance(cell, list) and cell for cell in cells)
    return False


def _validate_image_list_items(values: list[Any], column: ColumnKey) -> None:
    if any(not isinstance(item, Image) for item in values):
        raise UsageError(
            f"CES EvalTable column {column!r} supports lists containing "
            "only wandb.Image values."
        )


@dataclass(frozen=True)
class _BoundRun:
    run: LocalRun
    eval_table_key: str


@dataclass(frozen=True)
class _CESWritePayloads:
    dataset_fields: list[pb.EvalTableField]
    scorers: list[pb.EvalTableScorer]
    rows: list[pb.EvalTableRow]
    upload_media_paths: list[str]
    media_cells_examined: int


def _encode_rows(
    rows: Sequence[WriteRow],
    *,
    dataset_fields: Sequence[pb.EvalTableField],
    scorers: Sequence[pb.EvalTableScorer],
) -> list[pb.EvalTableRow]:
    """Encode rows of typed cells, keyed by column name, in their columns' order.

    Rows from a table with a key column use its value as their example key.
    Otherwise, CES derives the example key of a row with inputs from a hash of
    its whole input, so comparisons match rows with equal inputs. Rows without
    inputs are keyed by position instead.
    """
    input_names = [
        field.name
        for field in dataset_fields
        if field.source == pb.EvalTableField.SOURCE_INPUT
    ]
    output_names = [
        field.name
        for field in dataset_fields
        if field.source == pb.EvalTableField.SOURCE_OUTPUT
    ]
    scorer_names = [scorer.name for scorer in scorers]
    return [
        pb.EvalTableRow(
            input=(
                pb.EvalTableRowValues(values=_ordered(row.inputs, input_names))
                if row.inputs
                else None
            ),
            output=(
                None
                if row.output is None
                else pb.EvalTableRowValues(values=_ordered(row.output, output_names))
            ),
            scores=_ordered(row.scores, scorer_names),
            example_key=(
                row.example_key
                if row.example_key is not None
                else ""
                if row.inputs
                else str(row_index + 1)
            ),
        )
        for row_index, row in enumerate(rows)
    ]


def _ordered(
    values: Mapping[ColumnKey, pb.EvalTableValue],
    names: Sequence[str],
) -> list[pb.EvalTableValue]:
    """Return a row's values for the named columns, null where missing."""
    return [values.get(name, pb.EvalTableValue()) for name in names]


@contextlib.contextmanager
def _set_rows_or_wandb_rows_file(
    table_data: pb.EvalTableData,
    rows: Sequence[pb.EvalTableRow],
    *,
    staging_dir: pathlib.Path,
) -> Iterator[None]:
    """Set the table data's `rows`, or its `wandb_rows_file_path` for large tables.

    The W&B rows file is in `staging_dir` and is deleted when the context exits.
    wandb-core only reads it, and responds after the upload finishes.
    """
    total_bytes = 0
    for row in rows:
        total_bytes += row.ByteSize()
        if total_bytes > _ROWS_FILE_THRESHOLD_BYTES:
            break
    else:
        table_data.rows.extend(rows)
        yield
        return

    staging_dir.mkdir(parents=True, exist_ok=True)
    file = tempfile.NamedTemporaryFile(
        dir=staging_dir,
        prefix="wandb-eval-table-",
        suffix=".rows.pb.gz",
        delete=False,
    )
    try:
        with file:
            _write_wandb_rows_file(file, rows)
        table_data.wandb_rows_file_path = file.name
        yield
    finally:
        # A failure to remove the file, such as while wandb-core still has
        # it open, is logged rather than raised, so that it can't replace
        # the upload's result or error.
        try:
            os.remove(file.name)
        except OSError as e:
            _logger.warning("Failed to remove W&B rows file %s: %s", file.name, e)


def _write_wandb_rows_file(file: IO[bytes], rows: Sequence[pb.EvalTableRow]) -> None:
    """Write rows gzipped, each preceded by its size as a varint.

    This is protobuf's length-delimited encoding.
    """
    with gzip.open(file, mode="wb", compresslevel=1) as rows_file:
        for row in rows:
            message = row.SerializeToString()
            rows_file.write(_encode_varint(len(message)))
            rows_file.write(message)


def _encode_varint(value: int) -> bytes:
    """Encode a non-negative integer as a protobuf varint."""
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
        match value:
            case list():
                _validate_image_list_items(value, column)
            case WBValue() if not _media_ces.is_supported_wandb_media(value):
                self._validate_wandb_value(value, column)

    def bind_to_run(self, run: LocalRun, key: str) -> None:
        """Bind the run and the history key the table is logged at."""
        if not run.entity or not run.project:
            raise UsageError("CES EvalTable logging requires a W&B entity and project.")
        self._bound = _BoundRun(run=run, eval_table_key=key)

    def write(
        self,
        *,
        name: str,
        rows: Sequence[WriteRow],
        column_types: Mapping[ColumnKey, _dtypes.Type],
        ncols: int,
        log_mode: LogMode,
    ) -> WriteResult:
        """Prepare and persist the CES resources, then return their history value."""
        bound_run = self._require_bound()

        write_payloads = self._build_write_payloads(
            name=name, rows=rows, column_types=column_types
        )
        self._record_media_telemetry(write_payloads.media_cells_examined)

        request = pb.UploadEvalTableRequest()
        request.table.name = name
        request.table.dataset_fields.extend(write_payloads.dataset_fields)
        request.table.scorers.extend(write_payloads.scorers)
        request.table.upload_media_paths.extend(write_payloads.upload_media_paths)
        staging_dir = pathlib.Path(bound_run.run.sync_dir) / "tmp" / "eval-tables"
        with _set_rows_or_wandb_rows_file(
            request.table, write_payloads.rows, staging_dir=staging_dir
        ):
            response = bound_run.run._upload_eval_table(request)

        _logger.debug(
            "CES EvalTable recorded evaluation_version_id=%s",
            response.evaluation_version_id,
        )

        return WriteResult(
            history_value={
                # Frontend dispatches on `_type` and validates the schema version.
                "_type": "eval-table-ces",
                "schema_version": 1,
                "ncols": ncols,
                "nrows": len(rows),
                "log_mode": log_mode,
                "evaluation_id": response.evaluation_id,
                "evaluation_version_id": response.evaluation_version_id,
                "dataset_id": response.dataset_id,
                "dataset_version_id": response.dataset_version_id,
            },
            logged_id=response.evaluation_version_id,
        )

    def _require_bound(self) -> _BoundRun:
        if self._bound is None:
            raise UsageError("EvalTable must be logged with run.log().")
        return self._bound

    def _build_write_payloads(
        self,
        *,
        name: str,
        rows: Sequence[WriteRow],
        column_types: Mapping[ColumnKey, _dtypes.Type],
    ) -> _CESWritePayloads:
        """Validate and normalize rows, infer schemas, and encode the rows."""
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

        bound_run = self._require_bound()
        dataset_field_types = _infer_image_list_fields(rows, column_types)
        dataset_field_order: dict[tuple[_CESFieldSource, str], None] = {}
        scorer_types: dict[str, _ValueType] = {}
        scorer_order: dict[str, None] = {}
        normalized_rows: list[WriteRow] = []
        media_cells_examined = 0
        # Deduplicated, as rows can share content-addressed media files.
        upload_media_paths: dict[str, None] = {}
        class_label_accumulator = _media_ces.ClassLabelAccumulator()

        for row in rows:
            inputs, input_media = self._normalize_row_input_or_output_values(
                row.inputs,
                source="input",
                types=dataset_field_types,
                order=dataset_field_order,
                bound_run=bound_run,
                upload_media_paths=upload_media_paths,
                class_label_accumulator=class_label_accumulator,
            )
            media_cells_examined += input_media
            output = None
            if row.output is not None:
                output, output_media = self._normalize_row_input_or_output_values(
                    row.output,
                    source="output",
                    types=dataset_field_types,
                    order=dataset_field_order,
                    bound_run=bound_run,
                    upload_media_paths=upload_media_paths,
                    class_label_accumulator=class_label_accumulator,
                )
                media_cells_examined += output_media
            scores = self._normalize_row_score_values(
                row.scores,
                types=scorer_types,
                order=scorer_order,
            )
            normalized_rows.append(
                WriteRow(
                    inputs=inputs,
                    output=output,
                    scores=scores,
                    example_key=row.example_key,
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
            pb.EvalTableScorer(
                name=column_name,
                value_type=scorer_types[column_name],
            )
            for column_name in scorer_order
        ]
        encoded_rows = _encode_rows(
            normalized_rows,
            dataset_fields=dataset_fields,
            scorers=scorers,
        )
        class_label_accumulator.flush(bound_run.run)
        return _CESWritePayloads(
            dataset_fields=dataset_fields,
            scorers=scorers,
            rows=encoded_rows,
            upload_media_paths=list(upload_media_paths),
            media_cells_examined=media_cells_examined,
        )

    def _normalize_row_input_or_output_values(
        self,
        values: Mapping[ColumnKey, Any],
        *,
        source: _CESFieldSource,
        types: dict[tuple[_CESFieldSource, str], _CESFieldType],
        order: dict[tuple[_CESFieldSource, str], None],
        bound_run: _BoundRun,
        upload_media_paths: dict[str, None],
        class_label_accumulator: _media_ces.ClassLabelAccumulator,
    ) -> tuple[dict[str, pb.EvalTableValue], int]:
        """Normalize one input/output mapping and accumulate its inferred types.

        Returns:
            The normalized values and the number of media cells among them.
        """
        normalized_values: dict[str, pb.EvalTableValue] = {}
        media_cells = 0
        for column, value in values.items():
            name = str(column)
            key = (source, name)
            existing = types.get(key)
            if key not in order:
                self._validate_name(
                    f"{source} column",
                    name,
                    max_length=_MAX_DATASET_FIELD_NAME_LENGTH,
                )
                order[key] = None

            normalized, value_type = self._normalize_dataset_cell(
                value,
                column,
                existing=existing,
                source=source,
                bound_run=bound_run,
                upload_media_paths=upload_media_paths,
                class_label_accumulator=class_label_accumulator,
            )
            if value_type is not None:
                types[key] = self._merge_field_type(column, existing, value_type)
                if value_type.media_type is not None:
                    media_cells += 1
            normalized_values[name] = normalized
        return normalized_values, media_cells

    def _normalize_dataset_cell(
        self,
        value: Any,
        column: ColumnKey,
        *,
        existing: _CESFieldType | None,
        source: _CESFieldSource,
        bound_run: _BoundRun,
        upload_media_paths: dict[str, None],
        class_label_accumulator: _media_ces.ClassLabelAccumulator,
    ) -> tuple[pb.EvalTableValue, _CESFieldType | None]:
        is_list = isinstance(value, list)
        if is_list:
            if not value and existing != _IMAGE_LIST_FIELD_TYPE:
                raise UsageError(
                    f"An empty list in CES EvalTable column {column!r} requires an "
                    "image-list column. If the column contains only empty lists or "
                    "missing values, set an explicit image-list dtype, such as "
                    "dtype=[[wandb.Image]] for a table with one column."
                )
            if len(value) > _MAX_IMAGES_PER_CELL:
                raise UsageError(
                    f"CES EvalTable column {column!r} supports at most "
                    f"{_MAX_IMAGES_PER_CELL} images per cell, got {len(value)}."
                )
            # Table retains the caller's list after add_data().
            _validate_image_list_items(value, column)

        if is_list or _media_ces.is_supported_wandb_media(value):
            return self._normalize_media(
                value,
                bound_run,
                source=source,
                column=column,
                upload_media_paths=upload_media_paths,
                class_label_accumulator=class_label_accumulator,
            )

        normalized, primitive_type = self._normalize_primitive(value, column)
        if primitive_type is None or (
            existing == _IMAGE_LIST_FIELD_TYPE
            and normalized.WhichOneof("value") is None
        ):
            return normalized, None
        return normalized, _CESFieldType(primitive_type)

    def _normalize_row_score_values(
        self,
        values: Mapping[ColumnKey, Any],
        *,
        types: dict[str, _ValueType],
        order: dict[str, None],
    ) -> dict[str, pb.EvalTableValue]:
        """Normalize one score mapping and accumulate its inferred types."""
        normalized_values: dict[str, pb.EvalTableValue] = {}
        for column, value in values.items():
            name = str(column)
            if name not in order:
                self._validate_name(
                    "score column",
                    name,
                    max_length=_MAX_SCORER_NAME_LENGTH,
                )
                order[name] = None
            if isinstance(value, (list, WBValue)):
                raise UsageError(
                    f"EvalTable score column {column!r} contains unsupported value "
                    f"type {type(value).__name__!r}; only primitive values are supported."
                )
            normalized, value_type = self._normalize_primitive(value, column)
            if value_type is not None:
                types[name] = self._merge_type(column, types.get(name), value_type)
            normalized_values[name] = normalized
        return normalized_values

    def _normalize_media(
        self,
        value: Media | list[Image],
        bound_run: _BoundRun,
        *,
        source: _CESFieldSource,
        column: ColumnKey,
        upload_media_paths: dict[str, None],
        class_label_accumulator: _media_ces.ClassLabelAccumulator,
    ) -> tuple[pb.EvalTableValue, _CESFieldType]:
        """Return the media's cell and its field type.

        Adds the run files that the media references to `upload_media_paths`.
        """
        try:
            media_cell = _media_ces.prepare_media(
                value,
                bound_run.run,
                _media_ces.EvalTableMediaField(
                    eval_table_key=bound_run.eval_table_key,
                    source="inputs" if source == "input" else "outputs",
                    column_name=str(column),
                ),
                class_label_accumulator=class_label_accumulator,
            )
        except _media_ces.UnsupportedMediaVariantError as error:
            if self._unsupported_media_mode == "raise":
                raise
            wandb.termwarn(error.stub_warning, repeat=False)
            return (
                pb.EvalTableValue(),
                _CESFieldType(
                    value_type=pb.EVAL_TABLE_VALUE_TYPE_JSON,
                    media_type=_media_ces.media_type(value),
                ),
            )
        upload_media_paths.update(dict.fromkeys(media_cell.run_files))
        field_type = _CESFieldType(
            value_type=pb.EVAL_TABLE_VALUE_TYPE_JSON,
            media_type=media_cell.media_type,
        )
        return pb.EvalTableValue(wandb_media_json=media_cell.media_json), field_type

    def _normalize_primitive(
        self,
        value: Any,
        column: ColumnKey,
    ) -> tuple[pb.EvalTableValue, _ValueType | None]:
        """Return a value's typed cell and its observed CES primitive type."""
        if isinstance(value, WBValue):
            value = self._normalize_wandb_value(value, column)

        np = wandb.util.np
        if np is not None and isinstance(value, np.generic):
            # float() also converts np.longdouble, overflowing to inf if needed.
            value = float(value) if isinstance(value, np.floating) else value.item()

        if value is None:
            return pb.EvalTableValue(), None
        if isinstance(value, bool):
            return pb.EvalTableValue(bool_value=value), pb.EVAL_TABLE_VALUE_TYPE_BOOLEAN
        if isinstance(value, int):
            if not _MIN_INT64 <= value <= _MAX_INT64:
                raise UsageError(
                    f"CES EvalTable column {column!r} contains an integer outside "
                    "the 64-bit range."
                )
            return pb.EvalTableValue(int_value=value), pb.EVAL_TABLE_VALUE_TYPE_INTEGER
        if isinstance(value, float):
            if math.isnan(value):
                # JSON has no NaN literal; send null while retaining numeric schema.
                return pb.EvalTableValue(), pb.EVAL_TABLE_VALUE_TYPE_NUMBER
            if not math.isfinite(value):
                raise UsageError(
                    f"CES EvalTable column {column!r} contains a non-finite number."
                )
            return pb.EvalTableValue(
                number_value=value
            ), pb.EVAL_TABLE_VALUE_TYPE_NUMBER
        if isinstance(value, str):
            return pb.EvalTableValue(
                string_value=value
            ), pb.EVAL_TABLE_VALUE_TYPE_STRING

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
            pb.EVAL_TABLE_VALUE_TYPE_INTEGER,
            pb.EVAL_TABLE_VALUE_TYPE_NUMBER,
        }:
            return pb.EVAL_TABLE_VALUE_TYPE_NUMBER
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
        if (
            existing.media_type is None
            and observed.media_type is None
            and existing.value_type != pb.EVAL_TABLE_VALUE_TYPE_JSON
            and observed.value_type != pb.EVAL_TABLE_VALUE_TYPE_JSON
        ):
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

    def _record_media_telemetry(self, media_cells: int) -> None:
        # Track how often CES EvalTables log media.
        if media_cells == 0:
            return

        get_telemetry_recorder().increment_counter(
            "eval_table_ces_media_write",
            LowCardinalityAttributes(),
        )
