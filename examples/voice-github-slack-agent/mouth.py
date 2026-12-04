"""The voice: says things out loud, and prints them too, so nothing is lost if speech fails."""

from __future__ import annotations

import logging
import re
import threading

import settings
from ears import Ears

from nexalware_agentos import NexalwareError, audio

SPEECH_CHUNK = 190
log = logging.getLogger("assistant")


def chunks(text: str) -> list[str]:
    """Split text into sentence groups short enough for the speech model.

    Args:
        text: What to say.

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


class Mouth:
    """Speaks one thing at a time, with the name listener paused so it never wakes itself."""

    def __init__(self, ears: Ears) -> None:
        """Speak through the given microphone owner.

        Args:
            ears: Paused while speaking.
        """
        self._ears = ears
        self._lock = threading.Lock()

    def say(self, text: str) -> None:
        """Print text and say it out loud; if speaking fails, the printed text still reaches them.

        Args:
            text: Plain spoken words, no markdown.
        """
        print(f"{settings.NAME}: {text}", flush=True)
        with self._lock, self._ears.paused():
            for part in chunks(text):
                try:
                    audio.speak(part, voice=settings.VOICE).play()
                except (NexalwareError, RuntimeError) as error:
                    log.warning("speaking failed: %s", error)
                    return
