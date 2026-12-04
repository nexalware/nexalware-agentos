"""The loop that makes it feel like Siri: sleep until the name is heard, ask, work, report.

While the agent works on a task, the assistant keeps listening for its name. Calling it then
lets the person stop the task, or add something to it, without waiting.
"""

from __future__ import annotations

import logging
import re
import threading
import time

from brain import build_agent
from ears import Ears
from mouth import Mouth

from nexalware_agentos import AgentRun, NexalwareError

STOP_WORDS = ("stop", "cancel", "never mind", "forget it")
GOODBYE_WORDS = ("goodbye", "go to sleep", "shut down", "turn off")
log = logging.getLogger("assistant")


def says_any(text: str, phrases: tuple[str, ...]) -> bool:
    """Tell whether spoken text contains any of the phrases as whole words.

    Args:
        text: What the person said.
        phrases: Words or short phrases to look for.

    Returns:
        True when one of them was said.
    """
    words = " " + re.sub(r"[^a-z' ]", " ", text.lower()) + " "
    return any(f" {phrase} " in words for phrase in phrases)


class Assistant:
    """A voice assistant that wakes on its name and does tasks with an agent."""

    def __init__(self) -> None:
        """Set up the microphone, the voice and the agent."""
        self.ears = Ears()
        self.mouth = Mouth(self.ears)
        self.agent = build_agent(self.ears, self.mouth)
        self.stop = threading.Event()
        self.conversation = f"voice-{time.strftime('%Y-%m-%d')}"
        self.task: AgentRun[str] | None = None
        self.worker: threading.Thread | None = None

    def busy(self) -> bool:
        """Tell whether the agent is still working on a task."""
        return self.worker is not None and self.worker.is_alive()

    def run(self) -> None:
        """Listen for the name until the person says goodbye or presses Ctrl+C."""
        self.mouth.say("Ready. Say agent whenever you need me.")
        try:
            while self.ears.wait_for_name(self.stop):
                if self.busy():
                    self.while_working()
                else:
                    self.new_task()
        finally:
            self.close()

    def new_task(self) -> None:
        """Ask what the person wants, then start working on it in the background."""
        self.mouth.say("Yes? What do you want me to do?")
        command = self.ears.hear()
        if not command:
            self.mouth.say("I didn't catch that. Call me again when you're ready.")
            return
        print(f"You: {command}", flush=True)
        if says_any(command, GOODBYE_WORDS):
            self.mouth.say("Goodbye.")
            self.stop.set()
            return
        self.mouth.say("Working on it.")
        self.worker = threading.Thread(target=self.work, args=(command,), name="task", daemon=True)
        self.worker.start()

    def work(self, command: str) -> None:
        """Run one task with the agent and say how it went.

        Args:
            command: What the person asked, as text.
        """
        try:
            with self.agent.stream(command, thread=self.conversation) as task:
                self.task = task
                reply = task.result()
            log.info(
                "task done: steps=%d tools=%d cost=%s",
                reply.steps,
                reply.tool_calls,
                reply.cost_usd,
            )
            self.mouth.say(reply.text)
        except RuntimeError:
            log.info("task cancelled")
        except NexalwareError as error:
            log.error("task failed: %s (%s)", error, getattr(error, "code", ""))
            self.mouth.say("Something went wrong, so I stopped. The details are in the log file.")
        finally:
            self.task = None

    def while_working(self) -> None:
        """Let the person stop the running task, or add to it."""
        self.mouth.say("I'm still working on it. Say stop to cancel, or tell me what to add.")
        heard = self.ears.hear()
        task = self.task
        if not heard or task is None:
            self.mouth.say("Okay, I'll keep going.")
            return
        print(f"You: {heard}", flush=True)
        if says_any(heard, STOP_WORDS):
            task.cancel()
            self.mouth.say("Stopped.")
            return
        task.send(heard)
        self.mouth.say("Got it, I'll add that.")

    def close(self) -> None:
        """Stop listening and cancel any task still running."""
        self.stop.set()
        if self.task is not None:
            self.task.cancel()
