from google.protobuf.internal import containers as _containers
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import Any as _Any, ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class Item(_message.Message):
    __slots__ = ("id", "text", "claim")
    ID_FIELD_NUMBER: _ClassVar[int]
    TEXT_FIELD_NUMBER: _ClassVar[int]
    CLAIM_FIELD_NUMBER: _ClassVar[int]
    id: str
    text: str
    claim: bool
    def __init__(self, id: _Optional[str] = ..., text: _Optional[str] = ..., claim: _Optional[bool] = ...) -> None: ...

class Result(_message.Message):
    __slots__ = ("items", "total", "hint")
    ITEMS_FIELD_NUMBER: _ClassVar[int]
    TOTAL_FIELD_NUMBER: _ClassVar[int]
    HINT_FIELD_NUMBER: _ClassVar[int]
    items: _containers.RepeatedCompositeFieldContainer[Item]
    total: int
    hint: str
    def __init__(self, items: _Optional[_Iterable[_Union[Item, _Mapping[_Any, _Any]]]] = ..., total: _Optional[int] = ..., hint: _Optional[str] = ...) -> None: ...

class ListIncidentsRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ListIncidentsResponse(_message.Message):
    __slots__ = ("incidents",)
    INCIDENTS_FIELD_NUMBER: _ClassVar[int]
    incidents: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, incidents: _Optional[_Iterable[str]] = ...) -> None: ...

class TimelineRequest(_message.Message):
    __slots__ = ("incident",)
    INCIDENT_FIELD_NUMBER: _ClassVar[int]
    incident: str
    def __init__(self, incident: _Optional[str] = ...) -> None: ...

class TimelineResponse(_message.Message):
    __slots__ = ("result",)
    RESULT_FIELD_NUMBER: _ClassVar[int]
    result: Result
    def __init__(self, result: _Optional[_Union[Result, _Mapping[_Any, _Any]]] = ...) -> None: ...

class AlertsRequest(_message.Message):
    __slots__ = ("incident",)
    INCIDENT_FIELD_NUMBER: _ClassVar[int]
    incident: str
    def __init__(self, incident: _Optional[str] = ...) -> None: ...

class AlertsResponse(_message.Message):
    __slots__ = ("result",)
    RESULT_FIELD_NUMBER: _ClassVar[int]
    result: Result
    def __init__(self, result: _Optional[_Union[Result, _Mapping[_Any, _Any]]] = ...) -> None: ...

class EventsRequest(_message.Message):
    __slots__ = ("incident", "namespace", "object", "contains", "warnings_only")
    INCIDENT_FIELD_NUMBER: _ClassVar[int]
    NAMESPACE_FIELD_NUMBER: _ClassVar[int]
    OBJECT_FIELD_NUMBER: _ClassVar[int]
    CONTAINS_FIELD_NUMBER: _ClassVar[int]
    WARNINGS_ONLY_FIELD_NUMBER: _ClassVar[int]
    incident: str
    namespace: str
    object: str
    contains: str
    warnings_only: bool
    def __init__(self, incident: _Optional[str] = ..., namespace: _Optional[str] = ..., object: _Optional[str] = ..., contains: _Optional[str] = ..., warnings_only: _Optional[bool] = ...) -> None: ...

class EventsResponse(_message.Message):
    __slots__ = ("result",)
    RESULT_FIELD_NUMBER: _ClassVar[int]
    result: Result
    def __init__(self, result: _Optional[_Union[Result, _Mapping[_Any, _Any]]] = ...) -> None: ...

class ObjectsRequest(_message.Message):
    __slots__ = ("incident", "kind", "namespace", "name")
    INCIDENT_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    NAMESPACE_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    incident: str
    kind: str
    namespace: str
    name: str
    def __init__(self, incident: _Optional[str] = ..., kind: _Optional[str] = ..., namespace: _Optional[str] = ..., name: _Optional[str] = ...) -> None: ...

class ObjectsResponse(_message.Message):
    __slots__ = ("result",)
    RESULT_FIELD_NUMBER: _ClassVar[int]
    result: Result
    def __init__(self, result: _Optional[_Union[Result, _Mapping[_Any, _Any]]] = ...) -> None: ...

class ObjectRequest(_message.Message):
    __slots__ = ("incident", "kind", "namespace", "name")
    INCIDENT_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    NAMESPACE_FIELD_NUMBER: _ClassVar[int]
    NAME_FIELD_NUMBER: _ClassVar[int]
    incident: str
    kind: str
    namespace: str
    name: str
    def __init__(self, incident: _Optional[str] = ..., kind: _Optional[str] = ..., namespace: _Optional[str] = ..., name: _Optional[str] = ...) -> None: ...

class ObjectResponse(_message.Message):
    __slots__ = ("result",)
    RESULT_FIELD_NUMBER: _ClassVar[int]
    result: Result
    def __init__(self, result: _Optional[_Union[Result, _Mapping[_Any, _Any]]] = ...) -> None: ...

class ChangesRequest(_message.Message):
    __slots__ = ("incident", "namespace")
    INCIDENT_FIELD_NUMBER: _ClassVar[int]
    NAMESPACE_FIELD_NUMBER: _ClassVar[int]
    incident: str
    namespace: str
    def __init__(self, incident: _Optional[str] = ..., namespace: _Optional[str] = ...) -> None: ...

