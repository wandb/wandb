from wandb.proto import wandb_base_pb2 as _wandb_base_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class EvalTableValueType(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    EVAL_TABLE_VALUE_TYPE_UNSPECIFIED: _ClassVar[EvalTableValueType]
    EVAL_TABLE_VALUE_TYPE_BOOLEAN: _ClassVar[EvalTableValueType]
    EVAL_TABLE_VALUE_TYPE_INTEGER: _ClassVar[EvalTableValueType]
    EVAL_TABLE_VALUE_TYPE_NUMBER: _ClassVar[EvalTableValueType]
    EVAL_TABLE_VALUE_TYPE_STRING: _ClassVar[EvalTableValueType]
    EVAL_TABLE_VALUE_TYPE_JSON: _ClassVar[EvalTableValueType]
EVAL_TABLE_VALUE_TYPE_UNSPECIFIED: EvalTableValueType
EVAL_TABLE_VALUE_TYPE_BOOLEAN: EvalTableValueType
EVAL_TABLE_VALUE_TYPE_INTEGER: EvalTableValueType
EVAL_TABLE_VALUE_TYPE_NUMBER: EvalTableValueType
EVAL_TABLE_VALUE_TYPE_STRING: EvalTableValueType
EVAL_TABLE_VALUE_TYPE_JSON: EvalTableValueType

class UploadEvalTableRequest(_message.Message):
    __slots__ = ("table", "_info")
    TABLE_FIELD_NUMBER: _ClassVar[int]
    _INFO_FIELD_NUMBER: _ClassVar[int]
    table: EvalTableData
    _info: _wandb_base_pb2._RequestInfo
    def __init__(self, table: _Optional[_Union[EvalTableData, _Mapping]] = ..., _info: _Optional[_Union[_wandb_base_pb2._RequestInfo, _Mapping]] = ...) -> None: ...

class UploadEvalTableResponse(_message.Message):
    __slots__ = ("evaluation_version_id", "evaluation_id", "dataset_id", "dataset_version_id", "error")
    EVALUATION_VERSION_ID_FIELD_NUMBER: _ClassVar[int]
    EVALUATION_ID_FIELD_NUMBER: _ClassVar[int]
    DATASET_ID_FIELD_NUMBER: _ClassVar[int]
    DATASET_VERSION_ID_FIELD_NUMBER: _ClassVar[int]
    ERROR_FIELD_NUMBER: _ClassVar[int]
    evaluation_version_id: str
    evaluation_id: str
    dataset_id: str
    dataset_version_id: str
    error: _wandb_base_pb2.ErrorInfo
    def __init__(self, evaluation_version_id: _Optional[str] = ..., evaluation_id: _Optional[str] = ..., dataset_id: _Optional[str] = ..., dataset_version_id: _Optional[str] = ..., error: _Optional[_Union[_wandb_base_pb2.ErrorInfo, _Mapping]] = ...) -> None: ...

class EvalTableRecord(_message.Message):
    __slots__ = ("table", "evaluation_version_id", "wandb_rows_file", "_info")
    TABLE_FIELD_NUMBER: _ClassVar[int]
    EVALUATION_VERSION_ID_FIELD_NUMBER: _ClassVar[int]
    WANDB_ROWS_FILE_FIELD_NUMBER: _ClassVar[int]
    _INFO_FIELD_NUMBER: _ClassVar[int]
    table: EvalTableData
    evaluation_version_id: str
    wandb_rows_file: str
    _info: _wandb_base_pb2._RecordInfo
    def __init__(self, table: _Optional[_Union[EvalTableData, _Mapping]] = ..., evaluation_version_id: _Optional[str] = ..., wandb_rows_file: _Optional[str] = ..., _info: _Optional[_Union[_wandb_base_pb2._RecordInfo, _Mapping]] = ...) -> None: ...

class EvalTableData(_message.Message):
    __slots__ = ("name", "dataset_fields", "scorers", "rows", "wandb_rows_file_path", "upload_media_paths")
    NAME_FIELD_NUMBER: _ClassVar[int]
    DATASET_FIELDS_FIELD_NUMBER: _ClassVar[int]
    SCORERS_FIELD_NUMBER: _ClassVar[int]
    ROWS_FIELD_NUMBER: _ClassVar[int]
    WANDB_ROWS_FILE_PATH_FIELD_NUMBER: _ClassVar[int]
    UPLOAD_MEDIA_PATHS_FIELD_NUMBER: _ClassVar[int]
    name: str
    dataset_fields: _containers.RepeatedCompositeFieldContainer[EvalTableField]
    scorers: _containers.RepeatedCompositeFieldContainer[EvalTableScorer]
    rows: _containers.RepeatedCompositeFieldContainer[EvalTableRow]
    wandb_rows_file_path: str
    upload_media_paths: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, name: _Optional[str] = ..., dataset_fields: _Optional[_Iterable[_Union[EvalTableField, _Mapping]]] = ..., scorers: _Optional[_Iterable[_Union[EvalTableScorer, _Mapping]]] = ..., rows: _Optional[_Iterable[_Union[EvalTableRow, _Mapping]]] = ..., wandb_rows_file_path: _Optional[str] = ..., upload_media_paths: _Optional[_Iterable[str]] = ...) -> None: ...

