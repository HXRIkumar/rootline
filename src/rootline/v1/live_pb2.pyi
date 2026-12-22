from rootline.v1 import events_pb2 as _events_pb2
from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import Any as _Any, ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class WatchIncidentsRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class WatchIncidentsResponse(_message.Message):
    __slots__ = ("incident",)
    INCIDENT_FIELD_NUMBER: _ClassVar[int]
    incident: _events_pb2.Incident
    def __init__(self, incident: _Optional[_Union[_events_pb2.Incident, _Mapping[_Any, _Any]]] = ...) -> None: ...

class FreezeRequest(_message.Message):
    __slots__ = ("incident",)
    INCIDENT_FIELD_NUMBER: _ClassVar[int]
    incident: _events_pb2.Incident
    def __init__(self, incident: _Optional[_Union[_events_pb2.Incident, _Mapping[_Any, _Any]]] = ...) -> None: ...

class FreezeResponse(_message.Message):
    __slots__ = ("incident",)
    INCIDENT_FIELD_NUMBER: _ClassVar[int]
    incident: str
    def __init__(self, incident: _Optional[str] = ...) -> None: ...

class ProposeFixRequest(_message.Message):
    __slots__ = ("incident", "cause", "why")
    INCIDENT_FIELD_NUMBER: _ClassVar[int]
    CAUSE_FIELD_NUMBER: _ClassVar[int]
    WHY_FIELD_NUMBER: _ClassVar[int]
    incident: _events_pb2.Incident
    cause: str
    why: str
    def __init__(self, incident: _Optional[_Union[_events_pb2.Incident, _Mapping[_Any, _Any]]] = ..., cause: _Optional[str] = ..., why: _Optional[str] = ...) -> None: ...

class ProposeFixResponse(_message.Message):
    __slots__ = ("name", "changes", "no_fix")
    NAME_FIELD_NUMBER: _ClassVar[int]
    CHANGES_FIELD_NUMBER: _ClassVar[int]
    NO_FIX_FIELD_NUMBER: _ClassVar[int]
    name: str
    changes: _containers.RepeatedScalarFieldContainer[str]
    no_fix: str
    def __init__(self, name: _Optional[str] = ..., changes: _Optional[_Iterable[str]] = ..., no_fix: _Optional[str] = ...) -> None: ...
