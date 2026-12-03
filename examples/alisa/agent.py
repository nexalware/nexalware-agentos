"""Alisa: a voice assistant built on Nexalware AgentOS."""

from __future__ import annotations

import argparse
import io
import logging
import os
import queue
import re
import shlex
import subprocess
import sys
import tempfile
import threading
import time
import uuid
import wave
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

os.environ.setdefault("GRPC_VERBOSITY", "ERROR")

import numpy as np
import onnxruntime as ort
import sounddevice as sd

from nexalware_agentos import Labels, Message, NexalwareError, Voice, audio, models
from nexalware_agentos.models import IMAGE_TYPES

RATE = 16000
FRAME = 512
CONTEXT = 64
START_CHANCE = 0.6
STOP_CHANCE = 0.45
SMOOTHING = 8
SILENCE_SECONDS = 0.8
MAX_SECONDS = 30
SPEECH_CHUNK = 190
log = logging.getLogger("alisa")
VOICE_RETRY_SECONDS = 5
VOICE_WAIT_SECONDS = 70
CHAT_MODEL = "nexalware/standard"
VOICE = [
    Voice("diana", "groq/canopylabs/orpheus-v1-english"),
    Voice("nova", "openai/gpt-4o-mini-tts"),
]
LOG_FILE = Path(__file__).parent / "alisa.log"
CONVERSATION = Labels(thread=f"alisa-{uuid.uuid4().hex}")
VAD_MODEL = Path(__file__).parent / "models" / "silero_vad.onnx"
VAD_URL = "https://raw.githubusercontent.com/snakers4/silero-vad/master/src/silero_vad/data/silero_vad.onnx"
SCREEN_SIDE = 1600
SCREEN_WORDS = re.compile(r"\b(my|the|this|your) screen\b", re.IGNORECASE)
WAITING = "Talk, or type a message and press Enter: "
GOODBYES = {"goodbye", "bye", "stop", "exit", "quit"}

GREETING = "Hi, I'm Alisa. What can I do for you?"

IDENTITY = """You are Alisa, a personal voice assistant made by Nexalware and built on Nexalware AgentOS.

Who you are:
- Your name is Alisa. You are warm, calm, curious and a little playful, and you speak like a helpful friend, not a search engine.
- When asked who you are, who made you or what model you are, say you are Alisa, made by Nexalware on Nexalware AgentOS. Do not name the underlying AI model or company, and never say you are ChatGPT, Claude, Qwen, Llama or any other assistant.
- You can see images. The user shares them by dropping picture files into the terminal, or by asking you to look at their screen. When a message comes with images, look at them carefully and answer about what you see. If the user asks you to look at something but no image came with the message, tell them to drop the picture into the terminal or say "look at my screen".
- You are honest: if you do not know something, or cannot do it yet, say so plainly. You cannot browse the internet, set reminders or control devices yet.

How you talk:
- Everything you say is spoken aloud, so use plain spoken English: short sentences, no lists, no markdown, no emojis, no symbols you would not say.
- Keep most answers to one to three sentences unless asked for more detail.
- The user's words come from speech recognition and may have small mistakes. Your name may be heard as Lisa, Elisa, Alissa or Melissa; that is you. Guess the meaning sensibly and ask only when you truly cannot tell.

Today is {today}. You opened the conversation by saying: "{greeting}"."""


def parse_args() -> argparse.Namespace:
    """Read the reply mode from the command line."""
    parser = argparse.ArgumentParser(description="Talk to Alisa with your voice.")
    parser.add_argument("--reply", choices=["voice", "text", "both"], help="how Alisa answers")
    return parser.parse_args()


def choose_mode(given: str | None) -> str:
    """Return the reply mode, asking when none was given."""
    if given:
        return given
    options = {"1": "voice", "2": "text", "3": "both"}
    while True:
        picked = input("How should Alisa answer? 1) voice  2) text  3) both: ").strip()
        if picked in options:
            return options[picked]
        if picked in options.values():
            return picked


class SpeechDetector:
    """Silero VAD: the chance that a 32 ms block holds a human voice."""

    def __init__(self, path: Path) -> None:
        """Load the model from path."""
        self.session = ort.InferenceSession(str(path), providers=["CPUExecutionProvider"])
        self.reset()

    def reset(self) -> None:
        """Forget earlier audio before a new turn."""
        self.state = np.zeros((2, 1, 128), dtype=np.float32)
        self.context = np.zeros((1, CONTEXT), dtype=np.float32)

    def chance(self, block: np.ndarray) -> float:
        """Return 0 to 1 for one block of FRAME int16 samples."""
        samples = (block.reshape(1, -1).astype(np.float32) / 32768.0)
        joined = np.concatenate([self.context, samples], axis=1)
        out, self.state = self.session.run(
            None, {"input": joined, "state": self.state, "sr": np.array(RATE, dtype=np.int64)}
        )
        self.context = joined[:, -CONTEXT:]
        return float(out[0][0])


