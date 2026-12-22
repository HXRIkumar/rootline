from rootline.v1 import events_pb2 as _events_pb2
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Mapping as _Mapping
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
