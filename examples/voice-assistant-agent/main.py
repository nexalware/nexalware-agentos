"""Alisa, the agent: talk or type to her, show her pictures, and she answers and acts.

Run ``python main.py`` and choose how she answers, or ``python main.py --reply voice``.
"""

from __future__ import annotations

import argparse
import logging
import os
import sys
import time

os.environ.setdefault("GRPC_VERBOSITY", "ERROR")

import settings
from brain import build_agent, says_any
from voice import WAITING, Ears, Mouth, Reminder, status

from nexalware_agentos import NexalwareError, models

GOODBYES = ("goodbye", "bye", "exit", "quit")
FORGET = ("forget everything", "forget all of it", "forget what i told you")
log = logging.getLogger("alisa")


def choose_mode(given: str | None) -> str:
    """Return the reply mode, asking when none was given.

    Args:
        given: The ``--reply`` option, if any.

    Returns:
        ``"voice"``, ``"text"`` or ``"both"``.
    """
    if given:
        return given
    options = {"1": "voice", "2": "text", "3": "both"}
    while True:
        picked = input(f"How should {settings.NAME} answer? 1) voice  2) text  3) both: ").strip()
        if picked in options:
            return options[picked]
        if picked in options.values():
            return picked


def check_ready() -> None:
    """Start the engine if needed, and stop with steps when the speech model is missing."""
    status("Starting the engine...")
    models.list_models()
    if not settings.SPEECH_MODEL.exists():
        sys.exit(
            "The speech detection model is missing. Download it once:\n"
            f"  curl -L --create-dirs -o {settings.SPEECH_MODEL} {settings.SPEECH_MODEL_URL}"
        )


def main() -> None:
    """Listen, think, act and answer until the person says goodbye."""
    logging.basicConfig(
        filename=settings.LOG_FILE,
        level=logging.INFO,
        format="%(asctime)s %(levelname)s %(message)s",
    )
    parser = argparse.ArgumentParser(description=f"Talk to {settings.NAME}.")
    parser.add_argument("--reply", choices=["voice", "text", "both"], help="how she answers")
    mode = choose_mode(parser.parse_args().reply)
    check_ready()
    ears = Ears()
    mouth = Mouth(mode)
    alisa = build_agent(ears, mouth)
    status(f"{settings.NAME} is ready ({mode} replies).\n")
    status("  Talk to her, or type a message and press Enter.\n")
    status(
        "  To show a picture, drop the file here (add a question if you like) and press Enter.\n"
    )
    status(
        "  Say 'forget everything' to clear what she remembers; 'goodbye' or Ctrl+C to stop.\n\n"
    )
    mouth.say(settings.GREETING)
    while True:
        status(WAITING)
        turn = ears.listen()
        if isinstance(turn, Reminder):
            mouth.say(f"A reminder: {turn.what}")
            continue
        if turn is None:
            continue
        began = time.monotonic()
        try:
            heard = ears.text_of(turn)
            if not heard:
                status("I did not catch that, try again.\n")
                continue
            if says_any(heard, FORGET):
                alisa.forget(settings.MEMORY_THREAD)
                mouth.say("Done. I've forgotten everything we talked about.")
                continue
            images = ears.take_images()
            status(
                f"Looking at {len(images)} picture(s)..."
                if images
                else f"{settings.NAME} is thinking..."
            )
            streamed = mode in ("text", "both")
            if streamed:
                status(f"{settings.NAME}: ")
            reply = alisa.run(
                heard,
                images=images,
                thread=settings.MEMORY_THREAD,
                on_text=(lambda text: print(text, end="", flush=True)) if streamed else None,
            )
            if streamed:
                print(flush=True)
            log.info(
                "answered: steps=%d tools=%d cost=%s", reply.steps, reply.tool_calls, reply.cost_usd
            )
            thought = time.monotonic() - began
            mouth.say(reply.text.strip(), shown=streamed)
        except NexalwareError as err:
            log.error("could not answer: %s (%s)", err, err.code)
            status("\nSorry, I couldn't answer that. Please try again in a moment.\n")
            continue
        status(f"(answered in {thought:.1f}s)\n\n")
        if says_any(heard, GOODBYES):
            break


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        print("\nBye.")
        sys.exit(0)
