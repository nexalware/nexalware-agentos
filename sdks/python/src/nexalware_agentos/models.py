"""Chat with any model or tier through the engine, with fallback and circuit breakers."""

from __future__ import annotations

import os
from collections.abc import Iterator, Sequence
from dataclasses import dataclass, field
from pathlib import Path
from types import TracebackType
from typing import Literal, TypeAlias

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


IMAGE_TYPES = {
    ".png": "image/png",
    ".jpg": "image/jpeg",
    ".jpeg": "image/jpeg",
    ".gif": "image/gif",
    ".webp": "image/webp",
}


@dataclass(frozen=True, slots=True)
class Image:
    """An image to send with a message.

    Attributes:
        data: The image file's bytes, at most 5 MiB.
        media_type: ``image/png``, ``image/jpeg``, ``image/gif`` or ``image/webp``.
    """

    data: bytes
    media_type: str

    @classmethod
    def open(cls, path: str | os.PathLike[str]) -> Image:
        """Read an image file; its type comes from the extension."""
        source = Path(path)
        media_type = IMAGE_TYPES.get(source.suffix.lower())
        if media_type is None:
            raise ValueError(
                f"unknown image type {source.suffix!r}; known: {', '.join(IMAGE_TYPES)}"
            )
        return cls(source.read_bytes(), media_type)

    @classmethod
    def from_bytes(cls, data: bytes) -> Image:
        """Wrap image bytes, reading the type from the bytes themselves."""
        if data.startswith(b"\x89PNG\r\n\x1a\n"):
            return cls(data, "image/png")
        if data.startswith(b"\xff\xd8\xff"):
            return cls(data, "image/jpeg")
        if data[:6] in (b"GIF87a", b"GIF89a"):
            return cls(data, "image/gif")
        if data[:4] == b"RIFF" and data[8:12] == b"WEBP":
            return cls(data, "image/webp")
        raise ValueError("not a PNG, JPEG, GIF or WebP image")


ImageInput: TypeAlias = "Image | bytes | str | os.PathLike[str]"


@dataclass(frozen=True, slots=True)
class Message:
    """One message of a conversation.

    Attributes:
        role: ``system``, ``user`` or ``assistant``.
        text: The message text.
        images: Images for a user message: file paths, bytes or ``Image``; any number.
    """

    role: Role
    text: str
    images: Sequence[ImageInput] = field(default_factory=tuple)


@dataclass(frozen=True, slots=True)
class Labels:
    """Who and what a call is for, written to the engine's usage records.

    Attributes:
        user: Your end user, e.g. a customer id.
        thread: A conversation id.
        agent: The agent making the call.
        run: One run of an agent or workflow.
    """

    user: str = ""
    thread: str = ""
    agent: str = ""
    run: str = ""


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
        served_model: The exact model the provider ran, e.g. a dated version; may be empty.
    """

    text: str
    model: str
    provider: str
    finish_reason: str
    usage: Usage
    fallback: bool
    downgraded: bool
    id: str
    served_model: str = ""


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
    labels: Labels | None = None,
    timeout: float | None = None,
    engine: Engine | None = None,
) -> Reply:
    """Get one reply from the best available model.

    Args:
        model: ``<provider>/<model>`` or a tier: ``nexalware/frontier``,
            ``nexalware/standard`` or ``nexalware/small``; ``nexalware/agent`` picks
            models that are good at using tools.
        prompt: A user message, or the whole conversation so any model that takes
            over on fallback sees the same history. Messages may carry images.
        system: Instructions placed before the conversation.
        max_tokens: Upper bound on reply tokens.
        temperature: Sampling temperature.
        stop: Up to 4 stop sequences.
        fallback_models: Replace the configured fallbacks; empty turns fallback off.
        allow_downgrade: Let a lower tier answer when the requested tier cannot.
        labels: Who and what the call is for, for usage records.
        timeout: Seconds for the whole call, fallbacks included.
        engine: A specific engine; the local one by default.

    Raises:
        NexalwareError: The engine's ``code`` says why, e.g. ``no_model_available``.
    """
    request = _request(
        model,
        prompt,
        system,
        max_tokens,
        temperature,
        stop,
        fallback_models,
        allow_downgrade,
        labels,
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
        served_model=response.served_model,
    )


class Stream:
    """A streamed reply: iterate it for text as it is written.

    After the first piece of text, ``model`` and ``provider`` name who answers; after
    the last, ``usage``, ``finish_reason`` and ``served_model`` are set. Closing it, or leaving a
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
        self.served_model = ""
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
                self.served_model = event.completed.served_model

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
    labels: Labels | None = None,
    timeout: float | None = None,
    engine: Engine | None = None,
) -> Stream:
    """Stream one reply; fallback to another model happens only before the first text.

    Takes the same arguments as :func:`chat`.
    """
    request = _request(
        model,
        prompt,
        system,
        max_tokens,
        temperature,
        stop,
        fallback_models,
        allow_downgrade,
        labels,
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
    labels: Labels | None = None,
) -> pb.ChatRequest:
    """Build the protocol request."""
    conversation = [Message("user", prompt)] if isinstance(prompt, str) else list(prompt)
    if system is not None:
        conversation.insert(0, Message("system", system))
    request = pb.ChatRequest(
        model=model,
        messages=[_message(m) for m in conversation],
        stop=list(stop),
        allow_downgrade=allow_downgrade,
    )
    if labels is not None:
        request.labels.CopyFrom(_labels(labels))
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


def _image(image: ImageInput) -> Image:
    """Turn a path, bytes or Image into an Image."""
    if isinstance(image, Image):
        return image
    if isinstance(image, bytes):
        return Image.from_bytes(image)
    return Image.open(image)


def _message(m: Message) -> pb.Message:
    """Convert one message, images first and then its text."""
    if isinstance(m.images, (str, bytes, os.PathLike, Image)):
        raise TypeError('images must be a list, e.g. images=["photo.jpg"]')
    content = [
        pb.ContentPart(image=pb.Image(media_type=i.media_type, data=i.data))
        for i in map(_image, m.images)
    ]
    if m.text or not content:
        content.append(pb.ContentPart(text=m.text))
    return pb.Message(role=_ROLES[m.role], content=content)


def _labels(labels: Labels) -> pb.CallLabels:
    """Convert call labels."""
    return pb.CallLabels(user=labels.user, thread=labels.thread, agent=labels.agent, run=labels.run)
