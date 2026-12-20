from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class Role(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    ROLE_UNSPECIFIED: _ClassVar[Role]
    ROLE_SYSTEM: _ClassVar[Role]
    ROLE_USER: _ClassVar[Role]
    ROLE_ASSISTANT: _ClassVar[Role]

class FinishReason(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    FINISH_REASON_UNSPECIFIED: _ClassVar[FinishReason]
    FINISH_REASON_STOP: _ClassVar[FinishReason]
    FINISH_REASON_LENGTH: _ClassVar[FinishReason]
    FINISH_REASON_CONTENT_FILTER: _ClassVar[FinishReason]
    FINISH_REASON_OTHER: _ClassVar[FinishReason]

class ActionStatus(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    ACTION_STATUS_UNSPECIFIED: _ClassVar[ActionStatus]
    ACTION_STATUS_REFUSED: _ClassVar[ActionStatus]
    ACTION_STATUS_AWAITING_APPROVAL: _ClassVar[ActionStatus]
    ACTION_STATUS_REJECTED: _ClassVar[ActionStatus]
    ACTION_STATUS_EXPIRED: _ClassVar[ActionStatus]
    ACTION_STATUS_RUNNING: _ClassVar[ActionStatus]
    ACTION_STATUS_DONE: _ClassVar[ActionStatus]
    ACTION_STATUS_FAILED: _ClassVar[ActionStatus]
    ACTION_STATUS_UNKNOWN: _ClassVar[ActionStatus]

class FindTools(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    FIND_TOOLS_UNSPECIFIED: _ClassVar[FindTools]
    FIND_TOOLS_ALWAYS: _ClassVar[FindTools]
    FIND_TOOLS_WHEN_THERE_ARE_MANY: _ClassVar[FindTools]
    FIND_TOOLS_NEVER: _ClassVar[FindTools]

class Effect(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    EFFECT_UNSPECIFIED: _ClassVar[Effect]
    EFFECT_FILES: _ClassVar[Effect]
    EFFECT_NETWORK: _ClassVar[Effect]
    EFFECT_SCREEN: _ClassVar[Effect]
    EFFECT_COMMANDS: _ClassVar[Effect]
    EFFECT_MONEY: _ClassVar[Effect]
    EFFECT_MESSAGES: _ClassVar[Effect]
    EFFECT_MCP: _ClassVar[Effect]

class PlanTaskStatus(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PLAN_TASK_STATUS_UNSPECIFIED: _ClassVar[PlanTaskStatus]
    PLAN_TASK_STATUS_WAITING: _ClassVar[PlanTaskStatus]
    PLAN_TASK_STATUS_WORKING: _ClassVar[PlanTaskStatus]
    PLAN_TASK_STATUS_DONE: _ClassVar[PlanTaskStatus]
    PLAN_TASK_STATUS_FAILED: _ClassVar[PlanTaskStatus]
    PLAN_TASK_STATUS_NEEDS_DECISION: _ClassVar[PlanTaskStatus]
    PLAN_TASK_STATUS_SKIPPED: _ClassVar[PlanTaskStatus]

class ProgressKind(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PROGRESS_KIND_UNSPECIFIED: _ClassVar[ProgressKind]
    PROGRESS_KIND_CREW_AGENT_STARTED: _ClassVar[ProgressKind]
    PROGRESS_KIND_CREW_AGENT_FINISHED: _ClassVar[ProgressKind]
    PROGRESS_KIND_CREW_AGENT_FAILED: _ClassVar[ProgressKind]
    PROGRESS_KIND_CREW_AGENT_CANCELLED: _ClassVar[ProgressKind]
    PROGRESS_KIND_TOOL_STARTED: _ClassVar[ProgressKind]
    PROGRESS_KIND_TOOL_FINISHED: _ClassVar[ProgressKind]
    PROGRESS_KIND_MESSAGE_RECEIVED: _ClassVar[ProgressKind]
    PROGRESS_KIND_MESSAGE_REFUSED: _ClassVar[ProgressKind]
    PROGRESS_KIND_SYSTEM_ASKING: _ClassVar[ProgressKind]
    PROGRESS_KIND_FILE_CHANGED: _ClassVar[ProgressKind]
    PROGRESS_KIND_COMMAND_RAN: _ClassVar[ProgressKind]
    PROGRESS_KIND_WAITING: _ClassVar[ProgressKind]
    PROGRESS_KIND_SERVICE_UNAVAILABLE: _ClassVar[ProgressKind]
    PROGRESS_KIND_WORKING_IN_PARTS: _ClassVar[ProgressKind]
    PROGRESS_KIND_LOOKING_FOR_TOOLS: _ClassVar[ProgressKind]
    PROGRESS_KIND_SERVICE_CAN_BE_CONNECTED: _ClassVar[ProgressKind]

class CrewAgentOutcome(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    CREW_AGENT_OUTCOME_UNSPECIFIED: _ClassVar[CrewAgentOutcome]
    CREW_AGENT_OUTCOME_COMPLETED: _ClassVar[CrewAgentOutcome]
    CREW_AGENT_OUTCOME_FAILED: _ClassVar[CrewAgentOutcome]
    CREW_AGENT_OUTCOME_CANCELLED: _ClassVar[CrewAgentOutcome]
ROLE_UNSPECIFIED: Role
ROLE_SYSTEM: Role
ROLE_USER: Role
ROLE_ASSISTANT: Role
FINISH_REASON_UNSPECIFIED: FinishReason
FINISH_REASON_STOP: FinishReason
FINISH_REASON_LENGTH: FinishReason
FINISH_REASON_CONTENT_FILTER: FinishReason
FINISH_REASON_OTHER: FinishReason
ACTION_STATUS_UNSPECIFIED: ActionStatus
ACTION_STATUS_REFUSED: ActionStatus
ACTION_STATUS_AWAITING_APPROVAL: ActionStatus
ACTION_STATUS_REJECTED: ActionStatus
ACTION_STATUS_EXPIRED: ActionStatus
ACTION_STATUS_RUNNING: ActionStatus
ACTION_STATUS_DONE: ActionStatus
ACTION_STATUS_FAILED: ActionStatus
ACTION_STATUS_UNKNOWN: ActionStatus
FIND_TOOLS_UNSPECIFIED: FindTools
FIND_TOOLS_ALWAYS: FindTools
FIND_TOOLS_WHEN_THERE_ARE_MANY: FindTools
FIND_TOOLS_NEVER: FindTools
EFFECT_UNSPECIFIED: Effect
EFFECT_FILES: Effect
EFFECT_NETWORK: Effect
EFFECT_SCREEN: Effect
EFFECT_COMMANDS: Effect
EFFECT_MONEY: Effect
EFFECT_MESSAGES: Effect
EFFECT_MCP: Effect
PLAN_TASK_STATUS_UNSPECIFIED: PlanTaskStatus
PLAN_TASK_STATUS_WAITING: PlanTaskStatus
PLAN_TASK_STATUS_WORKING: PlanTaskStatus
PLAN_TASK_STATUS_DONE: PlanTaskStatus
PLAN_TASK_STATUS_FAILED: PlanTaskStatus
PLAN_TASK_STATUS_NEEDS_DECISION: PlanTaskStatus
PLAN_TASK_STATUS_SKIPPED: PlanTaskStatus
PROGRESS_KIND_UNSPECIFIED: ProgressKind
PROGRESS_KIND_CREW_AGENT_STARTED: ProgressKind
PROGRESS_KIND_CREW_AGENT_FINISHED: ProgressKind
PROGRESS_KIND_CREW_AGENT_FAILED: ProgressKind
PROGRESS_KIND_CREW_AGENT_CANCELLED: ProgressKind
PROGRESS_KIND_TOOL_STARTED: ProgressKind
PROGRESS_KIND_TOOL_FINISHED: ProgressKind
PROGRESS_KIND_MESSAGE_RECEIVED: ProgressKind
PROGRESS_KIND_MESSAGE_REFUSED: ProgressKind
PROGRESS_KIND_SYSTEM_ASKING: ProgressKind
PROGRESS_KIND_FILE_CHANGED: ProgressKind
PROGRESS_KIND_COMMAND_RAN: ProgressKind
PROGRESS_KIND_WAITING: ProgressKind
PROGRESS_KIND_SERVICE_UNAVAILABLE: ProgressKind
PROGRESS_KIND_WORKING_IN_PARTS: ProgressKind
PROGRESS_KIND_LOOKING_FOR_TOOLS: ProgressKind
PROGRESS_KIND_SERVICE_CAN_BE_CONNECTED: ProgressKind
CREW_AGENT_OUTCOME_UNSPECIFIED: CrewAgentOutcome
CREW_AGENT_OUTCOME_COMPLETED: CrewAgentOutcome
CREW_AGENT_OUTCOME_FAILED: CrewAgentOutcome
CREW_AGENT_OUTCOME_CANCELLED: CrewAgentOutcome

class HelloRequest(_message.Message):
    __slots__ = ("sdk", "sdk_version", "protocol_versions")
    SDK_FIELD_NUMBER: _ClassVar[int]
    SDK_VERSION_FIELD_NUMBER: _ClassVar[int]
    PROTOCOL_VERSIONS_FIELD_NUMBER: _ClassVar[int]
    sdk: str
    sdk_version: str
    protocol_versions: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, sdk: _Optional[str] = ..., sdk_version: _Optional[str] = ..., protocol_versions: _Optional[_Iterable[str]] = ...) -> None: ...

class HelloResponse(_message.Message):
    __slots__ = ("engine_version", "protocol_version")
    ENGINE_VERSION_FIELD_NUMBER: _ClassVar[int]
    PROTOCOL_VERSION_FIELD_NUMBER: _ClassVar[int]
    engine_version: str
    protocol_version: str
    def __init__(self, engine_version: _Optional[str] = ..., protocol_version: _Optional[str] = ...) -> None: ...

class Image(_message.Message):
    __slots__ = ("media_type", "data")
    MEDIA_TYPE_FIELD_NUMBER: _ClassVar[int]
    DATA_FIELD_NUMBER: _ClassVar[int]
    media_type: str
    data: bytes
    def __init__(self, media_type: _Optional[str] = ..., data: _Optional[bytes] = ...) -> None: ...

class ContentPart(_message.Message):
    __slots__ = ("text", "image")
    TEXT_FIELD_NUMBER: _ClassVar[int]
    IMAGE_FIELD_NUMBER: _ClassVar[int]
    text: str
    image: Image
    def __init__(self, text: _Optional[str] = ..., image: _Optional[_Union[Image, _Mapping]] = ...) -> None: ...

class Message(_message.Message):
    __slots__ = ("role", "content")
    ROLE_FIELD_NUMBER: _ClassVar[int]
    CONTENT_FIELD_NUMBER: _ClassVar[int]
    role: Role
    content: _containers.RepeatedCompositeFieldContainer[ContentPart]
    def __init__(self, role: _Optional[_Union[Role, str]] = ..., content: _Optional[_Iterable[_Union[ContentPart, _Mapping]]] = ...) -> None: ...

class FallbackModels(_message.Message):
    __slots__ = ("models",)
    MODELS_FIELD_NUMBER: _ClassVar[int]
    models: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, models: _Optional[_Iterable[str]] = ...) -> None: ...

class CallLabels(_message.Message):
    __slots__ = ("user", "thread", "agent", "run")
    USER_FIELD_NUMBER: _ClassVar[int]
    THREAD_FIELD_NUMBER: _ClassVar[int]
    AGENT_FIELD_NUMBER: _ClassVar[int]
    RUN_FIELD_NUMBER: _ClassVar[int]
    user: str
    thread: str
    agent: str
    run: str
    def __init__(self, user: _Optional[str] = ..., thread: _Optional[str] = ..., agent: _Optional[str] = ..., run: _Optional[str] = ...) -> None: ...

class ChatRequest(_message.Message):
    __slots__ = ("model", "messages", "max_tokens", "temperature", "stop", "fallback_models", "allow_downgrade", "labels")
    MODEL_FIELD_NUMBER: _ClassVar[int]
    MESSAGES_FIELD_NUMBER: _ClassVar[int]
    MAX_TOKENS_FIELD_NUMBER: _ClassVar[int]
    TEMPERATURE_FIELD_NUMBER: _ClassVar[int]
    STOP_FIELD_NUMBER: _ClassVar[int]
    FALLBACK_MODELS_FIELD_NUMBER: _ClassVar[int]
    ALLOW_DOWNGRADE_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    model: str
    messages: _containers.RepeatedCompositeFieldContainer[Message]
    max_tokens: int
    temperature: float
    stop: _containers.RepeatedScalarFieldContainer[str]
    fallback_models: FallbackModels
    allow_downgrade: bool
    labels: CallLabels
    def __init__(self, model: _Optional[str] = ..., messages: _Optional[_Iterable[_Union[Message, _Mapping]]] = ..., max_tokens: _Optional[int] = ..., temperature: _Optional[float] = ..., stop: _Optional[_Iterable[str]] = ..., fallback_models: _Optional[_Union[FallbackModels, _Mapping]] = ..., allow_downgrade: _Optional[bool] = ..., labels: _Optional[_Union[CallLabels, _Mapping]] = ...) -> None: ...

class Usage(_message.Message):
    __slots__ = ("input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens")
    INPUT_TOKENS_FIELD_NUMBER: _ClassVar[int]
    OUTPUT_TOKENS_FIELD_NUMBER: _ClassVar[int]
    CACHE_READ_TOKENS_FIELD_NUMBER: _ClassVar[int]
    CACHE_WRITE_TOKENS_FIELD_NUMBER: _ClassVar[int]
    input_tokens: int
    output_tokens: int
    cache_read_tokens: int
    cache_write_tokens: int
    def __init__(self, input_tokens: _Optional[int] = ..., output_tokens: _Optional[int] = ..., cache_read_tokens: _Optional[int] = ..., cache_write_tokens: _Optional[int] = ...) -> None: ...

class ChatResponse(_message.Message):
    __slots__ = ("id", "model", "provider", "text", "finish_reason", "usage", "fallback", "downgraded", "served_model")
    ID_FIELD_NUMBER: _ClassVar[int]
    MODEL_FIELD_NUMBER: _ClassVar[int]
    PROVIDER_FIELD_NUMBER: _ClassVar[int]
    TEXT_FIELD_NUMBER: _ClassVar[int]
    FINISH_REASON_FIELD_NUMBER: _ClassVar[int]
    USAGE_FIELD_NUMBER: _ClassVar[int]
    FALLBACK_FIELD_NUMBER: _ClassVar[int]
    DOWNGRADED_FIELD_NUMBER: _ClassVar[int]
    SERVED_MODEL_FIELD_NUMBER: _ClassVar[int]
    id: str
    model: str
    provider: str
    text: str
    finish_reason: FinishReason
    usage: Usage
    fallback: bool
    downgraded: bool
    served_model: str
    def __init__(self, id: _Optional[str] = ..., model: _Optional[str] = ..., provider: _Optional[str] = ..., text: _Optional[str] = ..., finish_reason: _Optional[_Union[FinishReason, str]] = ..., usage: _Optional[_Union[Usage, _Mapping]] = ..., fallback: _Optional[bool] = ..., downgraded: _Optional[bool] = ..., served_model: _Optional[str] = ...) -> None: ...

class ChatStarted(_message.Message):
    __slots__ = ("id", "model", "provider", "fallback", "downgraded")
    ID_FIELD_NUMBER: _ClassVar[int]
    MODEL_FIELD_NUMBER: _ClassVar[int]
    PROVIDER_FIELD_NUMBER: _ClassVar[int]
    FALLBACK_FIELD_NUMBER: _ClassVar[int]
    DOWNGRADED_FIELD_NUMBER: _ClassVar[int]
    id: str
    model: str
    provider: str
    fallback: bool
    downgraded: bool
    def __init__(self, id: _Optional[str] = ..., model: _Optional[str] = ..., provider: _Optional[str] = ..., fallback: _Optional[bool] = ..., downgraded: _Optional[bool] = ...) -> None: ...

class TextDelta(_message.Message):
    __slots__ = ("text",)
    TEXT_FIELD_NUMBER: _ClassVar[int]
    text: str
    def __init__(self, text: _Optional[str] = ...) -> None: ...

class ChatCompleted(_message.Message):
    __slots__ = ("finish_reason", "usage", "served_model")
    FINISH_REASON_FIELD_NUMBER: _ClassVar[int]
    USAGE_FIELD_NUMBER: _ClassVar[int]
    SERVED_MODEL_FIELD_NUMBER: _ClassVar[int]
    finish_reason: FinishReason
    usage: Usage
    served_model: str
    def __init__(self, finish_reason: _Optional[_Union[FinishReason, str]] = ..., usage: _Optional[_Union[Usage, _Mapping]] = ..., served_model: _Optional[str] = ...) -> None: ...

class ChatEvent(_message.Message):
    __slots__ = ("started", "text", "completed")
    STARTED_FIELD_NUMBER: _ClassVar[int]
    TEXT_FIELD_NUMBER: _ClassVar[int]
    COMPLETED_FIELD_NUMBER: _ClassVar[int]
    started: ChatStarted
    text: TextDelta
    completed: ChatCompleted
    def __init__(self, started: _Optional[_Union[ChatStarted, _Mapping]] = ..., text: _Optional[_Union[TextDelta, _Mapping]] = ..., completed: _Optional[_Union[ChatCompleted, _Mapping]] = ...) -> None: ...

class ListModelsRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class ModelInfo(_message.Message):
    __slots__ = ("model", "tier", "context_window", "max_output_tokens", "inputs", "usable", "kind", "voices", "formats")
    MODEL_FIELD_NUMBER: _ClassVar[int]
    TIER_FIELD_NUMBER: _ClassVar[int]
    CONTEXT_WINDOW_FIELD_NUMBER: _ClassVar[int]
    MAX_OUTPUT_TOKENS_FIELD_NUMBER: _ClassVar[int]
    INPUTS_FIELD_NUMBER: _ClassVar[int]
    USABLE_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    VOICES_FIELD_NUMBER: _ClassVar[int]
    FORMATS_FIELD_NUMBER: _ClassVar[int]
    model: str
    tier: str
    context_window: int
    max_output_tokens: int
    inputs: _containers.RepeatedScalarFieldContainer[str]
    usable: bool
    kind: str
    voices: _containers.RepeatedScalarFieldContainer[str]
    formats: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, model: _Optional[str] = ..., tier: _Optional[str] = ..., context_window: _Optional[int] = ..., max_output_tokens: _Optional[int] = ..., inputs: _Optional[_Iterable[str]] = ..., usable: _Optional[bool] = ..., kind: _Optional[str] = ..., voices: _Optional[_Iterable[str]] = ..., formats: _Optional[_Iterable[str]] = ...) -> None: ...

class ListModelsResponse(_message.Message):
    __slots__ = ("models", "named_voices")
    MODELS_FIELD_NUMBER: _ClassVar[int]
    NAMED_VOICES_FIELD_NUMBER: _ClassVar[int]
    models: _containers.RepeatedCompositeFieldContainer[ModelInfo]
    named_voices: _containers.RepeatedCompositeFieldContainer[NamedVoice]
    def __init__(self, models: _Optional[_Iterable[_Union[ModelInfo, _Mapping]]] = ..., named_voices: _Optional[_Iterable[_Union[NamedVoice, _Mapping]]] = ...) -> None: ...

class NamedVoice(_message.Message):
    __slots__ = ("name", "voices")
    NAME_FIELD_NUMBER: _ClassVar[int]
    VOICES_FIELD_NUMBER: _ClassVar[int]
    name: str
    voices: _containers.RepeatedCompositeFieldContainer[VoiceChoice]
    def __init__(self, name: _Optional[str] = ..., voices: _Optional[_Iterable[_Union[VoiceChoice, _Mapping]]] = ...) -> None: ...

class TranscribeRequest(_message.Message):
    __slots__ = ("model", "audio", "media_type", "language", "labels")
    MODEL_FIELD_NUMBER: _ClassVar[int]
    AUDIO_FIELD_NUMBER: _ClassVar[int]
    MEDIA_TYPE_FIELD_NUMBER: _ClassVar[int]
    LANGUAGE_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    model: str
    audio: bytes
    media_type: str
    language: str
    labels: CallLabels
    def __init__(self, model: _Optional[str] = ..., audio: _Optional[bytes] = ..., media_type: _Optional[str] = ..., language: _Optional[str] = ..., labels: _Optional[_Union[CallLabels, _Mapping]] = ...) -> None: ...

class TranscribeResponse(_message.Message):
    __slots__ = ("id", "model", "provider", "text", "language", "duration_seconds", "fallback")
    ID_FIELD_NUMBER: _ClassVar[int]
    MODEL_FIELD_NUMBER: _ClassVar[int]
    PROVIDER_FIELD_NUMBER: _ClassVar[int]
    TEXT_FIELD_NUMBER: _ClassVar[int]
    LANGUAGE_FIELD_NUMBER: _ClassVar[int]
    DURATION_SECONDS_FIELD_NUMBER: _ClassVar[int]
    FALLBACK_FIELD_NUMBER: _ClassVar[int]
    id: str
    model: str
    provider: str
    text: str
    language: str
    duration_seconds: float
    fallback: bool
    def __init__(self, id: _Optional[str] = ..., model: _Optional[str] = ..., provider: _Optional[str] = ..., text: _Optional[str] = ..., language: _Optional[str] = ..., duration_seconds: _Optional[float] = ..., fallback: _Optional[bool] = ...) -> None: ...

class SpeakRequest(_message.Message):
    __slots__ = ("model", "text", "voice", "format", "labels", "voices", "choices")
    MODEL_FIELD_NUMBER: _ClassVar[int]
    TEXT_FIELD_NUMBER: _ClassVar[int]
    VOICE_FIELD_NUMBER: _ClassVar[int]
    FORMAT_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    VOICES_FIELD_NUMBER: _ClassVar[int]
    CHOICES_FIELD_NUMBER: _ClassVar[int]
    model: str
    text: str
    voice: str
    format: str
    labels: CallLabels
    voices: _containers.RepeatedScalarFieldContainer[str]
    choices: _containers.RepeatedCompositeFieldContainer[VoiceChoice]
    def __init__(self, model: _Optional[str] = ..., text: _Optional[str] = ..., voice: _Optional[str] = ..., format: _Optional[str] = ..., labels: _Optional[_Union[CallLabels, _Mapping]] = ..., voices: _Optional[_Iterable[str]] = ..., choices: _Optional[_Iterable[_Union[VoiceChoice, _Mapping]]] = ...) -> None: ...

class VoiceChoice(_message.Message):
    __slots__ = ("model", "voice")
    MODEL_FIELD_NUMBER: _ClassVar[int]
    VOICE_FIELD_NUMBER: _ClassVar[int]
    model: str
    voice: str
    def __init__(self, model: _Optional[str] = ..., voice: _Optional[str] = ...) -> None: ...

class SpeakResponse(_message.Message):
    __slots__ = ("id", "model", "provider", "voice", "audio", "media_type", "fallback")
    ID_FIELD_NUMBER: _ClassVar[int]
    MODEL_FIELD_NUMBER: _ClassVar[int]
    PROVIDER_FIELD_NUMBER: _ClassVar[int]
    VOICE_FIELD_NUMBER: _ClassVar[int]
    AUDIO_FIELD_NUMBER: _ClassVar[int]
    MEDIA_TYPE_FIELD_NUMBER: _ClassVar[int]
    FALLBACK_FIELD_NUMBER: _ClassVar[int]
    id: str
    model: str
    provider: str
    voice: str
    audio: bytes
    media_type: str
    fallback: bool
    def __init__(self, id: _Optional[str] = ..., model: _Optional[str] = ..., provider: _Optional[str] = ..., voice: _Optional[str] = ..., audio: _Optional[bytes] = ..., media_type: _Optional[str] = ..., fallback: _Optional[bool] = ...) -> None: ...

class StatusRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class StatusResponse(_message.Message):
    __slots__ = ("engine_version", "listen", "providers", "known_providers", "started_at_unix", "pid", "modules", "drivers")
    ENGINE_VERSION_FIELD_NUMBER: _ClassVar[int]
    LISTEN_FIELD_NUMBER: _ClassVar[int]
    PROVIDERS_FIELD_NUMBER: _ClassVar[int]
    KNOWN_PROVIDERS_FIELD_NUMBER: _ClassVar[int]
    STARTED_AT_UNIX_FIELD_NUMBER: _ClassVar[int]
    PID_FIELD_NUMBER: _ClassVar[int]
    MODULES_FIELD_NUMBER: _ClassVar[int]
    DRIVERS_FIELD_NUMBER: _ClassVar[int]
    engine_version: str
    listen: str
    providers: _containers.RepeatedScalarFieldContainer[str]
    known_providers: _containers.RepeatedScalarFieldContainer[str]
    started_at_unix: int
    pid: int
    modules: _containers.RepeatedCompositeFieldContainer[ModuleStatus]
    drivers: _containers.RepeatedCompositeFieldContainer[DriverStatus]
    def __init__(self, engine_version: _Optional[str] = ..., listen: _Optional[str] = ..., providers: _Optional[_Iterable[str]] = ..., known_providers: _Optional[_Iterable[str]] = ..., started_at_unix: _Optional[int] = ..., pid: _Optional[int] = ..., modules: _Optional[_Iterable[_Union[ModuleStatus, _Mapping]]] = ..., drivers: _Optional[_Iterable[_Union[DriverStatus, _Mapping]]] = ...) -> None: ...

class ModuleStatus(_message.Message):
    __slots__ = ("name", "state", "reason")
    NAME_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    name: str
    state: str
    reason: str
    def __init__(self, name: _Optional[str] = ..., state: _Optional[str] = ..., reason: _Optional[str] = ...) -> None: ...

class DriverStatus(_message.Message):
    __slots__ = ("name", "kind", "state", "reason", "version", "restarts")
    NAME_FIELD_NUMBER: _ClassVar[int]
    KIND_FIELD_NUMBER: _ClassVar[int]
    STATE_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    VERSION_FIELD_NUMBER: _ClassVar[int]
    RESTARTS_FIELD_NUMBER: _ClassVar[int]
    name: str
    kind: str
    state: str
    reason: str
    version: str
    restarts: int
    def __init__(self, name: _Optional[str] = ..., kind: _Optional[str] = ..., state: _Optional[str] = ..., reason: _Optional[str] = ..., version: _Optional[str] = ..., restarts: _Optional[int] = ...) -> None: ...

class ForgetThreadRequest(_message.Message):
    __slots__ = ("agent", "thread")
    AGENT_FIELD_NUMBER: _ClassVar[int]
    THREAD_FIELD_NUMBER: _ClassVar[int]
    agent: str
    thread: str
    def __init__(self, agent: _Optional[str] = ..., thread: _Optional[str] = ...) -> None: ...

class ForgetThreadResponse(_message.Message):
    __slots__ = ("messages_deleted",)
    MESSAGES_DELETED_FIELD_NUMBER: _ClassVar[int]
    messages_deleted: int
    def __init__(self, messages_deleted: _Optional[int] = ...) -> None: ...

class Action(_message.Message):
    __slots__ = ("action_id", "run_id", "agent", "tool", "arguments_json", "arguments_sha256", "effects", "amount", "user", "thread", "idempotency_key", "repeat", "status", "reason", "approver", "created_ms", "decided_ms", "started_ms", "finished_ms", "output_json", "error", "resolved", "resolved_by", "resolution_note", "resolved_ms")
    ACTION_ID_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    AGENT_FIELD_NUMBER: _ClassVar[int]
    TOOL_FIELD_NUMBER: _ClassVar[int]
    ARGUMENTS_JSON_FIELD_NUMBER: _ClassVar[int]
    ARGUMENTS_SHA256_FIELD_NUMBER: _ClassVar[int]
    EFFECTS_FIELD_NUMBER: _ClassVar[int]
    AMOUNT_FIELD_NUMBER: _ClassVar[int]
    USER_FIELD_NUMBER: _ClassVar[int]
    THREAD_FIELD_NUMBER: _ClassVar[int]
    IDEMPOTENCY_KEY_FIELD_NUMBER: _ClassVar[int]
    REPEAT_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    APPROVER_FIELD_NUMBER: _ClassVar[int]
    CREATED_MS_FIELD_NUMBER: _ClassVar[int]
    DECIDED_MS_FIELD_NUMBER: _ClassVar[int]
    STARTED_MS_FIELD_NUMBER: _ClassVar[int]
    FINISHED_MS_FIELD_NUMBER: _ClassVar[int]
    OUTPUT_JSON_FIELD_NUMBER: _ClassVar[int]
    ERROR_FIELD_NUMBER: _ClassVar[int]
    RESOLVED_FIELD_NUMBER: _ClassVar[int]
    RESOLVED_BY_FIELD_NUMBER: _ClassVar[int]
    RESOLUTION_NOTE_FIELD_NUMBER: _ClassVar[int]
    RESOLVED_MS_FIELD_NUMBER: _ClassVar[int]
    action_id: str
    run_id: str
    agent: str
    tool: str
    arguments_json: str
    arguments_sha256: str
    effects: _containers.RepeatedScalarFieldContainer[Effect]
    amount: float
    user: str
    thread: str
    idempotency_key: str
    repeat: bool
    status: ActionStatus
    reason: str
    approver: str
    created_ms: int
    decided_ms: int
    started_ms: int
    finished_ms: int
    output_json: str
    error: str
    resolved: bool
    resolved_by: str
    resolution_note: str
    resolved_ms: int
    def __init__(self, action_id: _Optional[str] = ..., run_id: _Optional[str] = ..., agent: _Optional[str] = ..., tool: _Optional[str] = ..., arguments_json: _Optional[str] = ..., arguments_sha256: _Optional[str] = ..., effects: _Optional[_Iterable[_Union[Effect, str]]] = ..., amount: _Optional[float] = ..., user: _Optional[str] = ..., thread: _Optional[str] = ..., idempotency_key: _Optional[str] = ..., repeat: _Optional[bool] = ..., status: _Optional[_Union[ActionStatus, str]] = ..., reason: _Optional[str] = ..., approver: _Optional[str] = ..., created_ms: _Optional[int] = ..., decided_ms: _Optional[int] = ..., started_ms: _Optional[int] = ..., finished_ms: _Optional[int] = ..., output_json: _Optional[str] = ..., error: _Optional[str] = ..., resolved: _Optional[bool] = ..., resolved_by: _Optional[str] = ..., resolution_note: _Optional[str] = ..., resolved_ms: _Optional[int] = ...) -> None: ...

class ListActionsRequest(_message.Message):
    __slots__ = ("statuses", "agent", "user", "thread", "run_id", "limit", "before_ms")
    STATUSES_FIELD_NUMBER: _ClassVar[int]
    AGENT_FIELD_NUMBER: _ClassVar[int]
    USER_FIELD_NUMBER: _ClassVar[int]
    THREAD_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    LIMIT_FIELD_NUMBER: _ClassVar[int]
    BEFORE_MS_FIELD_NUMBER: _ClassVar[int]
    statuses: _containers.RepeatedScalarFieldContainer[ActionStatus]
    agent: str
    user: str
    thread: str
    run_id: str
    limit: int
    before_ms: int
    def __init__(self, statuses: _Optional[_Iterable[_Union[ActionStatus, str]]] = ..., agent: _Optional[str] = ..., user: _Optional[str] = ..., thread: _Optional[str] = ..., run_id: _Optional[str] = ..., limit: _Optional[int] = ..., before_ms: _Optional[int] = ...) -> None: ...

class ListActionsResponse(_message.Message):
    __slots__ = ("actions",)
    ACTIONS_FIELD_NUMBER: _ClassVar[int]
    actions: _containers.RepeatedCompositeFieldContainer[Action]
    def __init__(self, actions: _Optional[_Iterable[_Union[Action, _Mapping]]] = ...) -> None: ...

class GetActionRequest(_message.Message):
    __slots__ = ("action_id",)
    ACTION_ID_FIELD_NUMBER: _ClassVar[int]
    action_id: str
    def __init__(self, action_id: _Optional[str] = ...) -> None: ...

class ResolveActionRequest(_message.Message):
    __slots__ = ("action_id", "outcome", "note", "resolved_by", "output_json", "error")
    ACTION_ID_FIELD_NUMBER: _ClassVar[int]
    OUTCOME_FIELD_NUMBER: _ClassVar[int]
    NOTE_FIELD_NUMBER: _ClassVar[int]
    RESOLVED_BY_FIELD_NUMBER: _ClassVar[int]
    OUTPUT_JSON_FIELD_NUMBER: _ClassVar[int]
    ERROR_FIELD_NUMBER: _ClassVar[int]
    action_id: str
    outcome: ActionStatus
    note: str
    resolved_by: str
    output_json: str
    error: str
    def __init__(self, action_id: _Optional[str] = ..., outcome: _Optional[_Union[ActionStatus, str]] = ..., note: _Optional[str] = ..., resolved_by: _Optional[str] = ..., output_json: _Optional[str] = ..., error: _Optional[str] = ...) -> None: ...

class AgentClientMessage(_message.Message):
    __slots__ = ("start", "tool_result", "approval", "cancel", "add_message")
    START_FIELD_NUMBER: _ClassVar[int]
    TOOL_RESULT_FIELD_NUMBER: _ClassVar[int]
    APPROVAL_FIELD_NUMBER: _ClassVar[int]
    CANCEL_FIELD_NUMBER: _ClassVar[int]
    ADD_MESSAGE_FIELD_NUMBER: _ClassVar[int]
    start: StartRun
    tool_result: ToolResult
    approval: ApprovalDecision
    cancel: CancelRun
    add_message: AddMessage
    def __init__(self, start: _Optional[_Union[StartRun, _Mapping]] = ..., tool_result: _Optional[_Union[ToolResult, _Mapping]] = ..., approval: _Optional[_Union[ApprovalDecision, _Mapping]] = ..., cancel: _Optional[_Union[CancelRun, _Mapping]] = ..., add_message: _Optional[_Union[AddMessage, _Mapping]] = ...) -> None: ...

class AddMessage(_message.Message):
    __slots__ = ("message", "interrupt")
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    INTERRUPT_FIELD_NUMBER: _ClassVar[int]
    message: Message
    interrupt: bool
    def __init__(self, message: _Optional[_Union[Message, _Mapping]] = ..., interrupt: _Optional[bool] = ...) -> None: ...

class StartRun(_message.Message):
    __slots__ = ("agent", "input", "labels", "folder", "user_secrets")
    class UserSecretsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    AGENT_FIELD_NUMBER: _ClassVar[int]
    INPUT_FIELD_NUMBER: _ClassVar[int]
    LABELS_FIELD_NUMBER: _ClassVar[int]
    FOLDER_FIELD_NUMBER: _ClassVar[int]
    USER_SECRETS_FIELD_NUMBER: _ClassVar[int]
    agent: AgentSpec
    input: Message
    labels: CallLabels
    folder: str
    user_secrets: _containers.ScalarMap[str, str]
    def __init__(self, agent: _Optional[_Union[AgentSpec, _Mapping]] = ..., input: _Optional[_Union[Message, _Mapping]] = ..., labels: _Optional[_Union[CallLabels, _Mapping]] = ..., folder: _Optional[str] = ..., user_secrets: _Optional[_Mapping[str, str]] = ...) -> None: ...

class AgentSpec(_message.Message):
    __slots__ = ("name", "model", "instructions", "memory", "limits", "tools", "crew_agents", "find_tools", "can_be_connected", "shorten_old_results")
    NAME_FIELD_NUMBER: _ClassVar[int]
    MODEL_FIELD_NUMBER: _ClassVar[int]
    INSTRUCTIONS_FIELD_NUMBER: _ClassVar[int]
    MEMORY_FIELD_NUMBER: _ClassVar[int]
    LIMITS_FIELD_NUMBER: _ClassVar[int]
    TOOLS_FIELD_NUMBER: _ClassVar[int]
    CREW_AGENTS_FIELD_NUMBER: _ClassVar[int]
    FIND_TOOLS_FIELD_NUMBER: _ClassVar[int]
    CAN_BE_CONNECTED_FIELD_NUMBER: _ClassVar[int]
    SHORTEN_OLD_RESULTS_FIELD_NUMBER: _ClassVar[int]
    name: str
    model: str
    instructions: str
    memory: bool
    limits: AgentLimits
    tools: _containers.RepeatedCompositeFieldContainer[ToolSpec]
    crew_agents: int
    find_tools: FindTools
    can_be_connected: _containers.RepeatedCompositeFieldContainer[ConnectableService]
    shorten_old_results: bool
    def __init__(self, name: _Optional[str] = ..., model: _Optional[str] = ..., instructions: _Optional[str] = ..., memory: _Optional[bool] = ..., limits: _Optional[_Union[AgentLimits, _Mapping]] = ..., tools: _Optional[_Iterable[_Union[ToolSpec, _Mapping]]] = ..., crew_agents: _Optional[int] = ..., find_tools: _Optional[_Union[FindTools, str]] = ..., can_be_connected: _Optional[_Iterable[_Union[ConnectableService, _Mapping]]] = ..., shorten_old_results: _Optional[bool] = ...) -> None: ...

class ConnectableService(_message.Message):
    __slots__ = ("name", "about")
    NAME_FIELD_NUMBER: _ClassVar[int]
    ABOUT_FIELD_NUMBER: _ClassVar[int]
    name: str
    about: str
    def __init__(self, name: _Optional[str] = ..., about: _Optional[str] = ...) -> None: ...

class AgentLimits(_message.Message):
    __slots__ = ("max_steps", "timeout_seconds", "max_cost_usd", "approval_timeout_seconds")
    MAX_STEPS_FIELD_NUMBER: _ClassVar[int]
    TIMEOUT_SECONDS_FIELD_NUMBER: _ClassVar[int]
    MAX_COST_USD_FIELD_NUMBER: _ClassVar[int]
    APPROVAL_TIMEOUT_SECONDS_FIELD_NUMBER: _ClassVar[int]
    max_steps: int
    timeout_seconds: float
    max_cost_usd: float
    approval_timeout_seconds: int
    def __init__(self, max_steps: _Optional[int] = ..., timeout_seconds: _Optional[float] = ..., max_cost_usd: _Optional[float] = ..., approval_timeout_seconds: _Optional[int] = ...) -> None: ...

class ToolSpec(_message.Message):
    __slots__ = ("name", "description", "parameters_json", "requires_approval", "effects", "function", "agent", "builtin", "mcp", "driver", "limits")
    NAME_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    PARAMETERS_JSON_FIELD_NUMBER: _ClassVar[int]
    REQUIRES_APPROVAL_FIELD_NUMBER: _ClassVar[int]
    EFFECTS_FIELD_NUMBER: _ClassVar[int]
    FUNCTION_FIELD_NUMBER: _ClassVar[int]
    AGENT_FIELD_NUMBER: _ClassVar[int]
    BUILTIN_FIELD_NUMBER: _ClassVar[int]
    MCP_FIELD_NUMBER: _ClassVar[int]
    DRIVER_FIELD_NUMBER: _ClassVar[int]
    LIMITS_FIELD_NUMBER: _ClassVar[int]
    name: str
    description: str
    parameters_json: str
    requires_approval: bool
    effects: _containers.RepeatedScalarFieldContainer[Effect]
    function: FunctionTool
    agent: AgentSpec
    builtin: BuiltinTool
    mcp: McpServer
    driver: DriverTools
    limits: ToolLimits
    def __init__(self, name: _Optional[str] = ..., description: _Optional[str] = ..., parameters_json: _Optional[str] = ..., requires_approval: _Optional[bool] = ..., effects: _Optional[_Iterable[_Union[Effect, str]]] = ..., function: _Optional[_Union[FunctionTool, _Mapping]] = ..., agent: _Optional[_Union[AgentSpec, _Mapping]] = ..., builtin: _Optional[_Union[BuiltinTool, _Mapping]] = ..., mcp: _Optional[_Union[McpServer, _Mapping]] = ..., driver: _Optional[_Union[DriverTools, _Mapping]] = ..., limits: _Optional[_Union[ToolLimits, _Mapping]] = ...) -> None: ...

class DriverTools(_message.Message):
    __slots__ = ("use_only_these_tools", "never_use_these_tools", "ask_before_using", "always_show_these_tools", "about")
    USE_ONLY_THESE_TOOLS_FIELD_NUMBER: _ClassVar[int]
    NEVER_USE_THESE_TOOLS_FIELD_NUMBER: _ClassVar[int]
    ASK_BEFORE_USING_FIELD_NUMBER: _ClassVar[int]
    ALWAYS_SHOW_THESE_TOOLS_FIELD_NUMBER: _ClassVar[int]
    ABOUT_FIELD_NUMBER: _ClassVar[int]
    use_only_these_tools: _containers.RepeatedScalarFieldContainer[str]
    never_use_these_tools: _containers.RepeatedScalarFieldContainer[str]
    ask_before_using: _containers.RepeatedScalarFieldContainer[str]
    always_show_these_tools: _containers.RepeatedScalarFieldContainer[str]
    about: str
    def __init__(self, use_only_these_tools: _Optional[_Iterable[str]] = ..., never_use_these_tools: _Optional[_Iterable[str]] = ..., ask_before_using: _Optional[_Iterable[str]] = ..., always_show_these_tools: _Optional[_Iterable[str]] = ..., about: _Optional[str] = ...) -> None: ...

class ToolLimits(_message.Message):
    __slots__ = ("amount_argument", "max_amount", "max_total")
    AMOUNT_ARGUMENT_FIELD_NUMBER: _ClassVar[int]
    MAX_AMOUNT_FIELD_NUMBER: _ClassVar[int]
    MAX_TOTAL_FIELD_NUMBER: _ClassVar[int]
    amount_argument: str
    max_amount: float
    max_total: float
    def __init__(self, amount_argument: _Optional[str] = ..., max_amount: _Optional[float] = ..., max_total: _Optional[float] = ...) -> None: ...

class FunctionTool(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class BuiltinTool(_message.Message):
    __slots__ = ("name", "settings_json")
    NAME_FIELD_NUMBER: _ClassVar[int]
    SETTINGS_JSON_FIELD_NUMBER: _ClassVar[int]
    name: str
    settings_json: str
    def __init__(self, name: _Optional[str] = ..., settings_json: _Optional[str] = ...) -> None: ...

class McpServer(_message.Message):
    __slots__ = ("start_command", "url", "secrets", "headers", "use_only_these_tools", "never_use_these_tools", "run_without_asking", "each_user_has_own_account", "download_if_missing", "seconds_per_call", "sign_in_app_id", "sign_in_app_secret", "sign_in_permissions", "about", "always_show_these_tools", "one_account_for_everyone")
    class SecretsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    class HeadersEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    START_COMMAND_FIELD_NUMBER: _ClassVar[int]
    URL_FIELD_NUMBER: _ClassVar[int]
    SECRETS_FIELD_NUMBER: _ClassVar[int]
    HEADERS_FIELD_NUMBER: _ClassVar[int]
    USE_ONLY_THESE_TOOLS_FIELD_NUMBER: _ClassVar[int]
    NEVER_USE_THESE_TOOLS_FIELD_NUMBER: _ClassVar[int]
    RUN_WITHOUT_ASKING_FIELD_NUMBER: _ClassVar[int]
    EACH_USER_HAS_OWN_ACCOUNT_FIELD_NUMBER: _ClassVar[int]
    DOWNLOAD_IF_MISSING_FIELD_NUMBER: _ClassVar[int]
    SECONDS_PER_CALL_FIELD_NUMBER: _ClassVar[int]
    SIGN_IN_APP_ID_FIELD_NUMBER: _ClassVar[int]
    SIGN_IN_APP_SECRET_FIELD_NUMBER: _ClassVar[int]
    SIGN_IN_PERMISSIONS_FIELD_NUMBER: _ClassVar[int]
    ABOUT_FIELD_NUMBER: _ClassVar[int]
    ALWAYS_SHOW_THESE_TOOLS_FIELD_NUMBER: _ClassVar[int]
    ONE_ACCOUNT_FOR_EVERYONE_FIELD_NUMBER: _ClassVar[int]
    start_command: _containers.RepeatedScalarFieldContainer[str]
    url: str
    secrets: _containers.ScalarMap[str, str]
    headers: _containers.ScalarMap[str, str]
    use_only_these_tools: _containers.RepeatedScalarFieldContainer[str]
    never_use_these_tools: _containers.RepeatedScalarFieldContainer[str]
    run_without_asking: _containers.RepeatedScalarFieldContainer[str]
    each_user_has_own_account: bool
    download_if_missing: bool
    seconds_per_call: float
    sign_in_app_id: str
    sign_in_app_secret: str
    sign_in_permissions: _containers.RepeatedScalarFieldContainer[str]
    about: str
    always_show_these_tools: _containers.RepeatedScalarFieldContainer[str]
    one_account_for_everyone: bool
    def __init__(self, start_command: _Optional[_Iterable[str]] = ..., url: _Optional[str] = ..., secrets: _Optional[_Mapping[str, str]] = ..., headers: _Optional[_Mapping[str, str]] = ..., use_only_these_tools: _Optional[_Iterable[str]] = ..., never_use_these_tools: _Optional[_Iterable[str]] = ..., run_without_asking: _Optional[_Iterable[str]] = ..., each_user_has_own_account: _Optional[bool] = ..., download_if_missing: _Optional[bool] = ..., seconds_per_call: _Optional[float] = ..., sign_in_app_id: _Optional[str] = ..., sign_in_app_secret: _Optional[str] = ..., sign_in_permissions: _Optional[_Iterable[str]] = ..., about: _Optional[str] = ..., always_show_these_tools: _Optional[_Iterable[str]] = ..., one_account_for_everyone: _Optional[bool] = ...) -> None: ...

class ToolResult(_message.Message):
    __slots__ = ("call_id", "output_json", "error")
    CALL_ID_FIELD_NUMBER: _ClassVar[int]
    OUTPUT_JSON_FIELD_NUMBER: _ClassVar[int]
    ERROR_FIELD_NUMBER: _ClassVar[int]
    call_id: str
    output_json: str
    error: str
    def __init__(self, call_id: _Optional[str] = ..., output_json: _Optional[str] = ..., error: _Optional[str] = ...) -> None: ...

class ApprovalDecision(_message.Message):
    __slots__ = ("approval_id", "approved", "reason", "for_run", "approver", "confirm_repeat", "always", "all_reading")
    APPROVAL_ID_FIELD_NUMBER: _ClassVar[int]
    APPROVED_FIELD_NUMBER: _ClassVar[int]
    REASON_FIELD_NUMBER: _ClassVar[int]
    FOR_RUN_FIELD_NUMBER: _ClassVar[int]
    APPROVER_FIELD_NUMBER: _ClassVar[int]
    CONFIRM_REPEAT_FIELD_NUMBER: _ClassVar[int]
    ALWAYS_FIELD_NUMBER: _ClassVar[int]
    ALL_READING_FIELD_NUMBER: _ClassVar[int]
    approval_id: str
    approved: bool
    reason: str
    for_run: bool
    approver: str
    confirm_repeat: bool
    always: bool
    all_reading: bool
    def __init__(self, approval_id: _Optional[str] = ..., approved: _Optional[bool] = ..., reason: _Optional[str] = ..., for_run: _Optional[bool] = ..., approver: _Optional[str] = ..., confirm_repeat: _Optional[bool] = ..., always: _Optional[bool] = ..., all_reading: _Optional[bool] = ...) -> None: ...

class CancelRun(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class AgentEvent(_message.Message):
    __slots__ = ("started", "text", "progress", "tool_call", "approval", "completed", "sign_in_required", "plan")
    STARTED_FIELD_NUMBER: _ClassVar[int]
    TEXT_FIELD_NUMBER: _ClassVar[int]
    PROGRESS_FIELD_NUMBER: _ClassVar[int]
    TOOL_CALL_FIELD_NUMBER: _ClassVar[int]
    APPROVAL_FIELD_NUMBER: _ClassVar[int]
    COMPLETED_FIELD_NUMBER: _ClassVar[int]
    SIGN_IN_REQUIRED_FIELD_NUMBER: _ClassVar[int]
    PLAN_FIELD_NUMBER: _ClassVar[int]
    started: RunStarted
    text: TextDelta
    progress: Progress
    tool_call: ToolCallRequested
    approval: ApprovalRequired
    completed: RunCompleted
    sign_in_required: SignInRequired
    plan: PlanChanged
    def __init__(self, started: _Optional[_Union[RunStarted, _Mapping]] = ..., text: _Optional[_Union[TextDelta, _Mapping]] = ..., progress: _Optional[_Union[Progress, _Mapping]] = ..., tool_call: _Optional[_Union[ToolCallRequested, _Mapping]] = ..., approval: _Optional[_Union[ApprovalRequired, _Mapping]] = ..., completed: _Optional[_Union[RunCompleted, _Mapping]] = ..., sign_in_required: _Optional[_Union[SignInRequired, _Mapping]] = ..., plan: _Optional[_Union[PlanChanged, _Mapping]] = ...) -> None: ...

class PlanTask(_message.Message):
    __slots__ = ("id", "label", "task", "after", "status", "result", "why")
    ID_FIELD_NUMBER: _ClassVar[int]
    LABEL_FIELD_NUMBER: _ClassVar[int]
    TASK_FIELD_NUMBER: _ClassVar[int]
    AFTER_FIELD_NUMBER: _ClassVar[int]
    STATUS_FIELD_NUMBER: _ClassVar[int]
    RESULT_FIELD_NUMBER: _ClassVar[int]
    WHY_FIELD_NUMBER: _ClassVar[int]
    id: int
    label: str
    task: str
    after: _containers.RepeatedScalarFieldContainer[int]
    status: PlanTaskStatus
    result: str
    why: str
    def __init__(self, id: _Optional[int] = ..., label: _Optional[str] = ..., task: _Optional[str] = ..., after: _Optional[_Iterable[int]] = ..., status: _Optional[_Union[PlanTaskStatus, str]] = ..., result: _Optional[str] = ..., why: _Optional[str] = ...) -> None: ...

class PlanChanged(_message.Message):
    __slots__ = ("run_id", "tasks", "paused")
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    TASKS_FIELD_NUMBER: _ClassVar[int]
    PAUSED_FIELD_NUMBER: _ClassVar[int]
    run_id: str
    tasks: _containers.RepeatedCompositeFieldContainer[PlanTask]
    paused: str
    def __init__(self, run_id: _Optional[str] = ..., tasks: _Optional[_Iterable[_Union[PlanTask, _Mapping]]] = ..., paused: _Optional[str] = ...) -> None: ...

class SignInRequired(_message.Message):
    __slots__ = ("server", "link", "site", "user", "message")
    SERVER_FIELD_NUMBER: _ClassVar[int]
    LINK_FIELD_NUMBER: _ClassVar[int]
    SITE_FIELD_NUMBER: _ClassVar[int]
    USER_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    server: str
    link: str
    site: str
    user: str
    message: str
    def __init__(self, server: _Optional[str] = ..., link: _Optional[str] = ..., site: _Optional[str] = ..., user: _Optional[str] = ..., message: _Optional[str] = ...) -> None: ...

class RunStarted(_message.Message):
    __slots__ = ("run_id", "model", "crew_agents", "advice")
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    MODEL_FIELD_NUMBER: _ClassVar[int]
    CREW_AGENTS_FIELD_NUMBER: _ClassVar[int]
    ADVICE_FIELD_NUMBER: _ClassVar[int]
    run_id: str
    model: str
    crew_agents: int
    advice: str
    def __init__(self, run_id: _Optional[str] = ..., model: _Optional[str] = ..., crew_agents: _Optional[int] = ..., advice: _Optional[str] = ...) -> None: ...

class Progress(_message.Message):
    __slots__ = ("kind", "run_id", "parent_run_id", "task", "tool", "message", "path", "diff", "added", "removed", "for_developer", "service")
    KIND_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    PARENT_RUN_ID_FIELD_NUMBER: _ClassVar[int]
    TASK_FIELD_NUMBER: _ClassVar[int]
    TOOL_FIELD_NUMBER: _ClassVar[int]
    MESSAGE_FIELD_NUMBER: _ClassVar[int]
    PATH_FIELD_NUMBER: _ClassVar[int]
    DIFF_FIELD_NUMBER: _ClassVar[int]
    ADDED_FIELD_NUMBER: _ClassVar[int]
    REMOVED_FIELD_NUMBER: _ClassVar[int]
    FOR_DEVELOPER_FIELD_NUMBER: _ClassVar[int]
    SERVICE_FIELD_NUMBER: _ClassVar[int]
    kind: ProgressKind
    run_id: str
    parent_run_id: str
    task: str
    tool: str
    message: str
    path: str
    diff: str
    added: int
    removed: int
    for_developer: str
    service: str
    def __init__(self, kind: _Optional[_Union[ProgressKind, str]] = ..., run_id: _Optional[str] = ..., parent_run_id: _Optional[str] = ..., task: _Optional[str] = ..., tool: _Optional[str] = ..., message: _Optional[str] = ..., path: _Optional[str] = ..., diff: _Optional[str] = ..., added: _Optional[int] = ..., removed: _Optional[int] = ..., for_developer: _Optional[str] = ..., service: _Optional[str] = ...) -> None: ...

class ToolCallRequested(_message.Message):
    __slots__ = ("call_id", "run_id", "tool", "arguments_json", "idempotency_key", "timeout_seconds", "action_id", "agent")
    CALL_ID_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    TOOL_FIELD_NUMBER: _ClassVar[int]
    ARGUMENTS_JSON_FIELD_NUMBER: _ClassVar[int]
    IDEMPOTENCY_KEY_FIELD_NUMBER: _ClassVar[int]
    TIMEOUT_SECONDS_FIELD_NUMBER: _ClassVar[int]
    ACTION_ID_FIELD_NUMBER: _ClassVar[int]
    AGENT_FIELD_NUMBER: _ClassVar[int]
    call_id: str
    run_id: str
    tool: str
    arguments_json: str
    idempotency_key: str
    timeout_seconds: float
    action_id: str
    agent: str
    def __init__(self, call_id: _Optional[str] = ..., run_id: _Optional[str] = ..., tool: _Optional[str] = ..., arguments_json: _Optional[str] = ..., idempotency_key: _Optional[str] = ..., timeout_seconds: _Optional[float] = ..., action_id: _Optional[str] = ..., agent: _Optional[str] = ...) -> None: ...

class ApprovalRequired(_message.Message):
    __slots__ = ("approval_id", "run_id", "tool", "arguments_json", "effects", "timeout_seconds", "summary", "repeat", "amount", "can_approve_for_run", "agent", "asks", "can_approve_always", "why", "action", "details", "warning", "task", "reads_from")
    APPROVAL_ID_FIELD_NUMBER: _ClassVar[int]
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    TOOL_FIELD_NUMBER: _ClassVar[int]
    ARGUMENTS_JSON_FIELD_NUMBER: _ClassVar[int]
    EFFECTS_FIELD_NUMBER: _ClassVar[int]
    TIMEOUT_SECONDS_FIELD_NUMBER: _ClassVar[int]
    SUMMARY_FIELD_NUMBER: _ClassVar[int]
    REPEAT_FIELD_NUMBER: _ClassVar[int]
    AMOUNT_FIELD_NUMBER: _ClassVar[int]
    CAN_APPROVE_FOR_RUN_FIELD_NUMBER: _ClassVar[int]
    AGENT_FIELD_NUMBER: _ClassVar[int]
    ASKS_FIELD_NUMBER: _ClassVar[int]
    CAN_APPROVE_ALWAYS_FIELD_NUMBER: _ClassVar[int]
    WHY_FIELD_NUMBER: _ClassVar[int]
    ACTION_FIELD_NUMBER: _ClassVar[int]
    DETAILS_FIELD_NUMBER: _ClassVar[int]
    WARNING_FIELD_NUMBER: _ClassVar[int]
    TASK_FIELD_NUMBER: _ClassVar[int]
    READS_FROM_FIELD_NUMBER: _ClassVar[int]
    approval_id: str
    run_id: str
    tool: str
    arguments_json: str
    effects: _containers.RepeatedScalarFieldContainer[Effect]
    timeout_seconds: float
    summary: str
    repeat: bool
    amount: float
    can_approve_for_run: bool
    agent: str
    asks: str
    can_approve_always: bool
    why: str
    action: str
    details: _containers.RepeatedCompositeFieldContainer[ApprovalDetail]
    warning: str
    task: str
    reads_from: str
    def __init__(self, approval_id: _Optional[str] = ..., run_id: _Optional[str] = ..., tool: _Optional[str] = ..., arguments_json: _Optional[str] = ..., effects: _Optional[_Iterable[_Union[Effect, str]]] = ..., timeout_seconds: _Optional[float] = ..., summary: _Optional[str] = ..., repeat: _Optional[bool] = ..., amount: _Optional[float] = ..., can_approve_for_run: _Optional[bool] = ..., agent: _Optional[str] = ..., asks: _Optional[str] = ..., can_approve_always: _Optional[bool] = ..., why: _Optional[str] = ..., action: _Optional[str] = ..., details: _Optional[_Iterable[_Union[ApprovalDetail, _Mapping]]] = ..., warning: _Optional[str] = ..., task: _Optional[str] = ..., reads_from: _Optional[str] = ...) -> None: ...

class ApprovalDetail(_message.Message):
    __slots__ = ("label", "value")
    LABEL_FIELD_NUMBER: _ClassVar[int]
    VALUE_FIELD_NUMBER: _ClassVar[int]
    label: str
    value: str
    def __init__(self, label: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...

class CrewAgentSummary(_message.Message):
    __slots__ = ("run_id", "task", "outcome", "model", "seconds", "usage", "cost_usd", "cost_known")
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    TASK_FIELD_NUMBER: _ClassVar[int]
    OUTCOME_FIELD_NUMBER: _ClassVar[int]
    MODEL_FIELD_NUMBER: _ClassVar[int]
    SECONDS_FIELD_NUMBER: _ClassVar[int]
    USAGE_FIELD_NUMBER: _ClassVar[int]
    COST_USD_FIELD_NUMBER: _ClassVar[int]
    COST_KNOWN_FIELD_NUMBER: _ClassVar[int]
    run_id: str
    task: str
    outcome: CrewAgentOutcome
    model: str
    seconds: float
    usage: Usage
    cost_usd: float
    cost_known: bool
    def __init__(self, run_id: _Optional[str] = ..., task: _Optional[str] = ..., outcome: _Optional[_Union[CrewAgentOutcome, str]] = ..., model: _Optional[str] = ..., seconds: _Optional[float] = ..., usage: _Optional[_Union[Usage, _Mapping]] = ..., cost_usd: _Optional[float] = ..., cost_known: _Optional[bool] = ...) -> None: ...

class RunCompleted(_message.Message):
    __slots__ = ("run_id", "text", "updates", "steps", "tool_calls", "usage", "cost_usd", "cost_known", "crew_agents", "incomplete")
    RUN_ID_FIELD_NUMBER: _ClassVar[int]
    TEXT_FIELD_NUMBER: _ClassVar[int]
    UPDATES_FIELD_NUMBER: _ClassVar[int]
    STEPS_FIELD_NUMBER: _ClassVar[int]
    TOOL_CALLS_FIELD_NUMBER: _ClassVar[int]
    USAGE_FIELD_NUMBER: _ClassVar[int]
    COST_USD_FIELD_NUMBER: _ClassVar[int]
    COST_KNOWN_FIELD_NUMBER: _ClassVar[int]
    CREW_AGENTS_FIELD_NUMBER: _ClassVar[int]
    INCOMPLETE_FIELD_NUMBER: _ClassVar[int]
    run_id: str
    text: str
    updates: _containers.RepeatedScalarFieldContainer[str]
    steps: int
    tool_calls: int
    usage: Usage
    cost_usd: float
    cost_known: bool
    crew_agents: _containers.RepeatedCompositeFieldContainer[CrewAgentSummary]
    incomplete: bool
    def __init__(self, run_id: _Optional[str] = ..., text: _Optional[str] = ..., updates: _Optional[_Iterable[str]] = ..., steps: _Optional[int] = ..., tool_calls: _Optional[int] = ..., usage: _Optional[_Union[Usage, _Mapping]] = ..., cost_usd: _Optional[float] = ..., cost_known: _Optional[bool] = ..., crew_agents: _Optional[_Iterable[_Union[CrewAgentSummary, _Mapping]]] = ..., incomplete: _Optional[bool] = ...) -> None: ...

class McpTarget(_message.Message):
    __slots__ = ("name", "server", "folder", "user", "user_secrets")
    class UserSecretsEntry(_message.Message):
        __slots__ = ("key", "value")
        KEY_FIELD_NUMBER: _ClassVar[int]
        VALUE_FIELD_NUMBER: _ClassVar[int]
        key: str
        value: str
        def __init__(self, key: _Optional[str] = ..., value: _Optional[str] = ...) -> None: ...
    NAME_FIELD_NUMBER: _ClassVar[int]
    SERVER_FIELD_NUMBER: _ClassVar[int]
    FOLDER_FIELD_NUMBER: _ClassVar[int]
    USER_FIELD_NUMBER: _ClassVar[int]
    USER_SECRETS_FIELD_NUMBER: _ClassVar[int]
    name: str
    server: McpServer
    folder: str
    user: str
    user_secrets: _containers.ScalarMap[str, str]
    def __init__(self, name: _Optional[str] = ..., server: _Optional[_Union[McpServer, _Mapping]] = ..., folder: _Optional[str] = ..., user: _Optional[str] = ..., user_secrets: _Optional[_Mapping[str, str]] = ...) -> None: ...

class InspectMcpServerRequest(_message.Message):
    __slots__ = ("target",)
    TARGET_FIELD_NUMBER: _ClassVar[int]
    target: McpTarget
    def __init__(self, target: _Optional[_Union[McpTarget, _Mapping]] = ...) -> None: ...

class McpTool(_message.Message):
    __slots__ = ("name", "model_name", "description", "parameters_json", "offered", "asks_first")
    NAME_FIELD_NUMBER: _ClassVar[int]
    MODEL_NAME_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    PARAMETERS_JSON_FIELD_NUMBER: _ClassVar[int]
    OFFERED_FIELD_NUMBER: _ClassVar[int]
    ASKS_FIRST_FIELD_NUMBER: _ClassVar[int]
    name: str
    model_name: str
    description: str
    parameters_json: str
    offered: bool
    asks_first: bool
    def __init__(self, name: _Optional[str] = ..., model_name: _Optional[str] = ..., description: _Optional[str] = ..., parameters_json: _Optional[str] = ..., offered: _Optional[bool] = ..., asks_first: _Optional[bool] = ...) -> None: ...

class InspectMcpServerResponse(_message.Message):
    __slots__ = ("tools", "problems", "sign_in_needed")
    TOOLS_FIELD_NUMBER: _ClassVar[int]
    PROBLEMS_FIELD_NUMBER: _ClassVar[int]
    SIGN_IN_NEEDED_FIELD_NUMBER: _ClassVar[int]
    tools: _containers.RepeatedCompositeFieldContainer[McpTool]
    problems: _containers.RepeatedScalarFieldContainer[str]
    sign_in_needed: str
    def __init__(self, tools: _Optional[_Iterable[_Union[McpTool, _Mapping]]] = ..., problems: _Optional[_Iterable[str]] = ..., sign_in_needed: _Optional[str] = ...) -> None: ...

class CallMcpToolRequest(_message.Message):
    __slots__ = ("target", "tool", "arguments_json")
    TARGET_FIELD_NUMBER: _ClassVar[int]
    TOOL_FIELD_NUMBER: _ClassVar[int]
    ARGUMENTS_JSON_FIELD_NUMBER: _ClassVar[int]
    target: McpTarget
    tool: str
    arguments_json: str
    def __init__(self, target: _Optional[_Union[McpTarget, _Mapping]] = ..., tool: _Optional[str] = ..., arguments_json: _Optional[str] = ...) -> None: ...

class CallMcpToolResponse(_message.Message):
    __slots__ = ("text", "structured_json", "images", "also", "failed")
    TEXT_FIELD_NUMBER: _ClassVar[int]
    STRUCTURED_JSON_FIELD_NUMBER: _ClassVar[int]
    IMAGES_FIELD_NUMBER: _ClassVar[int]
    ALSO_FIELD_NUMBER: _ClassVar[int]
    FAILED_FIELD_NUMBER: _ClassVar[int]
    text: str
    structured_json: str
    images: _containers.RepeatedCompositeFieldContainer[Image]
    also: _containers.RepeatedScalarFieldContainer[str]
    failed: bool
    def __init__(self, text: _Optional[str] = ..., structured_json: _Optional[str] = ..., images: _Optional[_Iterable[_Union[Image, _Mapping]]] = ..., also: _Optional[_Iterable[str]] = ..., failed: _Optional[bool] = ...) -> None: ...

class SignInMcpRequest(_message.Message):
    __slots__ = ("target",)
    TARGET_FIELD_NUMBER: _ClassVar[int]
    target: McpTarget
    def __init__(self, target: _Optional[_Union[McpTarget, _Mapping]] = ...) -> None: ...

class SignInMcpEvent(_message.Message):
    __slots__ = ("ask", "done")
    ASK_FIELD_NUMBER: _ClassVar[int]
    DONE_FIELD_NUMBER: _ClassVar[int]
    ask: SignInRequired
    done: SignInDone
    def __init__(self, ask: _Optional[_Union[SignInRequired, _Mapping]] = ..., done: _Optional[_Union[SignInDone, _Mapping]] = ...) -> None: ...

class SignInDone(_message.Message):
    __slots__ = ("server", "user", "already")
    SERVER_FIELD_NUMBER: _ClassVar[int]
    USER_FIELD_NUMBER: _ClassVar[int]
    ALREADY_FIELD_NUMBER: _ClassVar[int]
    server: str
    user: str
    already: bool
    def __init__(self, server: _Optional[str] = ..., user: _Optional[str] = ..., already: _Optional[bool] = ...) -> None: ...

class FinishSignInRequest(_message.Message):
    __slots__ = ("state", "code", "error", "iss")
    STATE_FIELD_NUMBER: _ClassVar[int]
    CODE_FIELD_NUMBER: _ClassVar[int]
    ERROR_FIELD_NUMBER: _ClassVar[int]
    ISS_FIELD_NUMBER: _ClassVar[int]
    state: str
    code: str
    error: str
    iss: str
    def __init__(self, state: _Optional[str] = ..., code: _Optional[str] = ..., error: _Optional[str] = ..., iss: _Optional[str] = ...) -> None: ...

class FinishSignInResponse(_message.Message):
    __slots__ = ("server", "user")
    SERVER_FIELD_NUMBER: _ClassVar[int]
    USER_FIELD_NUMBER: _ClassVar[int]
    server: str
    user: str
    def __init__(self, server: _Optional[str] = ..., user: _Optional[str] = ...) -> None: ...

class ListSignInsRequest(_message.Message):
    __slots__ = ()
    def __init__(self) -> None: ...

class SignInInfo(_message.Message):
    __slots__ = ("server", "url", "user", "site", "scope", "signed_in_ms", "expires_ms")
    SERVER_FIELD_NUMBER: _ClassVar[int]
    URL_FIELD_NUMBER: _ClassVar[int]
    USER_FIELD_NUMBER: _ClassVar[int]
    SITE_FIELD_NUMBER: _ClassVar[int]
    SCOPE_FIELD_NUMBER: _ClassVar[int]
    SIGNED_IN_MS_FIELD_NUMBER: _ClassVar[int]
    EXPIRES_MS_FIELD_NUMBER: _ClassVar[int]
    server: str
    url: str
    user: str
    site: str
    scope: str
    signed_in_ms: int
    expires_ms: int
    def __init__(self, server: _Optional[str] = ..., url: _Optional[str] = ..., user: _Optional[str] = ..., site: _Optional[str] = ..., scope: _Optional[str] = ..., signed_in_ms: _Optional[int] = ..., expires_ms: _Optional[int] = ...) -> None: ...

class ListSignInsResponse(_message.Message):
    __slots__ = ("sign_ins",)
    SIGN_INS_FIELD_NUMBER: _ClassVar[int]
    sign_ins: _containers.RepeatedCompositeFieldContainer[SignInInfo]
    def __init__(self, sign_ins: _Optional[_Iterable[_Union[SignInInfo, _Mapping]]] = ...) -> None: ...

class SignOutRequest(_message.Message):
    __slots__ = ("server", "user", "all_users")
    SERVER_FIELD_NUMBER: _ClassVar[int]
    USER_FIELD_NUMBER: _ClassVar[int]
    ALL_USERS_FIELD_NUMBER: _ClassVar[int]
    server: str
    user: str
    all_users: bool
    def __init__(self, server: _Optional[str] = ..., user: _Optional[str] = ..., all_users: _Optional[bool] = ...) -> None: ...

class SignOutResponse(_message.Message):
    __slots__ = ("removed",)
    REMOVED_FIELD_NUMBER: _ClassVar[int]
    removed: int
    def __init__(self, removed: _Optional[int] = ...) -> None: ...
