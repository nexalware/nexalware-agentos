"""Alisa's ears and mouth: the microphone, typed messages, dropped pictures and her voice.

Speech detection uses Silero VAD (2 MB, MIT), which knows when you stop talking even with a fan
or traffic in the background. Typing works at the same time as talking: whatever comes first is
the next turn.
"""

from __future__ import annotations

import io
import logging
import queue
import re
import shlex
import sys
import threading
import time
import wave
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from pathlib import Path

import numpy as np
import onnxruntime as ort
import settings
import sounddevice as sd

from nexalware_agentos import Labels, NexalwareError, audio
from nexalware_agentos.models import IMAGE_TYPES

RATE = 16000
FRAME = 512
CONTEXT = 64
START_CHANCE = 0.6
STOP_CHANCE = 0.45
SMOOTHING = 8
SPEECH_CHUNK = 190
VOICE_RETRY_SECONDS = 5
VOICE_WAIT_SECONDS = 70
WAITING = "Talk, or type a message and press Enter: "
VOICE_LABELS = Labels(thread=settings.MEMORY_THREAD)
log = logging.getLogger("alisa")


def status(text: str) -> None:
    """Replace the status line with text.

    Args:
        text: What to show; end it with a newline to keep it on screen.
    """
    print(f"\r\033[K{text}", end="", flush=True)


def meter(value: float) -> str:
    """Draw a short bar for a 0 to 1 voice chance.

    Args:
        value: The chance that the last block held a voice.

    Returns:
        Twenty characters, filled in proportion.
    """
    filled = int(value * 20)
    return "#" * filled + "-" * (20 - filled)


@dataclass(frozen=True)
class Reminder:
    """A reminder that came due while Alisa was waiting for you.

    Attributes:
        what: What to remind you of, in her words.
    """

    what: str


class SpeechDetector:
    """Silero VAD: the chance that a 32 ms block holds a human voice."""

    def __init__(self, path: Path) -> None:
        """Load the model.

        Args:
            path: The ``silero_vad.onnx`` file.
        """
        self.session = ort.InferenceSession(str(path), providers=["CPUExecutionProvider"])
        self.reset()

    def reset(self) -> None:
        """Forget earlier audio before a new turn."""
        self.state = np.zeros((2, 1, 128), dtype=np.float32)
        self.context = np.zeros((1, CONTEXT), dtype=np.float32)

    def chance(self, block: np.ndarray) -> float:
        """Rate one block of sound.

        Args:
            block: FRAME samples of 16-bit audio.

        Returns:
            0 to 1: how likely the block holds a voice.
        """
        samples = block.reshape(1, -1).astype(np.float32) / 32768.0
        joined = np.concatenate([self.context, samples], axis=1)
        out, self.state = self.session.run(
            None, {"input": joined, "state": self.state, "sr": np.array(RATE, dtype=np.int64)}
        )
        self.context = joined[:, -CONTEXT:]
        return float(out[0][0])


def split_input(line: str) -> tuple[list[Path], str]:
    """Separate dropped image files from typed text in one line.

    Args:
        line: One line from the terminal.

    Returns:
        The image files, and the rest of the line as text.
    """
    try:
        words = shlex.split(line.strip())
    except ValueError:
        return [], line.strip()
    paths = [Path(w).expanduser() for w in words]
    images = [p for p in paths if p.suffix.lower() in IMAGE_TYPES and p.is_file()]
    if not images:
        return [], line.strip()
    rest = [w for w, p in zip(words, paths, strict=True) if p not in images]
    return images, " ".join(rest)


