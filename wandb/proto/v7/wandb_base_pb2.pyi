from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class _RecordInfo(_message.Message):
    __slots__ = ("stream_id", "_tracelog_id")
    STREAM_ID_FIELD_NUMBER: _ClassVar[int]
    _TRACELOG_ID_FIELD_NUMBER: _ClassVar[int]
    stream_id: str
    _tracelog_id: str
    def __init__(self, stream_id: _Optional[str] = ..., _tracelog_id: _Optional[str] = ...) -> None: ...

class _RequestInfo(_message.Message):
    __slots__ = ("stream_id",)
    STREAM_ID_FIELD_NUMBER: _ClassVar[int]
    stream_id: str
    def __init__(self, stream_id: _Optional[str] = ...) -> None: ...

class _ResultInfo(_message.Message):
    __slots__ = ("_tracelog_id",)
    _TRACELOG_ID_FIELD_NUMBER: _ClassVar[int]
    _tracelog_id: str
    def __init__(self, _tracelog_id: _Optional[str] = ...) -> None: ...

class ErrorInfo(_message.Message):
    __slots__ = ("message", "code")
    class ErrorCode(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
        __slots__ = ()
        UNKNOWN: _ClassVar[ErrorInfo.ErrorCode]
        COMMUNICATION: _ClassVar[ErrorInfo.ErrorCode]
        AUTHENTICATION: _ClassVar[ErrorInfo.ErrorCode]
        USAGE: _ClassVar[ErrorInfo.ErrorCode]
        UNSUPPORTED: _ClassVar[ErrorInfo.ErrorCode]
    UNKNOWN: ErrorInfo.ErrorCode
    COMMUNICATION: ErrorInfo.ErrorCode
    AUTHENTICATION: ErrorInfo.ErrorCode
    USAGE: ErrorInfo.ErrorCode
    UNSUPPORTED: ErrorInfo.ErrorCode
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    CODE_FIELD_NUMBER: _ClassVar[int]
    message: str
    code: ErrorInfo.ErrorCode
    def __init__(self, message: _Optional[str] = ..., code: _Optional[_Union[ErrorInfo.ErrorCode, str]] = ...) -> None: ...
