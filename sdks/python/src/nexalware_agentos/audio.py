"""Speech to text and text to speech through the engine, with the same fallback as chat."""

from __future__ import annotations

import os
from collections.abc import Sequence
from dataclasses import dataclass
from pathlib import Path

from nexalware_agentos._engine import Engine, default_engine
from nexalware_agentos._proto import engine_pb2 as pb
from nexalware_agentos.models import Labels, _labels

MEDIA_TYPES = {
    ".wav": "audio/wav",
    ".mp3": "audio/mpeg",
    ".ogg": "audio/ogg",
    ".opus": "audio/ogg",
    ".webm": "audio/webm",
    ".flac": "audio/flac",
    ".m4a": "audio/mp4",
    ".mp4": "audio/mp4",
}


@dataclass(frozen=True, slots=True)
class Transcript:
    """The text of a recording.

    Attributes:
        text: What was said.
        language: As the provider reported it, e.g. ``en`` or ``English``; empty if not.
        duration_seconds: Audio length the provider measured; None if not reported.
        model: The catalog model that answered.
        provider: The provider that answered.
        fallback: The first choice failed and another model answered.
        id: The engine's id for this call.
    """

    text: str
    language: str
    duration_seconds: float | None
    model: str
    provider: str
    fallback: bool
    id: str


@dataclass(frozen=True, slots=True)
class Speech:
    """Spoken audio.

    Attributes:
        audio: The audio file's bytes.
        media_type: e.g. ``audio/wav``.
        voice: The voice that spoke.
        model: The catalog model that answered.
        provider: The provider that answered.
        fallback: The first choice failed and another model answered.
        id: The engine's id for this call.
    """

    audio: bytes
    media_type: str
    voice: str
    model: str
    provider: str
    fallback: bool
    id: str

    def save(self, path: str | os.PathLike[str]) -> Path:
        """Write the audio to a file and return its path."""
        target = Path(path)
        target.write_bytes(self.audio)
        return target


def transcribe(
    audio: str | os.PathLike[str] | bytes,
    *,
    media_type: str | None = None,
    model: str = "nexalware/transcribe",
    language: str | None = None,
    labels: Labels | None = None,
    timeout: float | None = None,
    engine: Engine | None = None,
) -> Transcript:
    """Turn a recording of at most 25 MiB into text.

    Args:
        audio: A file path, or the file's bytes with ``media_type``.
        media_type: e.g. ``audio/ogg``; read from the file extension when omitted.
        model: A speech-to-text model, or ``nexalware/transcribe`` for the best available.
        language: Two-letter ISO 639-1 code, e.g. ``en``; omit to detect it.
        labels: Who and what the call is for, for usage records.
        timeout: Seconds for the whole call, fallbacks included.
        engine: A specific engine; the local one by default.

    Raises:
        ValueError: The media type is missing or unknown.
        NexalwareError: The engine's ``code`` says why, e.g. ``invalid_request``.
    """
    if isinstance(audio, bytes):
        data = audio
    else:
        path = Path(audio)
        media_type = media_type or MEDIA_TYPES.get(path.suffix.lower())
        data = path.read_bytes()
    if media_type is None:
        raise ValueError(f"pass media_type; known file types: {', '.join(sorted(MEDIA_TYPES))}")
    request = pb.TranscribeRequest(
        model=model, audio=data, media_type=media_type, language=language or ""
    )
    if labels is not None:
        request.labels.CopyFrom(_labels(labels))
    response = (engine or default_engine()).call(
        "Transcribe", request, pb.TranscribeResponse, timeout
    )
    return Transcript(
        text=response.text,
        language=response.language,
        duration_seconds=(
            response.duration_seconds if response.HasField("duration_seconds") else None
        ),
        model=response.model,
        provider=response.provider,
        fallback=response.fallback,
        id=response.id,
    )


def speak(
    text: str,
    *,
    voice: str | Sequence[str] | None = None,
    format: str = "wav",
    model: str = "nexalware/speech",
    labels: Labels | None = None,
    timeout: float | None = None,
    engine: Engine | None = None,
) -> Speech:
    """Turn up to 4000 characters of text into audio.

    A fallback model is used only if it offers one of the voices and the format.

    Args:
        text: What to say.
        voice: A voice, or voices in order of preference, e.g. ``["diana", "nova"]``;
            each model uses the first it offers. Omit for each model's default voice.
        format: ``wav``, ``mp3``, ``flac`` or ``ogg``.
        model: A text-to-speech model, or ``nexalware/speech`` for the best available.
        labels: Who and what the call is for, for usage records.
        timeout: Seconds for the whole call, fallbacks included.
        engine: A specific engine; the local one by default.

    Raises:
        NexalwareError: The engine's ``code`` says why, e.g. ``invalid_request``.
    """
    request = pb.SpeakRequest(model=model, text=text, format=format)
    if isinstance(voice, str):
        request.voice = voice
    elif voice is not None:
        request.voices.extend(voice)
    if labels is not None:
        request.labels.CopyFrom(_labels(labels))
    response = (engine or default_engine()).call("Speak", request, pb.SpeakResponse, timeout)
    return Speech(
        audio=response.audio,
        media_type=response.media_type,
        voice=response.voice,
        model=response.model,
        provider=response.provider,
        fallback=response.fallback,
        id=response.id,
    )
