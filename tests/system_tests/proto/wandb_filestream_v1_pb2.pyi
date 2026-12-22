from google.protobuf import timestamp_pb2 as _timestamp_pb2
from wandb.proto import wandb_system_metrics_pb2 as _wandb_system_metrics_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class FileStreamUpload(_message.Message):
    __slots__ = ("files", "history", "uploaded", "preempting", "complete", "exit_code", "summary_delta", "system_metrics", "run_events")
    FILES_FIELD_NUMBER: _ClassVar[int]
    HISTORY_FIELD_NUMBER: _ClassVar[int]
    UPLOADED_FIELD_NUMBER: _ClassVar[int]
    PREEMPTING_FIELD_NUMBER: _ClassVar[int]
    COMPLETE_FIELD_NUMBER: _ClassVar[int]
    EXIT_CODE_FIELD_NUMBER: _ClassVar[int]
    SUMMARY_DELTA_FIELD_NUMBER: _ClassVar[int]
    SYSTEM_METRICS_FIELD_NUMBER: _ClassVar[int]
    RUN_EVENTS_FIELD_NUMBER: _ClassVar[int]
    files: _containers.RepeatedCompositeFieldContainer[FileStreamChunk]
    history: MetricsBatchChunk
    uploaded: _containers.RepeatedScalarFieldContainer[str]
    preempting: bool
    complete: bool
    exit_code: int
    summary_delta: bool
    system_metrics: SystemMetricsChunk
    run_events: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, files: _Optional[_Iterable[_Union[FileStreamChunk, _Mapping]]] = ..., history: _Optional[_Union[MetricsBatchChunk, _Mapping]] = ..., uploaded: _Optional[_Iterable[str]] = ..., preempting: bool = ..., complete: bool = ..., exit_code: _Optional[int] = ..., summary_delta: bool = ..., system_metrics: _Optional[_Union[SystemMetricsChunk, _Mapping]] = ..., run_events: _Optional[_Iterable[str]] = ...) -> None: ...

class SystemMetricsChunk(_message.Message):
    __slots__ = ("offset", "writer", "sent_at", "records", "run_started_at")
    OFFSET_FIELD_NUMBER: _ClassVar[int]
    WRITER_FIELD_NUMBER: _ClassVar[int]
    SENT_AT_FIELD_NUMBER: _ClassVar[int]
    RECORDS_FIELD_NUMBER: _ClassVar[int]
    RUN_STARTED_AT_FIELD_NUMBER: _ClassVar[int]
    offset: int
    writer: _wandb_system_metrics_pb2.WriterInfo
    sent_at: _timestamp_pb2.Timestamp
    records: _containers.RepeatedCompositeFieldContainer[_wandb_system_metrics_pb2.SystemMetricsSample]
    run_started_at: _timestamp_pb2.Timestamp
    def __init__(self, offset: _Optional[int] = ..., writer: _Optional[_Union[_wandb_system_metrics_pb2.WriterInfo, _Mapping]] = ..., sent_at: _Optional[_Union[_timestamp_pb2.Timestamp, _Mapping]] = ..., records: _Optional[_Iterable[_Union[_wandb_system_metrics_pb2.SystemMetricsSample, _Mapping]]] = ..., run_started_at: _Optional[_Union[_timestamp_pb2.Timestamp, _Mapping]] = ...) -> None: ...

class FileStreamChunk(_message.Message):
    __slots__ = ("name", "offset", "content")
    NAME_FIELD_NUMBER: _ClassVar[int]
    OFFSET_FIELD_NUMBER: _ClassVar[int]
    CONTENT_FIELD_NUMBER: _ClassVar[int]
    name: str
    offset: int
    content: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, name: _Optional[str] = ..., offset: _Optional[int] = ..., content: _Optional[_Iterable[str]] = ...) -> None: ...

