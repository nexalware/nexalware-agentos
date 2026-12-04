"""The microphone: hears the wake name, records what the person says, and turns it into text.

The name is heard on this computer by a small offline model (Vosk), so nothing leaves the
computer until the person has called the assistant. What they say after that is turned into
text by the engine (``audio.transcribe``), which is more accurate.
"""

from __future__ import annotations

import io
import json
import logging
import re
import threading
import time
import wave
from collections.abc import Iterator
from contextlib import contextmanager

import settings
import sounddevice as sd
from vosk import KaldiRecognizer, Model, SetLogLevel

from nexalware_agentos import NexalwareError, audio

RATE = 16000
BLOCK = 4000
log = logging.getLogger("assistant")


def said_name(text: str) -> bool:
    """Tell whether a piece of recognised speech contains the assistant's name.

    Args:
        text: What the offline model heard.

    Returns:
        True when any of the wake words was heard.
    """
    return any(word in settings.WAKE_WORDS for word in re.findall(r"[a-z']+", text.lower()))


def as_wav(frames: list[bytes]) -> bytes:
    """Wrap raw microphone samples in a WAV file.

    Args:
        frames: 16-bit mono samples at 16 kHz, in order.

    Returns:
        The WAV file's bytes.
    """
    buffer = io.BytesIO()
    with wave.open(buffer, "wb") as out:
        out.setnchannels(1)
        out.setsampwidth(2)
        out.setframerate(RATE)
        out.writeframes(b"".join(frames))
    return buffer.getvalue()


class Ears:
    """Owns the microphone, so only one part of the assistant listens at a time.

    The name listener runs whenever nobody else needs the microphone. Asking a yes or no
    question, or speaking, pauses it with :meth:`paused`, so the assistant never wakes
    itself up with its own voice.
    """

    def __init__(self) -> None:
        """Load the offline model that listens for the name."""
        SetLogLevel(-1)
        self._model = Model(str(settings.WAKE_MODEL))
        self._lock = threading.RLock()
        self._free = threading.Event()
        self._free.set()
        self._pauses = 0
        self._pauses_lock = threading.Lock()

    @contextmanager
    def paused(self) -> Iterator[None]:
        """Stop listening for the name while the block runs; safe to nest and from any thread."""
        with self._pauses_lock:
            self._pauses += 1
            self._free.clear()
        try:
            with self._lock:
                yield
        finally:
            with self._pauses_lock:
                self._pauses -= 1
                if self._pauses == 0:
                    self._free.set()

    def wait_for_name(self, stop: threading.Event) -> bool:
        """Listen until the person says the assistant's name.

        Args:
            stop: Set it to stop listening, e.g. when the program closes.

        Returns:
            True when the name was heard; False when stopped.
        """
        while not stop.is_set():
            if not self._free.wait(timeout=0.5):
                continue
            with self._lock:
                if self._hear_name(stop):
                    return True
        return False

    def _hear_name(self, stop: threading.Event) -> bool:
        """Read the microphone until the name is heard, someone needs it, or stop is set."""
        recognizer = KaldiRecognizer(self._model, RATE)
        with sd.RawInputStream(
            samplerate=RATE, blocksize=BLOCK, dtype="int16", channels=1
        ) as stream:
            while not stop.is_set() and self._free.is_set():
                data, _ = stream.read(BLOCK)
                if recognizer.AcceptWaveform(bytes(data)):
                    heard = json.loads(recognizer.Result()).get("text", "")
                else:
                    heard = json.loads(recognizer.PartialResult()).get("partial", "")
                if said_name(heard):
                    return True
        return False

    def hear(self, wait_seconds: float = settings.WAIT_FOR_COMMAND_SECONDS) -> str:
        """Record what the person says next, until they pause, and return it as text.

        Args:
            wait_seconds: How long to wait for them to start talking.

        Returns:
            What they said, or "" when they said nothing or it could not be understood.
        """
        with self._lock:
            recording = self._record(wait_seconds)
        if recording is None:
            return ""
        try:
            return audio.transcribe(recording, media_type="audio/wav", language="en").text.strip()
        except NexalwareError as error:
            log.warning("transcription failed: %s (%s)", error, getattr(error, "code", ""))
            return ""

    def _record(self, wait_seconds: float) -> bytes | None:
        """Record from the first word until the person pauses; None when nobody spoke."""
        recognizer = KaldiRecognizer(self._model, RATE)
        frames: list[bytes] = []
        began = time.monotonic()
        talking = False
        with sd.RawInputStream(
            samplerate=RATE, blocksize=BLOCK, dtype="int16", channels=1
        ) as stream:
            while True:
                data, _ = stream.read(BLOCK)
                frames.append(bytes(data))
                finished = recognizer.AcceptWaveform(bytes(data))
                heard = json.loads(recognizer.Result() if finished else recognizer.PartialResult())
                talking = talking or bool(heard.get("text") or heard.get("partial"))
                waited = time.monotonic() - began
                if not talking and waited > wait_seconds:
                    return None
                if not talking:
                    frames = frames[-2:]
                if talking and (finished or waited > settings.LONGEST_COMMAND_SECONDS):
                    return as_wav(frames)