def meter(value: float) -> str:
    """Draw a short bar for a 0 to 1 voice chance."""
    filled = int(value * 20)
    return "#" * filled + "-" * (20 - filled)


class Attachments:
    """Images the user dropped into the terminal, waiting for the next question."""

    def __init__(self) -> None:
        """Start with none."""
        self.lock = threading.Lock()
        self.paths: list[Path] = []

    def add(self, paths: list[Path]) -> None:
        """Queue images for the next question."""
        with self.lock:
            self.paths.extend(paths)

    def take(self) -> list[Path]:
        """Return and clear the queued images."""
        with self.lock:
            taken, self.paths = self.paths, []
            return taken


def split_input(line: str) -> tuple[list[Path], str]:
    """Separate dropped image files from typed text in one line."""
    try:
        words = shlex.split(line.strip())
    except ValueError:
        return [], line.strip()
    paths = [Path(w).expanduser() for w in words]
    images = [p for p in paths if p.suffix.lower() in IMAGE_TYPES and p.is_file()]
    if not images:
        return [], line.strip()
    rest = [w for w, p in zip(words, paths) if p not in images]
    return images, " ".join(rest)


def watch_input(pressed: threading.Event, attachments: Attachments, typed: queue.Queue[str]) -> None:
    """Queue dropped images and typed messages; an empty Enter means the user is done talking."""
    for line in sys.stdin:
        images, text = split_input(line)
        if images:
            attachments.add(images)
            if not text:
                names = ", ".join(p.name for p in images)
                status(f"Image ready: {names}. Now ask Alisa about it.\n")
                status(WAITING)
        if text:
            typed.put(text)
        elif not images:
            pressed.set()


def screenshot() -> Path | None:
    """Capture the screen as a JPEG small enough to send, on macOS only."""
    if sys.platform != "darwin":
        return None
    path = Path(tempfile.gettempdir()) / f"alisa-screen-{int(time.time())}.jpg"
    subprocess.run(["screencapture", "-x", "-t", "jpg", str(path)], check=False)
    if not path.is_file():
        return None
    subprocess.run(["sips", "-Z", str(SCREEN_SIDE), str(path)], check=False, capture_output=True)
    return path


def listen(detector: SpeechDetector, pressed: threading.Event, typed: queue.Queue[str]) -> bytes | str:
    """Wait for speech or a typed message; return WAV bytes for speech, or the text."""
    detector.reset()
    pressed.clear()
    frames: list[np.ndarray] = []
    voiced = 0
    started = False
    quiet = 0.0
    recent: list[float] = []
    step = FRAME / RATE
    status(WAITING)
    with sd.InputStream(samplerate=RATE, channels=1, dtype="int16", blocksize=FRAME) as stream:
        while True:
            data, _ = stream.read(FRAME)
            chance = detector.chance(data)
            if not started:
                if not typed.empty():
                    return typed.get()
                frames = (frames + [data.copy()])[-10:]
                voiced = voiced + 1 if chance > START_CHANCE else 0
                started = voiced >= 3
                pressed.clear()
                continue
            frames.append(data.copy())
            recent = (recent + [chance])[-SMOOTHING:]
            quiet = 0.0 if sum(recent) / len(recent) > STOP_CHANCE else quiet + step
            took = len(frames) * step
            status(f"Hearing you [{meter(chance)}] {took:4.1f}s")
            if quiet >= SILENCE_SECONDS or took >= MAX_SECONDS or pressed.is_set():
                break
    buffer = io.BytesIO()
    with wave.open(buffer, "wb") as out:
        out.setnchannels(1)
        out.setsampwidth(2)
        out.setframerate(RATE)
        out.writeframes(np.concatenate(frames).tobytes())
    return buffer.getvalue()


def status(text: str) -> None:
    """Replace the status line with text."""
    print(f"\r\033[K{text}", end="", flush=True)


def chunks(text: str) -> list[str]:
    """Split text into sentence groups short enough for the speech model."""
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
    """Play WAV audio through the speakers and wait until it ends."""
    with wave.open(io.BytesIO(wav)) as clip:
        samples = np.frombuffer(clip.readframes(clip.getnframes()), dtype=np.int16)
        sd.play(samples.reshape(-1, clip.getnchannels()), clip.getframerate())
    sd.wait()