class MetricsBatchChunk(_message.Message):
    __slots__ = ("offset", "row_count", "batch")
    OFFSET_FIELD_NUMBER: _ClassVar[int]
    ROW_COUNT_FIELD_NUMBER: _ClassVar[int]
    BATCH_FIELD_NUMBER: _ClassVar[int]
    offset: int
    row_count: int
    batch: MetricsBatch
    def __init__(self, offset: _Optional[int] = ..., row_count: _Optional[int] = ..., batch: _Optional[_Union[MetricsBatch, _Mapping]] = ...) -> None: ...

class MetricsBatch(_message.Message):
    __slots__ = ("keys", "row_ends", "cell_keys", "cell_kinds", "floats", "ints", "bools", "strings", "jsons", "seqs", "has_seq", "seq_key")
    class Kind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
        __slots__ = ()
        KIND_UNSPECIFIED: _ClassVar[MetricsBatch.Kind]
        KIND_NULL: _ClassVar[MetricsBatch.Kind]
        KIND_FLOAT: _ClassVar[MetricsBatch.Kind]
        KIND_INT: _ClassVar[MetricsBatch.Kind]
        KIND_BOOL: _ClassVar[MetricsBatch.Kind]
        KIND_STRING: _ClassVar[MetricsBatch.Kind]
        KIND_JSON: _ClassVar[MetricsBatch.Kind]
    KIND_UNSPECIFIED: MetricsBatch.Kind
    KIND_NULL: MetricsBatch.Kind
    KIND_FLOAT: MetricsBatch.Kind
    KIND_INT: MetricsBatch.Kind
    KIND_BOOL: MetricsBatch.Kind
    KIND_STRING: MetricsBatch.Kind
    KIND_JSON: MetricsBatch.Kind
    KEYS_FIELD_NUMBER: _ClassVar[int]
    ROW_ENDS_FIELD_NUMBER: _ClassVar[int]
    CELL_KEYS_FIELD_NUMBER: _ClassVar[int]
    CELL_KINDS_FIELD_NUMBER: _ClassVar[int]
    FLOATS_FIELD_NUMBER: _ClassVar[int]
    INTS_FIELD_NUMBER: _ClassVar[int]
    BOOLS_FIELD_NUMBER: _ClassVar[int]
    STRINGS_FIELD_NUMBER: _ClassVar[int]
    JSONS_FIELD_NUMBER: _ClassVar[int]
    SEQS_FIELD_NUMBER: _ClassVar[int]
    HAS_SEQ_FIELD_NUMBER: _ClassVar[int]
    SEQ_KEY_FIELD_NUMBER: _ClassVar[int]
    keys: _containers.RepeatedScalarFieldContainer[str]
    row_ends: _containers.RepeatedScalarFieldContainer[int]
    cell_keys: _containers.RepeatedScalarFieldContainer[int]
    cell_kinds: _containers.RepeatedScalarFieldContainer[MetricsBatch.Kind]
    floats: _containers.RepeatedScalarFieldContainer[float]
    ints: _containers.RepeatedScalarFieldContainer[int]
    bools: _containers.RepeatedScalarFieldContainer[bool]
    strings: _containers.RepeatedScalarFieldContainer[str]
    jsons: _containers.RepeatedScalarFieldContainer[str]
    seqs: _containers.RepeatedScalarFieldContainer[int]
    has_seq: _containers.RepeatedScalarFieldContainer[bool]
    seq_key: str
    def __init__(self, keys: _Optional[_Iterable[str]] = ..., row_ends: _Optional[_Iterable[int]] = ..., cell_keys: _Optional[_Iterable[int]] = ..., cell_kinds: _Optional[_Iterable[_Union[MetricsBatch.Kind, str]]] = ..., floats: _Optional[_Iterable[float]] = ..., ints: _Optional[_Iterable[int]] = ..., bools: _Optional[_Iterable[bool]] = ..., strings: _Optional[_Iterable[str]] = ..., jsons: _Optional[_Iterable[str]] = ..., seqs: _Optional[_Iterable[int]] = ..., has_seq: _Optional[_Iterable[bool]] = ..., seq_key: _Optional[str] = ...) -> None: ...