class ChangesResponse(_message.Message):
    __slots__ = ("result",)
    RESULT_FIELD_NUMBER: _ClassVar[int]
    result: Result
    def __init__(self, result: _Optional[_Union[Result, _Mapping[_Any, _Any]]] = ...) -> None: ...

class LogsRequest(_message.Message):
    __slots__ = ("incident", "service", "pod", "contains", "errors_only")
    INCIDENT_FIELD_NUMBER: _ClassVar[int]
    SERVICE_FIELD_NUMBER: _ClassVar[int]
    POD_FIELD_NUMBER: _ClassVar[int]
    CONTAINS_FIELD_NUMBER: _ClassVar[int]
    ERRORS_ONLY_FIELD_NUMBER: _ClassVar[int]
    incident: str
    service: str
    pod: str
    contains: str
    errors_only: bool
    def __init__(self, incident: _Optional[str] = ..., service: _Optional[str] = ..., pod: _Optional[str] = ..., contains: _Optional[str] = ..., errors_only: _Optional[bool] = ...) -> None: ...

class LogsResponse(_message.Message):
    __slots__ = ("result",)
    RESULT_FIELD_NUMBER: _ClassVar[int]
    result: Result
    def __init__(self, result: _Optional[_Union[Result, _Mapping[_Any, _Any]]] = ...) -> None: ...

class TracesRequest(_message.Message):
    __slots__ = ("incident", "service", "errors_only")
    INCIDENT_FIELD_NUMBER: _ClassVar[int]
    SERVICE_FIELD_NUMBER: _ClassVar[int]
    ERRORS_ONLY_FIELD_NUMBER: _ClassVar[int]
    incident: str
    service: str
    errors_only: bool
    def __init__(self, incident: _Optional[str] = ..., service: _Optional[str] = ..., errors_only: _Optional[bool] = ...) -> None: ...

class TracesResponse(_message.Message):
    __slots__ = ("result",)
    RESULT_FIELD_NUMBER: _ClassVar[int]
    result: Result
    def __init__(self, result: _Optional[_Union[Result, _Mapping[_Any, _Any]]] = ...) -> None: ...

class ServiceMapRequest(_message.Message):
    __slots__ = ("incident",)
    INCIDENT_FIELD_NUMBER: _ClassVar[int]
    incident: str
    def __init__(self, incident: _Optional[str] = ...) -> None: ...

class ServiceMapResponse(_message.Message):
    __slots__ = ("result", "calls")
    RESULT_FIELD_NUMBER: _ClassVar[int]
    CALLS_FIELD_NUMBER: _ClassVar[int]
    result: Result
    calls: _containers.RepeatedCompositeFieldContainer[ServiceCall]
    def __init__(self, result: _Optional[_Union[Result, _Mapping[_Any, _Any]]] = ..., calls: _Optional[_Iterable[_Union[ServiceCall, _Mapping[_Any, _Any]]]] = ...) -> None: ...

class ServiceCall(_message.Message):
    __slots__ = ("caller", "callee", "calls", "errors", "p95_ms")
    CALLER_FIELD_NUMBER: _ClassVar[int]
    CALLEE_FIELD_NUMBER: _ClassVar[int]
    CALLS_FIELD_NUMBER: _ClassVar[int]
    ERRORS_FIELD_NUMBER: _ClassVar[int]
    P95_MS_FIELD_NUMBER: _ClassVar[int]
    caller: str
    callee: str
    calls: int
    errors: int
    p95_ms: float
    def __init__(self, caller: _Optional[str] = ..., callee: _Optional[str] = ..., calls: _Optional[int] = ..., errors: _Optional[int] = ..., p95_ms: _Optional[float] = ...) -> None: ...

class MetricsRequest(_message.Message):
    __slots__ = ("incident", "subject", "metric")
    INCIDENT_FIELD_NUMBER: _ClassVar[int]
    SUBJECT_FIELD_NUMBER: _ClassVar[int]
    METRIC_FIELD_NUMBER: _ClassVar[int]
    incident: str
    subject: str
    metric: str
    def __init__(self, incident: _Optional[str] = ..., subject: _Optional[str] = ..., metric: _Optional[str] = ...) -> None: ...

class MetricsResponse(_message.Message):
    __slots__ = ("result",)
    RESULT_FIELD_NUMBER: _ClassVar[int]
    result: Result
    def __init__(self, result: _Optional[_Union[Result, _Mapping[_Any, _Any]]] = ...) -> None: ...

class GetEvidenceRequest(_message.Message):
    __slots__ = ("incident", "ids")
    INCIDENT_FIELD_NUMBER: _ClassVar[int]
    IDS_FIELD_NUMBER: _ClassVar[int]
    incident: str
    ids: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, incident: _Optional[str] = ..., ids: _Optional[_Iterable[str]] = ...) -> None: ...

class GetEvidenceResponse(_message.Message):
    __slots__ = ("items", "missing")
    ITEMS_FIELD_NUMBER: _ClassVar[int]
    MISSING_FIELD_NUMBER: _ClassVar[int]
    items: _containers.RepeatedCompositeFieldContainer[Item]
    missing: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, items: _Optional[_Iterable[_Union[Item, _Mapping[_Any, _Any]]]] = ..., missing: _Optional[_Iterable[str]] = ...) -> None: ...
