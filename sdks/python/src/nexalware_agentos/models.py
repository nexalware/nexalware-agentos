"""Chat with any model or tier through the engine, with fallback and circuit breakers."""

from __future__ import annotations

from collections.abc import Iterator, Sequence
from dataclasses import dataclass
from types import TracebackType
from typing import Literal

from nexalware_agentos._engine import Engine, StreamCall, default_engine, events
from nexalware_agentos._proto import engine_pb2 as pb

Role = Literal["system", "user", "assistant"]

_ROLES = {"system": pb.ROLE_SYSTEM, "user": pb.ROLE_USER, "assistant": pb.ROLE_ASSISTANT}
_FINISH = {
    pb.FINISH_REASON_STOP: "stop",
    pb.FINISH_REASON_LENGTH: "length",
    pb.FINISH_REASON_CONTENT_FILTER: "content_filter",
    pb.FINISH_REASON_OTHER: "other",
}


@dataclass(frozen=True, slots=True)
class Message:
    """One message of a conversation.

    Attributes:
        role: ``system``, ``user`` or ``assistant``.
        text: The message text.
    """

    role: Role
    text: str


@dataclass(frozen=True, slots=True)
class Usage:
    """Tokens used by one reply; cache reads and writes are part of ``input_tokens``."""

    input_tokens: int = 0
    output_tokens: int = 0
    cache_read_tokens: int = 0
    cache_write_tokens: int = 0


@dataclass(frozen=True, slots=True)
class Reply:
    """A completed reply.

    Attributes:
        text: The reply.
        model: The catalog model that answered, e.g. ``groq/qwen/qwen3.8-27b``.
        provider: The provider that answered.
        finish_reason: ``stop``, ``length``, ``content_filter`` or ``other``.
        usage: Tokens used.
        fallback: The first choice failed and another model answered.
        downgraded: A lower tier answered (only with ``allow_downgrade``).
        id: The engine's id for this call.
    """

    text: str
    model: str
    provider: str
    finish_reason: str
    usage: Usage
    fallback: bool
    downgraded: bool
    id: str


@dataclass(frozen=True, slots=True)
class ModelInfo:
    """One catalog model and whether its provider is configured.

    Attributes:
        kind: ``chat``, ``transcription`` or ``speech``. Tier, context window, output
            limit and inputs describe chat models only.
        voices: Speech models only; the first is the default.
        formats: Speech models only, e.g. ``("wav",)``.
    """

    model: str
    tier: str
    context_window: int
    max_output_tokens: int
    inputs: tuple[str, ...]
    usable: bool
    kind: str = "chat"
    voices: tuple[str, ...] = ()
    formats: tuple[str, ...] = ()


def chat(
    model: str,
    prompt: str | Sequence[Message],
    *,
    system: str | None = None,
    max_tokens: int | None = None,
    temperature: float | None = None,
    stop: Sequence[str] = (),
    fallback_models: Sequence[str] | None = None,
    allow_downgrade: bool = False,
    timeout: float | None = None,
    engine: Engine | None = None,
) -> Reply:
    """Get one reply from the best available model.

    Args:
        model: ``<provider>/<model>`` or a tier: ``nexalware/frontier``,
            ``nexalware/standard`` or ``nexalware/small``.
        prompt: A user message, or the whole conversation so any model that takes
            over on fallback sees the same history.
        system: Instructions placed before the conversation.
        max_tokens: Upper bound on reply tokens.
        temperature: Sampling temperature.
        stop: Up to 4 stop sequences.
        fallback_models: Replace the configured fallbacks; empty turns fallback off.
        allow_downgrade: Let a lower tier answer when the requested tier cannot.
        timeout: Seconds for the whole call, fallbacks included.
        engine: A specific engine; the local one by default.

    Raises:
        NexalwareError: The engine's ``code`` says why, e.g. ``no_model_available``.
    """
    request = _request(
        model, prompt, system, max_tokens, temperature, stop, fallback_models, allow_downgrade
    )
    response = (engine or default_engine()).call("Chat", request, pb.ChatResponse, timeout)
    return Reply(
        text=response.text,
        model=response.model,
        provider=response.provider,
        finish_reason=_FINISH.get(response.finish_reason, "other"),
        usage=_usage(response.usage),
        fallback=response.fallback,
        downgraded=response.downgraded,
        id=response.id,
    )


