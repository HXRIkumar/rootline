import datetime

from google.protobuf import timestamp_pb2 as _timestamp_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import Any as _Any, ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class SignalKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    SIGNAL_KIND_UNSPECIFIED: _ClassVar[SignalKind]
    SIGNAL_KIND_ALERT: _ClassVar[SignalKind]
    SIGNAL_KIND_EVENT: _ClassVar[SignalKind]
    SIGNAL_KIND_CHANGE: _ClassVar[SignalKind]
SIGNAL_KIND_UNSPECIFIED: SignalKind
SIGNAL_KIND_ALERT: SignalKind
SIGNAL_KIND_EVENT: SignalKind
SIGNAL_KIND_CHANGE: SignalKind

class Signal(_message.Message):
    __slots__ = ("id", "at", "kind", "severity", "namespace", "object", "service", "title", "detail")
    ID_FIELD_NUMBER: _ClassVar[int]
    AT_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    SEVERITY_FIELD_NUMBER: _ClassVar[int]
    NAMESPACE_FIELD_NUMBER: _ClassVar[int]
    OBJECT_FIELD_NUMBER: _ClassVar[int]
    SERVICE_FIELD_NUMBER: _ClassVar[int]
    TITLE_FIELD_NUMBER: _ClassVar[int]
    DETAIL_FIELD_NUMBER: _ClassVar[int]
    id: str
    at: _timestamp_pb2.Timestamp
    kind: SignalKind
    severity: str
    namespace: str
    object: str
    service: str
    title: str
    detail: str
    def __init__(self, id: _Optional[str] = ..., at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping[_Any, _Any]]] = ..., kind: _Optional[_Union[SignalKind, str]] = ..., severity: _Optional[str] = ..., namespace: _Optional[str] = ..., object: _Optional[str] = ..., service: _Optional[str] = ..., title: _Optional[str] = ..., detail: _Optional[str] = ...) -> None: ...

class ObjectVersion(_message.Message):
    __slots__ = ("at", "kind", "namespace", "name", "body", "deleted")
    AT_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    NAMESPACE_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    BODY_FIELD_NUMBER: _ClassVar[int]
    DELETED_FIELD_NUMBER: _ClassVar[int]
    at: _timestamp_pb2.Timestamp
    kind: str
    namespace: str
    name: str
    body: str
    deleted: bool
    def __init__(self, at: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping[_Any, _Any]]] = ..., kind: _Optional[str] = ..., namespace: _Optional[str] = ..., name: _Optional[str] = ..., body: _Optional[str] = ..., deleted: _Optional[bool] = ...) -> None: ...

class Incident(_message.Message):
    __slots__ = ("id", "opened", "updated", "closed", "revision", "namespaces", "services", "groups", "signals")
    class Group(_message.Message):
        __slots__ = ("first", "last", "count")
        FIRST_FIELD_NUMBER: _ClassVar[int]
        LAST_FIELD_NUMBER: _ClassVar[int]
        COUNT_FIELD_NUMBER: _ClassVar[int]
        first: Signal
        last: _timestamp_pb2.Timestamp
        count: int
        def __init__(self, first: _Optional[_Union[Signal, _Mapping[_Any, _Any]]] = ..., last: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping[_Any, _Any]]] = ..., count: _Optional[int] = ...) -> None: ...
    ID_FIELD_NUMBER: _ClassVar[int]
    OPENED_FIELD_NUMBER: _ClassVar[int]
    UPDATED_FIELD_NUMBER: _ClassVar[int]
    CLOSED_FIELD_NUMBER: _ClassVar[int]
    REVISION_FIELD_NUMBER: _ClassVar[int]
    NAMESPACES_FIELD_NUMBER: _ClassVar[int]
    SERVICES_FIELD_NUMBER: _ClassVar[int]
    GROUPS_FIELD_NUMBER: _ClassVar[int]
    SIGNALS_FIELD_NUMBER: _ClassVar[int]
    id: str
    opened: _timestamp_pb2.Timestamp
    updated: _timestamp_pb2.Timestamp
    closed: bool
    revision: int
    namespaces: _containers.RepeatedScalarFieldContainer[str]
    services: _containers.RepeatedScalarFieldContainer[str]
    groups: _containers.RepeatedCompositeFieldContainer[Incident.Group]
    signals: int
    def __init__(self, id: _Optional[str] = ..., opened: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping[_Any, _Any]]] = ..., updated: _Optional[_Union[datetime.datetime, _timestamp_pb2.Timestamp, _Mapping[_Any, _Any]]] = ..., closed: _Optional[bool] = ..., revision: _Optional[int] = ..., namespaces: _Optional[_Iterable[str]] = ..., services: _Optional[_Iterable[str]] = ..., groups: _Optional[_Iterable[_Union[Incident.Group, _Mapping[_Any, _Any]]]] = ..., signals: _Optional[int] = ...) -> None: ...
