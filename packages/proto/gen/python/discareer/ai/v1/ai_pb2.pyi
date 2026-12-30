from google.protobuf.internal import containers as _containers
from google.protobuf.internal import enum_type_wrapper as _enum_type_wrapper
from google.protobuf import descriptor as _descriptor
from google.protobuf import message as _message
from collections.abc import Iterable as _Iterable, Mapping as _Mapping
from typing import Any as _Any, ClassVar as _ClassVar, Optional as _Optional, Union as _Union

DESCRIPTOR: _descriptor.FileDescriptor

class ModelTier(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    MODEL_TIER_UNSPECIFIED: _ClassVar[ModelTier]
    MODEL_TIER_FAST: _ClassVar[ModelTier]
    MODEL_TIER_BALANCED: _ClassVar[ModelTier]
    MODEL_TIER_REASONING: _ClassVar[ModelTier]

class Priority(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    PRIORITY_UNSPECIFIED: _ClassVar[Priority]
    PRIORITY_INTERACTIVE: _ClassVar[Priority]
    PRIORITY_BACKGROUND: _ClassVar[Priority]

class ChatRole(int, metaclass=_enum_type_wrapper.EnumTypeWrapper):
    __slots__ = ()
    CHAT_ROLE_UNSPECIFIED: _ClassVar[ChatRole]
    CHAT_ROLE_USER: _ClassVar[ChatRole]
    CHAT_ROLE_MODEL: _ClassVar[ChatRole]
MODEL_TIER_UNSPECIFIED: ModelTier
MODEL_TIER_FAST: ModelTier
MODEL_TIER_BALANCED: ModelTier
MODEL_TIER_REASONING: ModelTier
PRIORITY_UNSPECIFIED: Priority
PRIORITY_INTERACTIVE: Priority
PRIORITY_BACKGROUND: Priority
CHAT_ROLE_UNSPECIFIED: ChatRole
CHAT_ROLE_USER: ChatRole
CHAT_ROLE_MODEL: ChatRole

class CallerMetadata(_message.Message):
    __slots__ = ("caller_service", "task_name", "user_id", "priority")
    CALLER_SERVICE_FIELD_NUMBER: _ClassVar[int]
    TASK_NAME_FIELD_NUMBER: _ClassVar[int]
    USER_ID_FIELD_NUMBER: _ClassVar[int]
    PRIORITY_FIELD_NUMBER: _ClassVar[int]
    caller_service: str
    task_name: str
    user_id: str
    priority: Priority
    def __init__(self, caller_service: _Optional[str] = ..., task_name: _Optional[str] = ..., user_id: _Optional[str] = ..., priority: _Optional[_Union[Priority, str]] = ...) -> None: ...

class Attachment(_message.Message):
    __slots__ = ("data", "mime_type")
    DATA_FIELD_NUMBER: _ClassVar[int]
    MIME_TYPE_FIELD_NUMBER: _ClassVar[int]
    data: bytes
    mime_type: str
    def __init__(self, data: _Optional[bytes] = ..., mime_type: _Optional[str] = ...) -> None: ...

class UsageMetadata(_message.Message):
    __slots__ = ("input_tokens", "output_tokens", "total_tokens", "latency_ms")
    INPUT_TOKENS_FIELD_NUMBER: _ClassVar[int]
    OUTPUT_TOKENS_FIELD_NUMBER: _ClassVar[int]
    TOTAL_TOKENS_FIELD_NUMBER: _ClassVar[int]
    LATENCY_MS_FIELD_NUMBER: _ClassVar[int]
    input_tokens: int
    output_tokens: int
    total_tokens: int
    latency_ms: int
    def __init__(self, input_tokens: _Optional[int] = ..., output_tokens: _Optional[int] = ..., total_tokens: _Optional[int] = ..., latency_ms: _Optional[int] = ...) -> None: ...

class GenerateTextRequest(_message.Message):
    __slots__ = ("meta", "tier", "system_instruction", "user_prompt", "attachments", "temperature", "max_output_tokens")
    META_FIELD_NUMBER: _ClassVar[int]
    TIER_FIELD_NUMBER: _ClassVar[int]
    SYSTEM_INSTRUCTION_FIELD_NUMBER: _ClassVar[int]
    USER_PROMPT_FIELD_NUMBER: _ClassVar[int]
    ATTACHMENTS_FIELD_NUMBER: _ClassVar[int]
    TEMPERATURE_FIELD_NUMBER: _ClassVar[int]
    MAX_OUTPUT_TOKENS_FIELD_NUMBER: _ClassVar[int]
    meta: CallerMetadata
    tier: ModelTier
    system_instruction: str
    user_prompt: str
    attachments: _containers.RepeatedCompositeFieldContainer[Attachment]
    temperature: float
    max_output_tokens: int
    def __init__(self, meta: _Optional[_Union[CallerMetadata, _Mapping[_Any, _Any]]] = ..., tier: _Optional[_Union[ModelTier, str]] = ..., system_instruction: _Optional[str] = ..., user_prompt: _Optional[str] = ..., attachments: _Optional[_Iterable[_Union[Attachment, _Mapping[_Any, _Any]]]] = ..., temperature: _Optional[float] = ..., max_output_tokens: _Optional[int] = ...) -> None: ...

class GenerateTextResponse(_message.Message):
    __slots__ = ("text", "usage", "model_used", "finish_reason", "used_fallback")
    TEXT_FIELD_NUMBER: _ClassVar[int]
    USAGE_FIELD_NUMBER: _ClassVar[int]
    MODEL_USED_FIELD_NUMBER: _ClassVar[int]
    FINISH_REASON_FIELD_NUMBER: _ClassVar[int]
    USED_FALLBACK_FIELD_NUMBER: _ClassVar[int]
    text: str
    usage: UsageMetadata
    model_used: str
    finish_reason: str
    used_fallback: bool
    def __init__(self, text: _Optional[str] = ..., usage: _Optional[_Union[UsageMetadata, _Mapping[_Any, _Any]]] = ..., model_used: _Optional[str] = ..., finish_reason: _Optional[str] = ..., used_fallback: _Optional[bool] = ...) -> None: ...

class GenerateStructuredRequest(_message.Message):
    __slots__ = ("meta", "tier", "system_instruction", "user_prompt", "attachments", "json_schema", "temperature", "max_output_tokens")
    META_FIELD_NUMBER: _ClassVar[int]
    TIER_FIELD_NUMBER: _ClassVar[int]
    SYSTEM_INSTRUCTION_FIELD_NUMBER: _ClassVar[int]
    USER_PROMPT_FIELD_NUMBER: _ClassVar[int]
    ATTACHMENTS_FIELD_NUMBER: _ClassVar[int]
    JSON_SCHEMA_FIELD_NUMBER: _ClassVar[int]
    TEMPERATURE_FIELD_NUMBER: _ClassVar[int]
    MAX_OUTPUT_TOKENS_FIELD_NUMBER: _ClassVar[int]
    meta: CallerMetadata
    tier: ModelTier
    system_instruction: str
    user_prompt: str
    attachments: _containers.RepeatedCompositeFieldContainer[Attachment]
    json_schema: str
    temperature: float
    max_output_tokens: int
    def __init__(self, meta: _Optional[_Union[CallerMetadata, _Mapping[_Any, _Any]]] = ..., tier: _Optional[_Union[ModelTier, str]] = ..., system_instruction: _Optional[str] = ..., user_prompt: _Optional[str] = ..., attachments: _Optional[_Iterable[_Union[Attachment, _Mapping[_Any, _Any]]]] = ..., json_schema: _Optional[str] = ..., temperature: _Optional[float] = ..., max_output_tokens: _Optional[int] = ...) -> None: ...

class GenerateStructuredResponse(_message.Message):
    __slots__ = ("json_payload", "usage", "model_used", "finish_reason", "used_fallback", "repaired")
    JSON_PAYLOAD_FIELD_NUMBER: _ClassVar[int]
    USAGE_FIELD_NUMBER: _ClassVar[int]
    MODEL_USED_FIELD_NUMBER: _ClassVar[int]
    FINISH_REASON_FIELD_NUMBER: _ClassVar[int]
    USED_FALLBACK_FIELD_NUMBER: _ClassVar[int]
    REPAIRED_FIELD_NUMBER: _ClassVar[int]
    json_payload: str
    usage: UsageMetadata
    model_used: str
    finish_reason: str
    used_fallback: bool
    repaired: bool
    def __init__(self, json_payload: _Optional[str] = ..., usage: _Optional[_Union[UsageMetadata, _Mapping[_Any, _Any]]] = ..., model_used: _Optional[str] = ..., finish_reason: _Optional[str] = ..., used_fallback: _Optional[bool] = ..., repaired: _Optional[bool] = ...) -> None: ...

class ChatMessage(_message.Message):
    __slots__ = ("role", "content")
    ROLE_FIELD_NUMBER: _ClassVar[int]
    CONTENT_FIELD_NUMBER: _ClassVar[int]
    role: ChatRole
    content: str
    def __init__(self, role: _Optional[_Union[ChatRole, str]] = ..., content: _Optional[str] = ...) -> None: ...

class ToolDeclaration(_message.Message):
    __slots__ = ("name", "description", "parameters_json_schema")
    NAME_FIELD_NUMBER: _ClassVar[int]
    DESCRIPTION_FIELD_NUMBER: _ClassVar[int]
    PARAMETERS_JSON_SCHEMA_FIELD_NUMBER: _ClassVar[int]
    name: str
    description: str
    parameters_json_schema: str
    def __init__(self, name: _Optional[str] = ..., description: _Optional[str] = ..., parameters_json_schema: _Optional[str] = ...) -> None: ...

class ChatStart(_message.Message):
    __slots__ = ("meta", "tier", "system_instruction", "history", "user_message", "tools", "temperature", "max_output_tokens", "max_tool_iterations")
    META_FIELD_NUMBER: _ClassVar[int]
    TIER_FIELD_NUMBER: _ClassVar[int]
    SYSTEM_INSTRUCTION_FIELD_NUMBER: _ClassVar[int]
    HISTORY_FIELD_NUMBER: _ClassVar[int]
    USER_MESSAGE_FIELD_NUMBER: _ClassVar[int]
    TOOLS_FIELD_NUMBER: _ClassVar[int]
    TEMPERATURE_FIELD_NUMBER: _ClassVar[int]
    MAX_OUTPUT_TOKENS_FIELD_NUMBER: _ClassVar[int]
    MAX_TOOL_ITERATIONS_FIELD_NUMBER: _ClassVar[int]
    meta: CallerMetadata
    tier: ModelTier
    system_instruction: str
    history: _containers.RepeatedCompositeFieldContainer[ChatMessage]
    user_message: str
    tools: _containers.RepeatedCompositeFieldContainer[ToolDeclaration]
    temperature: float
    max_output_tokens: int
    max_tool_iterations: int
    def __init__(self, meta: _Optional[_Union[CallerMetadata, _Mapping[_Any, _Any]]] = ..., tier: _Optional[_Union[ModelTier, str]] = ..., system_instruction: _Optional[str] = ..., history: _Optional[_Iterable[_Union[ChatMessage, _Mapping[_Any, _Any]]]] = ..., user_message: _Optional[str] = ..., tools: _Optional[_Iterable[_Union[ToolDeclaration, _Mapping[_Any, _Any]]]] = ..., temperature: _Optional[float] = ..., max_output_tokens: _Optional[int] = ..., max_tool_iterations: _Optional[int] = ...) -> None: ...

class ToolCallResult(_message.Message):
    __slots__ = ("call_id", "tool_name", "result_json", "is_error")
    CALL_ID_FIELD_NUMBER: _ClassVar[int]
    TOOL_NAME_FIELD_NUMBER: _ClassVar[int]
    RESULT_JSON_FIELD_NUMBER: _ClassVar[int]
    IS_ERROR_FIELD_NUMBER: _ClassVar[int]
    call_id: str
    tool_name: str
    result_json: str
    is_error: bool
    def __init__(self, call_id: _Optional[str] = ..., tool_name: _Optional[str] = ..., result_json: _Optional[str] = ..., is_error: _Optional[bool] = ...) -> None: ...

class ToolResultBatch(_message.Message):
    __slots__ = ("results",)
    RESULTS_FIELD_NUMBER: _ClassVar[int]
    results: _containers.RepeatedCompositeFieldContainer[ToolCallResult]
    def __init__(self, results: _Optional[_Iterable[_Union[ToolCallResult, _Mapping[_Any, _Any]]]] = ...) -> None: ...

class StreamChatRequest(_message.Message):
    __slots__ = ("start", "tool_result_batch")
    START_FIELD_NUMBER: _ClassVar[int]
    TOOL_RESULT_BATCH_FIELD_NUMBER: _ClassVar[int]
    start: ChatStart
    tool_result_batch: ToolResultBatch
    def __init__(self, start: _Optional[_Union[ChatStart, _Mapping[_Any, _Any]]] = ..., tool_result_batch: _Optional[_Union[ToolResultBatch, _Mapping[_Any, _Any]]] = ...) -> None: ...

class StatusEvent(_message.Message):
    __slots__ = ("stage", "tool_names")
    STAGE_FIELD_NUMBER: _ClassVar[int]
    TOOL_NAMES_FIELD_NUMBER: _ClassVar[int]
    stage: str
    tool_names: _containers.RepeatedScalarFieldContainer[str]
    def __init__(self, stage: _Optional[str] = ..., tool_names: _Optional[_Iterable[str]] = ...) -> None: ...

class TextDelta(_message.Message):
    __slots__ = ("text",)
    TEXT_FIELD_NUMBER: _ClassVar[int]
    text: str
    def __init__(self, text: _Optional[str] = ...) -> None: ...

class ToolCallRequest(_message.Message):
    __slots__ = ("call_id", "tool_name", "arguments_json")
    CALL_ID_FIELD_NUMBER: _ClassVar[int]
    TOOL_NAME_FIELD_NUMBER: _ClassVar[int]
    ARGUMENTS_JSON_FIELD_NUMBER: _ClassVar[int]
    call_id: str
    tool_name: str
    arguments_json: str
    def __init__(self, call_id: _Optional[str] = ..., tool_name: _Optional[str] = ..., arguments_json: _Optional[str] = ...) -> None: ...

class ToolCallBatch(_message.Message):
    __slots__ = ("calls",)
    CALLS_FIELD_NUMBER: _ClassVar[int]
    calls: _containers.RepeatedCompositeFieldContainer[ToolCallRequest]
    def __init__(self, calls: _Optional[_Iterable[_Union[ToolCallRequest, _Mapping[_Any, _Any]]]] = ...) -> None: ...

class DoneEvent(_message.Message):
    __slots__ = ("full_text", "usage", "model_used", "finish_reason", "executed_tools", "used_fallback")
    FULL_TEXT_FIELD_NUMBER: _ClassVar[int]
    USAGE_FIELD_NUMBER: _ClassVar[int]
    MODEL_USED_FIELD_NUMBER: _ClassVar[int]
    FINISH_REASON_FIELD_NUMBER: _ClassVar[int]
    EXECUTED_TOOLS_FIELD_NUMBER: _ClassVar[int]
    USED_FALLBACK_FIELD_NUMBER: _ClassVar[int]
    full_text: str
    usage: UsageMetadata
    model_used: str
    finish_reason: str
    executed_tools: _containers.RepeatedScalarFieldContainer[str]
    used_fallback: bool
    def __init__(self, full_text: _Optional[str] = ..., usage: _Optional[_Union[UsageMetadata, _Mapping[_Any, _Any]]] = ..., model_used: _Optional[str] = ..., finish_reason: _Optional[str] = ..., executed_tools: _Optional[_Iterable[str]] = ..., used_fallback: _Optional[bool] = ...) -> None: ...

class StreamChatResponse(_message.Message):
    __slots__ = ("status", "delta", "tool_call_batch", "done")
    STATUS_FIELD_NUMBER: _ClassVar[int]
    DELTA_FIELD_NUMBER: _ClassVar[int]
    TOOL_CALL_BATCH_FIELD_NUMBER: _ClassVar[int]
    DONE_FIELD_NUMBER: _ClassVar[int]
    status: StatusEvent
    delta: TextDelta
    tool_call_batch: ToolCallBatch
    done: DoneEvent
    def __init__(self, status: _Optional[_Union[StatusEvent, _Mapping[_Any, _Any]]] = ..., delta: _Optional[_Union[TextDelta, _Mapping[_Any, _Any]]] = ..., tool_call_batch: _Optional[_Union[ToolCallBatch, _Mapping[_Any, _Any]]] = ..., done: _Optional[_Union[DoneEvent, _Mapping[_Any, _Any]]] = ...) -> None: ...