class Stream:
    """A streamed reply: iterate it for text as it is written.

    After the first piece of text, ``model`` and ``provider`` name who answers; after
    the last, ``usage`` and ``finish_reason`` are set. Closing it, or leaving a
    ``with`` block, cancels the call and stops billing at the provider.
    """

    def __init__(self, call: StreamCall[pb.ChatEvent]) -> None:
        self._call = call
        self._events = events(call)
        self.id = ""
        self.model = ""
        self.provider = ""
        self.fallback = False
        self.downgraded = False
        self.finish_reason: str | None = None
        self.usage: Usage | None = None
        self.text = ""

    def __iter__(self) -> Iterator[str]:
        """Yield reply text as it arrives."""
        for event in self._events:
            kind = event.WhichOneof("event")
            if kind == "started":
                s = event.started
                self.id, self.model, self.provider = s.id, s.model, s.provider
                self.fallback, self.downgraded = s.fallback, s.downgraded
            elif kind == "text":
                self.text += event.text.text
                yield event.text.text
            elif kind == "completed":
                self.finish_reason = _FINISH.get(event.completed.finish_reason, "other")
                self.usage = _usage(event.completed.usage)

    def close(self) -> None:
        """Cancel the call if it is still running."""
        self._call.cancel()

    def __enter__(self) -> Stream:
        return self

    def __exit__(
        self,
        exc_type: type[BaseException] | None,
        exc: BaseException | None,
        tb: TracebackType | None,
    ) -> None:
        self.close()


def stream(
    model: str,
    prompt: str | Sequence[Message],
    *,
    system: str | None = None,
    max_tokens: int | None = None,
    temperature: float | None = None,
    stop: Sequence[str] = (),
    fallback_models: Sequence[str] | None = None,
    allow_downgrade: bool = False,
    timeout: float | None = None,
    engine: Engine | None = None,
) -> Stream:
    """Stream one reply; fallback to another model happens only before the first text.

    Takes the same arguments as :func:`chat`.
    """
    request = _request(
        model, prompt, system, max_tokens, temperature, stop, fallback_models, allow_downgrade
    )
    return Stream((engine or default_engine()).stream("StreamChat", request, pb.ChatEvent, timeout))


def list_models(*, engine: Engine | None = None) -> list[ModelInfo]:
    """List catalog models in preference order and whether each is usable now."""
    response = (engine or default_engine()).call(
        "ListModels", pb.ListModelsRequest(), pb.ListModelsResponse, 10
    )
    return [
        ModelInfo(
            model=m.model,
            tier=m.tier,
            context_window=m.context_window,
            max_output_tokens=m.max_output_tokens,
            inputs=tuple(m.inputs),
            usable=m.usable,
            kind=m.kind or "chat",
            voices=tuple(m.voices),
            formats=tuple(m.formats),
        )
        for m in response.models
    ]


def _request(
    model: str,
    prompt: str | Sequence[Message],
    system: str | None,
    max_tokens: int | None,
    temperature: float | None,
    stop: Sequence[str],
    fallback_models: Sequence[str] | None,
    allow_downgrade: bool,
) -> pb.ChatRequest:
    """Build the protocol request."""
    conversation = [Message("user", prompt)] if isinstance(prompt, str) else list(prompt)
    if system is not None:
        conversation.insert(0, Message("system", system))
    request = pb.ChatRequest(
        model=model,
        messages=[
            pb.Message(role=_ROLES[m.role], content=[pb.ContentPart(text=m.text)])
            for m in conversation
        ],
        stop=list(stop),
        allow_downgrade=allow_downgrade,
    )
    if max_tokens is not None:
        request.max_tokens = max_tokens
    if temperature is not None:
        request.temperature = temperature
    if fallback_models is not None:
        request.fallback_models.CopyFrom(pb.FallbackModels(models=list(fallback_models)))
    return request


def _usage(usage: pb.Usage) -> Usage:
    """Convert protocol usage."""
    return Usage(
        input_tokens=usage.input_tokens,
        output_tokens=usage.output_tokens,
        cache_read_tokens=usage.cache_read_tokens,
        cache_write_tokens=usage.cache_write_tokens,
    )
