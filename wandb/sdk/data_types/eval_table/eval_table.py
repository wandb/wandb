from __future__ import annotations

import numbers
from typing import TYPE_CHECKING, Any, Literal, get_args

from typing_extensions import override

import wandb
from wandb.errors import UsageError
from wandb.proto import wandb_internal_pb2 as pb
from wandb.sdk.data_types.eval_table._writer import (
    EvalTableWriter,
    WriteResult,
    WriteRow,
)
from wandb.sdk.data_types.eval_table._writer_factory import Backend, create_writer
from wandb.sdk.data_types.table import ColumnKey, InputRow, LogMode, Table
from wandb.sdk.lib import telemetry

if TYPE_CHECKING:
    import numpy as np
    import pandas as pd

    from wandb.sdk.wandb_run import Run as LocalRun


EVAL_TABLE_ROW_INDEX_KEY = "row"
UnsupportedMediaMode = Literal["stub", "raise"]
_UNSUPPORTED_MEDIA_MODES = get_args(UnsupportedMediaMode)
# CES's limit on example keys.
_MAX_EXAMPLE_KEY_LENGTH = 2048


def validate_unsupported_media_mode(mode: str) -> None:
    if mode not in _UNSUPPORTED_MEDIA_MODES:
        raise ValueError(
            "unsupported_media_mode must be one of "
            f"{_UNSUPPORTED_MEDIA_MODES}, got {mode!r}."
        )


