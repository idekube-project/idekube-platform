from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class Phase(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PHASE_UNSPECIFIED: _ClassVar[Phase]
    PHASE_PENDING: _ClassVar[Phase]
    PHASE_READY: _ClassVar[Phase]
    PHASE_STOPPED: _ClassVar[Phase]
    PHASE_FAILED: _ClassVar[Phase]
    PHASE_ABSENT: _ClassVar[Phase]
PHASE_UNSPECIFIED: Phase
PHASE_PENDING: Phase
PHASE_READY: Phase
PHASE_STOPPED: Phase
PHASE_FAILED: Phase
PHASE_ABSENT: Phase

class Mount(_message.Message):
    __slots__ = ("volume_id", "path")
    VOLUME_ID_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    volume_id: str
    path: str
    def __init__(self, volume_id: _Optional[str] = ..., path: _Optional[str] = ...) -> None: ...

class WorkspaceSpec(_message.Message):
    __slots__ = ("id", "running", "image", "port", "command", "args", "env", "cpu_m", "memory_mb", "gpu", "gpu_resource", "runtime_class", "mounts", "host", "labels", "signin_url", "public_paths")
    class EnvEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    class LabelsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    ID_FIELD_NUMBER: _ClassVar[int]
    RUNNING_FIELD_NUMBER: _ClassVar[int]
    IMAGE_FIELD_NUMBER: _ClassVar[int]
    PORT_FIELD_NUMBER: _ClassVar[int]
    COMMAND_FIELD_NUMBER: _ClassVar[int]
    ARGS_FIELD_NUMBER: _ClassVar[int]
    ENV_FIELD_NUMBER: _ClassVar[int]
    CPU_M_FIELD_NUMBER: _ClassVar[int]
    MEMORY_MB_FIELD_NUMBER: _ClassVar[int]
    GPU_FIELD_NUMBER: _ClassVar[int]
    GPU_RESOURCE_FIELD_NUMBER: _ClassVar[int]
    RUNTIME_CLASS_FIELD_NUMBER: _ClassVar[int]
    MOUNTS_FIELD_NUMBER: _ClassVar[int]
    HOST_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    SIGNIN_URL_FIELD_NUMBER: _ClassVar[int]
    PUBLIC_PATHS_FIELD_NUMBER: _ClassVar[int]
    id: str
    running: bool
    image: str
    port: int
    command: _containers.RepeatedScalarFieldContainer[str]
    args: _containers.RepeatedScalarFieldContainer[str]
    env: _containers.ScalarMap[str, str]
    cpu_m: int
    memory_mb: int
    gpu: int
    gpu_resource: str
    runtime_class: str
    mounts: _containers.RepeatedCompositeFieldContainer[Mount]
    host: str
    labels: _containers.ScalarMap[str, str]
    signin_url: str
    public_paths: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, id: _Optional[str] = ..., running: _Optional[bool] = ..., image: _Optional[str] = ..., port: _Optional[int] = ..., command: _Optional[_Iterable[str]] = ..., args: _Optional[_Iterable[str]] = ..., env: _Optional[_Mapping[str, str]] = ..., cpu_m: _Optional[int] = ..., memory_mb: _Optional[int] = ..., gpu: _Optional[int] = ..., gpu_resource: _Optional[str] = ..., runtime_class: _Optional[str] = ..., mounts: _Optional[_Iterable[_Union[Mount, _Mapping]]] = ..., host: _Optional[str] = ..., labels: _Optional[_Mapping[str, str]] = ..., signin_url: _Optional[str] = ..., public_paths: _Optional[_Iterable[str]] = ...) -> None: ...

class VolumeSpec(_message.Message):
    __slots__ = ("id", "size_mb", "storage_class")
    ID_FIELD_NUMBER: _ClassVar[int]
    SIZE_MB_FIELD_NUMBER: _ClassVar[int]
    STORAGE_CLASS_FIELD_NUMBER: _ClassVar[int]
    id: str
    size_mb: int
    storage_class: str
    def __init__(self, id: _Optional[str] = ..., size_mb: _Optional[int] = ..., storage_class: _Optional[str] = ...) -> None: ...

class Observation(_message.Message):
    __slots__ = ("phase", "message")
    PHASE_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    phase: Phase
    message: str
    def __init__(self, phase: _Optional[_Union[Phase, str]] = ..., message: _Optional[str] = ...) -> None: ...

class Command(_message.Message):
    __slots__ = ("id", "apply_workspace", "delete_workspace", "apply_volume", "delete_volume")
    ID_FIELD_NUMBER: _ClassVar[int]
    APPLY_WORKSPACE_FIELD_NUMBER: _ClassVar[int]
    DELETE_WORKSPACE_FIELD_NUMBER: _ClassVar[int]
    APPLY_VOLUME_FIELD_NUMBER: _ClassVar[int]
    DELETE_VOLUME_FIELD_NUMBER: _ClassVar[int]
    id: str
    apply_workspace: WorkspaceSpec
    delete_workspace: str
    apply_volume: VolumeSpec
    delete_volume: str
    def __init__(self, id: _Optional[str] = ..., apply_workspace: _Optional[_Union[WorkspaceSpec, _Mapping]] = ..., delete_workspace: _Optional[str] = ..., apply_volume: _Optional[_Union[VolumeSpec, _Mapping]] = ..., delete_volume: _Optional[str] = ...) -> None: ...

class Result(_message.Message):
    __slots__ = ("id", "observation", "error")
    ID_FIELD_NUMBER: _ClassVar[int]
    OBSERVATION_FIELD_NUMBER: _ClassVar[int]
    ERROR_FIELD_NUMBER: _ClassVar[int]
    id: str
    observation: Observation
    error: str
    def __init__(self, id: _Optional[str] = ..., observation: _Optional[_Union[Observation, _Mapping]] = ..., error: _Optional[str] = ...) -> None: ...