class Ears:
    """Everything Alisa takes in: speech, typed messages, dropped pictures and due reminders."""

    def __init__(self) -> None:
        """Load speech detection and start reading the terminal in the background."""
        self.detector = SpeechDetector(settings.SPEECH_MODEL)
        self.pressed = threading.Event()
        self.typed: queue.Queue[str] = queue.Queue()
        self.due: queue.Queue[Reminder] = queue.Queue()
        self.lock = threading.Lock()
        self.images: list[Path] = []
        threading.Thread(target=self.watch_terminal, name="terminal", daemon=True).start()

    def watch_terminal(self) -> None:
        """Queue typed messages and dropped pictures; an empty Enter ends what you are saying."""
        for line in sys.stdin:
            images, text = split_input(line)
            if images:
                with self.lock:
                    self.images.extend(images)
                if not text:
                    status(f"Image ready: {', '.join(p.name for p in images)}. Now ask about it.\n")
                    status(WAITING)
            if text:
                self.typed.put(text)
            elif not images:
                self.pressed.set()

    def take_images(self) -> list[Path]:
        """Return the pictures dropped since the last question, and clear them.

        Returns:
            The image files, oldest first.
        """
        with self.lock:
            taken, self.images = self.images, []
            return taken

    def remind_later(self, minutes: float, what: str) -> None:
        """Bring a reminder back after some minutes, the next time Alisa is waiting for you.

        Args:
            minutes: How long from now.
            what: What to remind you of.
        """
        timer = threading.Timer(minutes * 60, self.due.put, args=(Reminder(what),))
        timer.daemon = True
        timer.start()

    def listen(self, wait: float | None = None) -> bytes | str | Reminder | None:
        """Wait for speech, a typed message or a due reminder.

        Args:
            wait: The most seconds to wait for you to start; ``None`` waits as long as it takes.

        Returns:
            WAV audio for speech, the text for a typed message, the reminder, or ``None`` when
            nothing came in time.
        """
        self.detector.reset()
        self.pressed.clear()
        frames: list[np.ndarray] = []
        voiced = 0
        started = False
        quiet = 0.0
        recent: list[float] = []
        step = FRAME / RATE
        waited = 0.0
        with sd.InputStream(samplerate=RATE, channels=1, dtype="int16", blocksize=FRAME) as stream:
            while True:
                data, _ = stream.read(FRAME)
                chance = self.detector.chance(data)
                if not started:
                    if not self.typed.empty():
                        return self.typed.get()
                    if not self.due.empty():
                        return self.due.get()
                    waited += step
                    if wait is not None and waited > wait:
                        return None
                    frames = ([*frames, data.copy()])[-10:]
                    voiced = voiced + 1 if chance > START_CHANCE else 0
                    started = voiced >= 3
                    self.pressed.clear()
                    continue
                frames.append(data.copy())
                recent = ([*recent, chance])[-SMOOTHING:]
                quiet = 0.0 if sum(recent) / len(recent) > STOP_CHANCE else quiet + step
                took = len(frames) * step
                status(f"Hearing you [{meter(chance)}] {took:4.1f}s")
                if (
                    quiet >= settings.SILENCE_SECONDS
                    or took >= settings.LONGEST_TURN_SECONDS
                    or self.pressed.is_set()
                ):
                    break
        buffer = io.BytesIO()
        with wave.open(buffer, "wb") as out:
            out.setnchannels(1)
            out.setsampwidth(2)
            out.setframerate(RATE)
            out.writeframes(np.concatenate(frames).tobytes())
        return buffer.getvalue()

    def text_of(self, turn: bytes | str) -> str:
        """Turn what you said into text; typed text stays as it is.

        Args:
            turn: WAV audio of speech, or typed text.

        Returns:
            The text; empty when nothing was understood.

        Raises:
            NexalwareError: The speech could not be turned into text.
        """
        if isinstance(turn, str):
            return turn.strip()
        status("Got it. Turning your speech into text...")
        heard = audio.transcribe(turn, media_type="audio/wav", language="en").text.strip()
        if heard:
            status(f"You: {heard}\n")
        return heard

    def hear(self, wait: float | None = None) -> str:
        """Wait for you to say or type something, and return it as text.

        Reminders that come due meanwhile stay queued for later.

        Args:
            wait: The most seconds to wait for you to start; ``None`` waits as long as it takes.

        Returns:
            What you said or typed; empty when nothing came in time or nothing was understood.
        """
        held: list[Reminder] = []
        try:
            while True:
                turn = self.listen(wait)
                if isinstance(turn, Reminder):
                    held.append(turn)
                    continue
                return "" if turn is None else self.text_of(turn)
        finally:
            for reminder in held:
                self.due.put(reminder)


