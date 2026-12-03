"""Speech to text and text to speech through the engine, with the same fallback as chat."""

from __future__ import annotations

import os
import shutil
import subprocess
import sys
import tempfile
from collections.abc import Sequence
from dataclasses import dataclass
from pathlib import Path

from nexalware_agentos._engine import Engine, default_engine
from nexalware_agentos._proto import engine_pb2 as pb
from nexalware_agentos.models import Labels, _labels, list_models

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

    def play(self) -> None:
        """Play the audio with the system's player and wait until it ends.

        Raises:
            RuntimeError: No player was found: afplay on macOS, PowerShell on Windows
                (WAV only), or paplay, aplay or ffplay on Linux.
        """
        suffix = {"audio/wav": ".wav", "audio/mpeg": ".mp3", "audio/flac": ".flac"}
        with tempfile.TemporaryDirectory() as folder:
            path = self.save(Path(folder) / f"speech{suffix.get(self.media_type, '.wav')}")
            subprocess.run(_player(path), check=True, capture_output=True)


@dataclass(frozen=True, slots=True)
class Voice:
    """One voice of one speech model.

    Attributes:
        name: e.g. ``diana``.
        model: The speech model, e.g. ``groq/canopylabs/orpheus-v1-english``.
        provider: e.g. ``groq``.
        usable: The provider is configured, so the voice can be used now.
        formats: Audio formats the model returns, e.g. ``("wav",)``.
        default: The model's default voice.
    """

    name: str
    model: str
    provider: str = ""
    usable: bool = True
    formats: tuple[str, ...] = ()
    default: bool = False


VoiceInput = str | Voice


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


def list_voices(*, usable_only: bool = False, engine: Engine | None = None) -> list[Voice]:
    """List every voice of every speech model, in the engine's order of preference."""
    voices = [
        Voice(
            name=name,
            model=m.model,
            provider=m.model.split("/", 1)[0],
            usable=m.usable,
            formats=m.formats,
            default=i == 0,
        )
        for m in list_models(engine=engine)
        if m.kind == "speech"
        for i, name in enumerate(m.voices)
    ]
    return [v for v in voices if v.usable or not usable_only]


def named_voices(*, engine: Engine | None = None) -> dict[str, list[Voice]]:
    """Return the voices named in nexalware.toml, each with its voices in the order tried."""
    response = (engine or default_engine()).call(
        "ListModels", pb.ListModelsRequest(), pb.ListModelsResponse, 10
    )
    return {
        n.name: [
            Voice(name=c.voice, model=c.model, provider=c.model.split("/", 1)[0]) for c in n.voices
        ]
        for n in response.named_voices
    }


def preview(
    voice: Voice | str,
    text: str = "Hello! This is how I sound. I hope you like my voice.",
    *,
    engine: Engine | None = None,
) -> Speech:
    """Speak a sample with exactly one voice, with no fallback, to hear how it sounds."""
    return speak(text, voice=[voice], engine=engine)


def speak(
    text: str,
    *,
    voice: VoiceInput | Sequence[VoiceInput] | None = None,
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
        voice: A voice name or ``Voice``, or several in order of preference, e.g.
            ``["diana", "nova"]``. A name may be used by any model that has it; a ``Voice``
            only by its model. A name from ``[models.voices]`` in nexalware.toml means its
            voices in order. Omit for each model's default voice.
        format: ``wav``, ``mp3``, ``flac`` or ``ogg``.
        model: A text-to-speech model, or ``nexalware/speech`` for the best available.
        labels: Who and what the call is for, for usage records. With ``thread`` set, a
            conversation that had to switch voice keeps the new one until an hour idle.
        timeout: Seconds for the whole call, fallbacks included.
        engine: A specific engine; the local one by default.

    Raises:
        NexalwareError: The engine's ``code`` says why, e.g. ``invalid_request``.
    """
    request = pb.SpeakRequest(model=model, text=text, format=format)
    wanted = [voice] if isinstance(voice, (str, Voice)) else list(voice or ())
    if any(isinstance(v, Voice) for v in wanted):
        request.choices.extend(
            pb.VoiceChoice(model=v.model, voice=v.name)
            if isinstance(v, Voice)
            else pb.VoiceChoice(voice=v)
            for v in wanted
        )
    elif len(wanted) == 1:
        request.voice = str(wanted[0])
    else:
        request.voices.extend(str(v) for v in wanted)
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


def _player(path: Path) -> list[str]:
    """Return the command that plays an audio file on this system."""
    if sys.platform == "darwin":
        return ["afplay", str(path)]
    if sys.platform == "win32":
        script = f"(New-Object Media.SoundPlayer '{path}').PlaySync()"
        return ["powershell", "-NoProfile", "-Command", script]
    for name, args in (
        ("paplay", []),
        ("aplay", ["-q"]),
        ("ffplay", ["-nodisp", "-autoexit", "-loglevel", "quiet"]),
    ):
        if shutil.which(name):
            return [name, *args, str(path)]
    raise RuntimeError("no audio player found; install pulseaudio-utils, alsa-utils or ffmpeg")


def _choice(voice: VoiceInput) -> pb.VoiceChoice:
    """Convert a voice name or Voice to the protocol's choice."""
    if isinstance(voice, Voice):
        return pb.VoiceChoice(model=voice.model, voice=voice.name)
    return pb.VoiceChoice(voice=voice)