class EvalTableRow(_message.Message):
    __slots__ = ("input", "output", "scores", "example_key")
    INPUT_FIELD_NUMBER: _ClassVar[int]
    OUTPUT_FIELD_NUMBER: _ClassVar[int]
    SCORES_FIELD_NUMBER: _ClassVar[int]
    EXAMPLE_KEY_FIELD_NUMBER: _ClassVar[int]
    input: EvalTableRowValues
    output: EvalTableRowValues
    scores: _containers.RepeatedCompositeFieldContainer[EvalTableValue]
    example_key: str
    def __init__(self, input: _Optional[_Union[EvalTableRowValues, _Mapping]] = ..., output: _Optional[_Union[EvalTableRowValues, _Mapping]] = ..., scores: _Optional[_Iterable[_Union[EvalTableValue, _Mapping]]] = ..., example_key: _Optional[str] = ...) -> None: ...

class EvalTableRowValues(_message.Message):
    __slots__ = ("values",)
    VALUES_FIELD_NUMBER: _ClassVar[int]
    values: _containers.RepeatedCompositeFieldContainer[EvalTableValue]
    def __init__(self, values: _Optional[_Iterable[_Union[EvalTableValue, _Mapping]]] = ...) -> None: ...

class EvalTableValue(_message.Message):
    __slots__ = ("bool_value", "int_value", "number_value", "string_value", "json_value", "wandb_media_json")
    BOOL_VALUE_FIELD_NUMBER: _ClassVar[int]
    INT_VALUE_FIELD_NUMBER: _ClassVar[int]
    NUMBER_VALUE_FIELD_NUMBER: _ClassVar[int]
    STRING_VALUE_FIELD_NUMBER: _ClassVar[int]
    JSON_VALUE_FIELD_NUMBER: _ClassVar[int]
    WANDB_MEDIA_JSON_FIELD_NUMBER: _ClassVar[int]
    bool_value: bool
    int_value: int
    number_value: float
    string_value: str
    json_value: str
    wandb_media_json: str
    def __init__(self, bool_value: _Optional[bool] = ..., int_value: _Optional[int] = ..., number_value: _Optional[float] = ..., string_value: _Optional[str] = ..., json_value: _Optional[str] = ..., wandb_media_json: _Optional[str] = ...) -> None: ...

class EvalTableField(_message.Message):
    __slots__ = ("source", "name", "value_type", "wandb_media_type")
    class Source(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
        __slots__ = ()
        SOURCE_UNSPECIFIED: _ClassVar[EvalTableField.Source]
        SOURCE_INPUT: _ClassVar[EvalTableField.Source]
        SOURCE_OUTPUT: _ClassVar[EvalTableField.Source]
    SOURCE_UNSPECIFIED: EvalTableField.Source
    SOURCE_INPUT: EvalTableField.Source
    SOURCE_OUTPUT: EvalTableField.Source
    SOURCE_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    VALUE_TYPE_FIELD_NUMBER: _ClassVar[int]
    WANDB_MEDIA_TYPE_FIELD_NUMBER: _ClassVar[int]
    source: EvalTableField.Source
    name: str
    value_type: EvalTableValueType
    wandb_media_type: str
    def __init__(self, source: _Optional[_Union[EvalTableField.Source, str]] = ..., name: _Optional[str] = ..., value_type: _Optional[_Union[EvalTableValueType, str]] = ..., wandb_media_type: _Optional[str] = ...) -> None: ...

class EvalTableScorer(_message.Message):
    __slots__ = ("name", "value_type")
    NAME_FIELD_NUMBER: _ClassVar[int]
    VALUE_TYPE_FIELD_NUMBER: _ClassVar[int]
    name: str
    value_type: EvalTableValueType
    def __init__(self, name: _Optional[str] = ..., value_type: _Optional[_Union[EvalTableValueType, str]] = ...) -> None: ...