def chunks(text: str) -> list[str]:
    """Split text into sentence groups short enough for the speech model.

    Args:
        text: The whole reply.

    Returns:
        Parts of at most SPEECH_CHUNK characters, split between sentences where possible.
    """
    parts: list[str] = []
    current = ""
    for sentence in re.split(r"(?<=[.!?])\s+", text.strip()):
        while len(sentence) > SPEECH_CHUNK:
            cut = sentence.rfind(" ", 0, SPEECH_CHUNK)
            cut = cut if cut > 0 else SPEECH_CHUNK
            parts.append(sentence[:cut])
            sentence = sentence[cut:].strip()
        if current and len(current) + len(sentence) + 1 > SPEECH_CHUNK:
            parts.append(current)
            current = sentence
        else:
            current = f"{current} {sentence}".strip()
    if current:
        parts.append(current)
    return parts


def play(wav: bytes) -> None:
    """Play WAV audio through the speakers and wait until it ends.

    Args:
        wav: The audio.
    """
    with wave.open(io.BytesIO(wav)) as clip:
        samples = np.frombuffer(clip.readframes(clip.getnframes()), dtype=np.int16)
        sd.play(samples.reshape(-1, clip.getnchannels()), clip.getframerate())
    sd.wait()


class Mouth:
    """Alisa's voice, and the text she shows, depending on how you asked her to answer."""

    def __init__(self, mode: str) -> None:
        """Choose how she answers.

        Args:
            mode: ``"voice"``, ``"text"`` or ``"both"``.
        """
        self.mode = mode

    def speak_part(self, text: str) -> bytes:
        """Make audio for one part, waiting as long as the engine says when every voice is busy.

        Args:
            text: One part of a reply.

        Returns:
            WAV audio.

        Raises:
            NexalwareError: No voice could be made in time.
        """
        waited = 0.0
        while True:
            try:
                return audio.speak(text, voice=settings.VOICE, labels=VOICE_LABELS).audio
            except NexalwareError as err:
                pause = err.retry_after or VOICE_RETRY_SECONDS
                if err.code != "upstream_rate_limited" or waited + pause > VOICE_WAIT_SECONDS:
                    raise
            log.warning("voice rate-limited; waiting %.0fs before trying again", pause)
            status("One moment...")
            time.sleep(pause)
            waited += pause

    def speak(self, text: str) -> None:
        """Speak text, making the next part while the current one plays.

        Args:
            text: What to say.

        Raises:
            NexalwareError: No voice could be made.
        """
        parts = chunks(text)
        with ThreadPoolExecutor(max_workers=1) as pool:
            upcoming = pool.submit(self.speak_part, parts[0])
            for i in range(len(parts)):
                clip = upcoming.result()
                if i + 1 < len(parts):
                    upcoming = pool.submit(self.speak_part, parts[i + 1])
                status(f"{settings.NAME} is speaking...")
                play(clip)

    def say(self, text: str, *, shown: bool = False) -> None:
        """Show and speak text, as the reply mode says; if no voice can be made, show it.

        Args:
            text: What Alisa says.
            shown: The text is already on screen, e.g. because it was streamed there.
        """
        if self.mode in ("text", "both") and not shown:
            status(f"{settings.NAME}: {text}\n")
        if self.mode == "text" or not text.strip():
            return
        try:
            self.speak(text)
        except NexalwareError as err:
            log.error("could not speak: code=%s retry_after=%s: %s", err.code, err.retry_after, err)
            if err.code == "upstream_rate_limited":
                log.error(
                    "every voice is rate-limited; add another provider's key, e.g. OPENAI_API_KEY"
                )
            status("(I can't speak right now, so here it is in text.)\n")
            if self.mode == "voice":
                status(f"{settings.NAME}: {text}\n")