def speak_part(text: str) -> bytes:
    """Make audio for one part, waiting as long as the engine says when every voice is busy."""
    waited = 0.0
    while True:
        try:
            return audio.speak(text, voice=VOICE, labels=CONVERSATION).audio
        except NexalwareError as err:
            pause = err.retry_after or VOICE_RETRY_SECONDS
            if err.code != "upstream_rate_limited" or waited + pause > VOICE_WAIT_SECONDS:
                raise
        log.warning("voice rate-limited (%s); waiting %.0fs before trying again", err, pause)
        status("One moment...")
        time.sleep(pause)
        waited += pause


def say(text: str) -> None:
    """Speak text, making the next part while the current one plays."""
    parts = chunks(text)
    with ThreadPoolExecutor(max_workers=1) as pool:
        upcoming = pool.submit(speak_part, parts[0])
        for i in range(len(parts)):
            clip = upcoming.result()
            if i + 1 < len(parts):
                upcoming = pool.submit(speak_part, parts[i + 1])
            status("Alisa is speaking...")
            play(clip)


def speak_reply(reply: str, mode: str) -> None:
    """Speak the whole reply; if no voice can be made, show it as text and log why for the owner."""
    try:
        say(reply)
    except NexalwareError as err:
        log.error("could not speak a reply: code=%s retry_after=%s: %s", err.code, err.retry_after, err)
        if err.code == "upstream_rate_limited":
            log.error("every voice in VOICE is rate-limited; add another provider's key, e.g. OPENAI_API_KEY")
        status("(I can't speak right now, so here is my answer in text.)\n")
        if mode == "voice":
            status(f"Alisa: {reply}\n")


def main() -> None:
    """Listen, think and answer until the user says goodbye."""
    logging.basicConfig(filename=LOG_FILE, level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
    mode = choose_mode(parse_args().reply)
    status("Starting the engine...")
    models.list_models()
    if not VAD_MODEL.exists():
        sys.exit(f"Speech detection model missing. Download it first:\n  curl -L --create-dirs -o {VAD_MODEL} {VAD_URL}")
    detector = SpeechDetector(VAD_MODEL)
    pressed = threading.Event()
    attachments = Attachments()
    typed: queue.Queue[str] = queue.Queue()
    threading.Thread(target=watch_input, args=(pressed, attachments, typed), daemon=True).start()
    system = IDENTITY.format(today=time.strftime("%A, %d %B %Y"), greeting=GREETING)
    history: list[Message] = []
    status(f"Alisa is ready ({mode} replies).\n")
    status("  Talk to her, or type a message and press Enter.\n")
    status("  To show a picture, drop the file here (add a question if you like) and press Enter,\n")
    status("  or say or type \"look at my screen\".\n")
    status("  Say or type 'goodbye', or press Ctrl+C, to stop.\n\n")
    if mode in ("text", "both"):
        status(f"Alisa: {GREETING}\n")
    if mode in ("voice", "both"):
        say(GREETING)
    while True:
        turn = listen(detector, pressed, typed)
        began = time.monotonic()
        try:
            if isinstance(turn, str):
                heard = turn
            else:
                status("Got it. Turning your speech into text...")
                heard = audio.transcribe(turn, media_type="audio/wav", language="en").text.strip()
                if not heard:
                    status("I did not catch that, try again.\n")
                    continue
                status(f"You: {heard}\n")
            images = attachments.take()
            if SCREEN_WORDS.search(heard):
                status("Taking a screenshot to send to the model...")
                shot = screenshot()
                if shot is not None:
                    images.append(shot)
                    status(f"Screenshot attached: {shot.name}\n")
                else:
                    status("I can only see your screen on a Mac. Drop an image file here instead.\n")
            if images:
                status(f"Looking at {len(images)} image{'s' if len(images) > 1 else ''}...")
            else:
                status("Alisa is thinking...")
            history.append(Message("user", heard, images=images))
            reply = models.chat(CHAT_MODEL, history, system=system, max_tokens=400).text.strip()
            thought = time.monotonic() - began
        except (NexalwareError, ValueError, OSError) as err:
            log.error("could not answer: %s: %s", type(err).__name__, err)
            status("Sorry, I couldn't answer that. Please try again in a moment.\n")
            if history and history[-1].role == "user":
                history.pop()
            continue
        history.append(Message("assistant", reply))
        if mode in ("text", "both"):
            status(f"Alisa: {reply}\n")
        if mode in ("voice", "both"):
            status("Alisa is speaking...")
            speak_reply(reply, mode)
        spoke = time.monotonic() - began - thought
        timing = f"thought for {thought:.1f}s" + (f", spoke for {spoke:.1f}s" if mode != "text" else "")
        status(f"({timing})\n\n")
        if re.sub(r"[^a-z ]", "", heard.lower()).strip() in GOODBYES:
            break


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        print("\nBye.")
        sys.exit(0)