class EvalTable(Table):
    """The EvalTable class provides a new experience analyzing tabular data.

    When logged via run.log(), an EvalTable writes to its selected evaluation
    backend instead of being uploaded as a regular wandb Table artifact.

    Note: EvalTable is currently in PREVIEW and still a work-in-progress.
    """

    # SDK-side WBValue discriminator, not to be confused by `_type` written to the run
    # history entry.
    _log_type = "eval-table"

    def __init__(
        self,
        columns: list[ColumnKey] | None = None,
        data: list[InputRow] | np.ndarray | pd.DataFrame | None = None,
        rows: list[InputRow] | None = None,
        dataframe: pd.DataFrame | None = None,
        dtype: Any = None,
        optional: bool | list[bool] = True,
        allow_mixed_types: bool = False,
        log_mode: LogMode = "IMMUTABLE",
        *,
        input_columns: list[str] | None = None,
        output_columns: list[str] | None = None,
        score_columns: list[str] | None = None,
        key_column: str | None = None,
        backend: Backend | None = None,
        unsupported_media_mode: UnsupportedMediaMode = "stub",
    ) -> None:
        """Initializes an EvalTable object.

        Supports arguments of parent Table class except where noted below.

        Warning: Media suport is only partially implemented. We may not save all
        metadata, and media types not yet supported will be replaced with stubs for now.
        Use unsupported_media_mode=raise if you want to fail fast on unsupported media
        instead.

        Args:
            columns: Names of the columns in the table.
                If unset, but input_columns, output_columns, score_columns, or
                key_column are set, then we'll just set columns to the union of those,
                in that order.
            log_mode: Controls how the table is logged when the same EvalTable
                is passed to `run.log()` more than once.
                - "IMMUTABLE" (default): full table logged on first `run.log()`;
                  subsequent `run.log()` calls are no-ops.
                - "MUTABLE" and "INCREMENTAL": not currently supported for EvalTable.
            input_columns: Names of the input columns.
                If set, designates these columns as inputs. Eval comparisons will match
                rows based on matching values from input columns. If unset,
                comparisons will match rows by their 1-indexed row position. The Weave
                backend shows that position as an injected "row" input column.
            output_columns: Names of the output columns.
                These represents the values to be compared. Any columns not designated
                as input, output, or score, other than the key column, will default to
                being output columns.
            score_columns: Names of the score columns.
                These represent derived scores for the outputs. By default, we will
                auto-summarize any numeric and boolean scores.
            key_column: Name of a column that identifies each row's example.
                Requires the CES backend. If set, eval comparisons match rows by
                this column's values instead of by their inputs or row position.
                Values must be integers or non-empty strings of at most 2048
                characters. Integers are compared as strings, so `7` and `"7"` are
                the same key. Keys need not be unique, and comparisons match every
                row with the same key. The column may also be an input or output
                column, but not a score column. If it's neither, it isn't logged as
                an input or output. For example,
                `EvalTable(columns=["id", "question", "answer"], data=...,
                input_columns=["question"], key_column="id")` matches rows by
                `id` and logs it only as the key.
            backend: Optional storage-backend override. The CoreWeave Evaluation
                Service ("ces") is the default. Pass "weave" to use the Weave backend
                from the private preview phase, which will be removed soon.
            unsupported_media_mode: How to handle unsupported wandb media/value types.
                - "stub" (default): log unsupported values as short placeholder strings
                  like "[wandb.Html not yet supported]". (This is a temporary flag
                  for use during development.)
                - "raise": fail fast when unsupported wandb value types are added.

        Examples:
            et1 = wandb.EvalTable(
                input_columns=["image"],
                output_columns=["prediction"],
                score_columns=["score"],
                data=[[pil_image, "4", 0.5]],
            )
            run.log({"my_eval_1": et1})
            # If you don't specify columns or dataframe, but specify input, output,
            # and score columns, we will infer the list of columns from the input,
            # output, and score columns, in that order.

            et2 = wandb.EvalTable(
                columns=["image", "prediction", "score"],
                input_columns=["image"],
                score_columns=["score"],
                data=[[pil_image, "4", 0.5]],
            )
            run.log({"my_eval_2": et2})
            # If you specify columns or dataframe, you can assign roles for those
            # existing columns. Any unassigned column will be treated as an output
            # column (e.g. "prediction" in this case).

            et3 = wandb.EvalTable(
                columns=["image", "prediction", "score"],
                data=[[pil_image, "4", 0.5]],
            )
            run.log({"my_eval_3": et3})
            # If you don't assign any input columns, comparisons will match by row
            # index, and the Weave backend will auto-inject a numeric "row" index
            # as the input column. All columns will be treated as outputs.
        """
        if log_mode != "IMMUTABLE":
            raise UsageError("EvalTable currently only supports log_mode='IMMUTABLE'.")

        validate_unsupported_media_mode(unsupported_media_mode)
        self._backend: Backend = backend if backend is not None else "ces"
        if key_column is not None and self._backend != "ces":
            raise UsageError("EvalTable key_column requires backend='ces'.")
        self._writer: EvalTableWriter = create_writer(
            self._backend,
            allow_mixed_types=allow_mixed_types,
            unsupported_media_mode=unsupported_media_mode,
        )

        self._input_columns = list(input_columns or [])
        self._output_columns = list(output_columns or [])
        self._score_columns = list(score_columns or [])
        self._key_column = key_column
        self._immutable_write_result: WriteResult | None = None
        self._run_log_key: str | None = None

        # Derive columns from role lists if columns arg omitted, so users
        # don't have to double-name columns when they've already listed
        # them in input/output/score_columns. Skip if a dataframe is given
        # — Table infers columns from the dataframe and ignores `columns`.
        table_columns: list[ColumnKey] | None = columns
        if (
            columns is None
            and dataframe is None
            and (
                self._input_columns
                or self._output_columns
                or self._score_columns
                or key_column is not None
            )
        ):
            table_columns = [
                *self._input_columns,
                *self._output_columns,
                *self._score_columns,
            ]
            if key_column is not None and key_column not in table_columns:
                table_columns.append(key_column)

        super().__init__(
            columns=table_columns,
            data=data,
            rows=rows,
            dataframe=dataframe,
            dtype=dtype,
            optional=optional,
            allow_mixed_types=allow_mixed_types,
            log_mode=log_mode,
        )

    @override
    def bind_to_run(
        self,
        run: LocalRun,
        key: int | str,
        step: int | str,
        id_: int | str | None = None,
        ignore_copy_err: bool | None = None,
    ) -> None:
        """Bind this object to a run.

        <!-- lazydoc-ignore -->
        """
        # TODO: Remove when the Weave backend supports offline mode
        if self._backend != "ces" and run.offline:
            raise UsageError(
                "EvalTable does not support offline mode yet with the Weave "
                "backend. Use wandb.init(mode='online') or unset WANDB_MODE."
            )

        # An offline run's CES tables are uploaded by `wandb sync`.
        if self._backend == "ces" and not run.offline:
            from wandb.apis.public.service_api import ServiceApi

            service_api = ServiceApi(run._settings)
            if not service_api.feature_enabled(pb.ServerFeature.EVAL_TABLES_CES):
                raise UsageError(
                    "This W&B server does not support CES EvalTable logging."
                )

        # Initialize writer with run context while intentionally
        # skipping the file-copy behavior in Table.bind_to_run().
        self._writer.bind_to_run(run, str(key))
        self._run = run
        self._run_log_key = str(key)

    @override
    def to_json(self, run_or_artifact: Any) -> dict[str, Any]:
        """Returns the JSON representation expected by the backend.

        <!-- lazydoc-ignore -->
        """
        if isinstance(run_or_artifact, wandb.Artifact):
            raise TypeError("EvalTable cannot be logged to a wandb.Artifact.")
        if not isinstance(run_or_artifact, wandb.Run):
            raise TypeError("EvalTable can only be serialized for a wandb.Run.")

        run = run_or_artifact

        if self._run_log_key is None:
            raise UsageError("EvalTable must be logged with run.log().")

        # This check also ensures that we've initialized Weave via bind_to_run.
        if self._run is not run:
            raise UsageError(
                "EvalTable cannot be serialized for a different run than it was "
                "bound to."
            )

        if self._immutable_write_result is not None:
            self._warn_immutable_already_logged()
            return dict(self._immutable_write_result.history_value)

        result = self._write_to_backend()
        self._immutable_write_result = result

        with telemetry.context(run=run) as tel:
            tel.feature.eval_table = True
            if self._backend == "ces":
                tel.feature.eval_table_ces = True
            else:
                tel.feature.eval_table_weave = True

        return dict(result.history_value)

    @override
    def has_been_logged(self) -> bool:
        return self._immutable_write_result is not None

    @override
    def add_data(self, *data: Any) -> None:
        if len(data) == len(self.columns):
            for col, val in zip(self.columns, data, strict=True):
                self._writer.validate_cell_value(val, col)

        super().add_data(*data)

    @override
    def add_column(
        self,
        name: str,
        data: list[Any] | np.ndarray,
        optional: bool = False,
    ) -> None:
        if isinstance(data, list) or wandb.util.is_numpy_array(data):
            for val in data:
                self._writer.validate_cell_value(val, name)

        super().add_column(name, data, optional=optional)

    def _validate_column_mappings(
        self,
        input_cols: list[str],
        output_cols: list[str],
        score_cols: list[str],
        key_col: str | None,
    ) -> None:
        all_assigned = set(input_cols) | set(output_cols) | set(score_cols)
        table_cols = set(self._string_columns())

        unknown = all_assigned - table_cols
        if unknown:
            raise ValueError(
                f"Column(s) {sorted(unknown)} listed in input/output/score_columns "
                "do not exist in the table."
            )
        if key_col is not None and key_col not in table_cols:
            raise UsageError(
                f"EvalTable key column {key_col!r} does not exist in the table."
            )
        if key_col is not None and key_col in score_cols:
            raise UsageError(
                f"EvalTable key column {key_col!r} cannot be a score column."
            )
        if (
            key_col is not None
            and table_cols == {key_col}
            and key_col not in all_assigned
        ):
            # CES requires at least one input, output, or score column.
            raise UsageError(
                f"EvalTable key column {key_col!r} is its only column. Add an "
                "input, output, or score column, or also list the key column "
                "in input_columns or output_columns."
            )

        # Warn about columns listed in more than one role
        seen: set[str] = set()
        for col in input_cols + output_cols + score_cols:
            if col in seen:
                wandb.termwarn(
                    f"Column {col!r} appears in more than one role list; "
                    "it will be included in all matching dicts.",
                    repeat=False,
                )
            seen.add(col)

    def _string_columns(self) -> list[str]:
        # Table supports both string and int column names; canonicalize to string
        columns = [str(col) for col in self.columns]
        duplicates = sorted({col for col in columns if columns.count(col) > 1})
        if duplicates:
            raise ValueError(
                "EvalTable column names must be unique after converting to strings "
                f"for EvalTable logging. Duplicate column name(s): {duplicates}."
            )
        return columns

    def _warn_immutable_already_logged(self) -> None:
        wandb.termwarn(
            "EvalTable with log_mode='IMMUTABLE' has already been logged. "
            "Subsequent run.log() calls have no effect.",
            repeat=False,
        )

    def _write_to_backend(self) -> WriteResult:
        """Partition table rows by role and pass them to the bound writer."""
        assert self._run_log_key is not None

        self._validate_column_mappings(
            self._input_columns,
            self._output_columns,
            self._score_columns,
            self._key_column,
        )

        # Any column not listed in a role or as the key defaults to an output
        # column.
        str_columns = self._string_columns()
        columns_by_name = dict(zip(str_columns, self.columns, strict=True))
        assigned = (
            set(self._input_columns)
            | set(self._output_columns)
            | set(self._score_columns)
            | ({self._key_column} if self._key_column is not None else set())
        )
        output_cols = self._output_columns + [
            col for col in str_columns if col not in assigned
        ]

        # When no input columns are designated, inject a synthetic 1-indexed `row`
        # input so each row has a distinct digest for comparison. We avoid
        # injecting when input columns exist so row-index matching doesn't
        # leak into the input-equality criteria. CES keys rows without inputs
        # by position instead.
        inject_row_index = self._backend == "weave" and not self._input_columns

        rows = [
            self._write_row(
                dict(zip(str_columns, row, strict=True)),
                row_idx=row_idx,
                columns_by_name=columns_by_name,
                output_cols=output_cols,
                inject_row_index=inject_row_index,
            )
            for row_idx, row in enumerate(self.data, start=1)
        ]

        return self._writer.write(
            name=self._run_log_key,
            rows=rows,
            ncols=len(self.columns),
            log_mode=self.log_mode,
        )

    def _write_row(
        self,
        values: dict[str, Any],
        *,
        row_idx: int,
        columns_by_name: dict[str, ColumnKey],
        output_cols: list[str],
        inject_row_index: bool,
    ) -> WriteRow:
        """Split one row's values, keyed by string column name, by role."""
        inputs: dict[ColumnKey, Any] = (
            {EVAL_TABLE_ROW_INDEX_KEY: row_idx}
            if inject_row_index
            else {columns_by_name[col]: values[col] for col in self._input_columns}
        )

        # Always use a dict so backends see a stable column-keyed shape;
        # single-output is no exception.
        output: dict[ColumnKey, Any] | None = (
            {columns_by_name[col]: values[col] for col in output_cols}
            if output_cols
            else None
        )

        example_key = (
            None
            if self._key_column is None
            else _example_key(
                values[self._key_column], column=self._key_column, row=row_idx
            )
        )
        return WriteRow(
            inputs=inputs,
            output=output,
            scores={columns_by_name[col]: values[col] for col in self._score_columns},
            example_key=example_key,
        )


def _example_key(value: Any, *, column: str, row: int) -> str:
    """Return a row's example key from the value in its key column."""
    if isinstance(value, str):
        key = value
    elif isinstance(value, numbers.Integral) and not isinstance(value, bool):
        key = str(int(value))
    else:
        raise UsageError(
            f"EvalTable key column {column!r} must contain strings or integers, "
            f"but row {row} has a {type(value).__name__}."
        )
    if not key:
        raise UsageError(
            f"EvalTable key column {column!r} has an empty string in row {row}, "
            "but keys must be non-empty."
        )
    if len(key) > _MAX_EXAMPLE_KEY_LENGTH:
        raise UsageError(
            f"EvalTable key column {column!r} values must have at most "
            f"{_MAX_EXAMPLE_KEY_LENGTH} characters, but row {row} has "
            f"{len(key)}."
        )
    return key
