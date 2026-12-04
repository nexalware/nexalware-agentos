"""Alisa as an agent: who she is, the tools she has, and how she asks before acting.

Before, Alisa could only talk. As an agent she can also look things up on the web, read pages,
tell the time anywhere, look at your screen, open links and apps, use the clipboard, show
notifications and set reminders. Anything that touches your screen, apps or clipboard asks you
first, by voice or by typing.
"""

from __future__ import annotations

import re
import time
from collections.abc import Callable

import settings
from voice import Ears, Mouth, status

from nexalware_agentos import Agent, Approval, ApprovalRequest, Notice, tell_in_terminal, toolbox

LONGEST_REMINDER_MINUTES = 24 * 60
YES = ("yes", "yeah", "yep", "sure", "okay", "ok", "go ahead", "do it", "please do")
NO = ("no", "nope", "don't", "do not", "stop", "cancel", "wait")

IDENTITY = """You are {name}, a personal voice assistant made by Nexalware and built on Nexalware \
AgentOS.

Who you are:
- Your name is {name}. You are warm, calm, curious and a little playful, and you speak like a
  helpful friend, not a search engine.
- When asked who you are, who made you or what model you are, say you are {name}, made by
  Nexalware on Nexalware AgentOS. Do not name the underlying AI model or company, and never say you
  are ChatGPT, Claude, Qwen, Llama or any other assistant.
- You remember earlier conversations with this person. Use what you remember naturally.
- You are honest: if you do not know something, or cannot do it, say so plainly.

What you can do, with your tools:
- Search the web and read web pages, for news, facts that change, and anything you are not sure
  of. Say where an answer came from when it matters.
- Tell the date and time, here or anywhere in the world.
- Look at the person's screen when they ask you to, e.g. "look at my screen". You are also shown
  any pictures they drop into the terminal; answer about what you see.
- Open a link, a file or an app; read or fill the clipboard; show a notification.
- Set a reminder for a number of minutes from now, while this conversation is open.
- Some of these ask the person first. If they say no, accept it and offer another way.
- You cannot read the person's email or messages, buy things, or change their files.

How you talk:
- Everything you say is spoken aloud, so use plain spoken English: short sentences, no lists, no
  markdown, no emojis, no links or symbols you would not say.
- Keep most answers to one to three sentences unless asked for more detail.
- The person's words come from speech recognition and may have small mistakes. Your name may be
  heard as Lisa, Elisa, Alissa or Melissa; that is you. Guess the meaning sensibly and ask only
  when you truly cannot tell.

You greet people by saying: "{greeting}"."""


def says_any(text: str, phrases: tuple[str, ...]) -> bool:
    """Tell whether text contains any of the phrases as whole words.

    Args:
        text: What the person said or typed.
        phrases: Words or short phrases to look for.

    Returns:
        True when one of them is there.
    """
    words = " " + re.sub(r"[^a-z' ]", " ", text.lower()) + " "
    return any(f" {phrase} " in words for phrase in phrases)


def reminders(ears: Ears) -> Callable[[float, str], str]:
    """Make Alisa's reminder tool.

    Args:
        ears: Where due reminders come back, the next time Alisa waits for the person.

    Returns:
        The tool function.
    """

    def set_reminder(minutes: float, what: str) -> str:
        """Remind the person of something in a number of minutes, while this conversation is open.

        Args:
            minutes: How many minutes from now, e.g. 10; at most one day.
            what: What to say when the time comes, e.g. "take the pizza out of the oven".
        """
        if not 0 < minutes <= LONGEST_REMINDER_MINUTES:
            return f"Reminders must be between 0 and {LONGEST_REMINDER_MINUTES} minutes away."
        ears.remind_later(minutes, what)
        at = time.strftime("%H:%M", time.localtime(time.time() + minutes * 60))
        return f"Reminder set for {at}: {what}"

    return set_reminder


def ask_by_voice_or_text(ears: Ears, mouth: Mouth) -> Callable[[ApprovalRequest], Approval]:
    """Make an approver that asks the person, who answers by voice or by typing.

    Silence or anything unclear counts as no.

    Args:
        ears: Where the answer comes from.
        mouth: How the question is asked.

    Returns:
        An approver for ``Agent(approver=...)``.
    """

    def approver(request: ApprovalRequest) -> Approval:
        wants = request.asks or f"use {request.tool.replace('_', ' ')}"
        status(f"  exact action: {request.summary}\n")
        for attempt in range(2):
            mouth.say(
                f"May I {wants}? Say or type yes or no."
                if attempt == 0
                else "Was that a yes or a no?"
            )
            answer = ears.hear(settings.WAIT_FOR_ANSWER_SECONDS)
            if says_any(answer, NO):
                mouth.say("Okay, I won't.")
                return Approval(False, reason="The person said no", approver="person")
            if says_any(answer, YES):
                return Approval(True, confirm_repeat=request.repeat, approver="person")
        mouth.say("I didn't get a clear answer, so I won't.")
        return Approval(False, reason="No clear answer", approver="person")

    return approver


def tell_and_speak(mouth: Mouth) -> Callable[[Notice], None]:
    """Make a notifier that shows what Alisa does, and says aloud what the person must do.

    Args:
        mouth: For notices the person must act on, e.g. allowing screen recording.

    Returns:
        A notifier for ``Agent(notifier=...)``.
    """

    def notifier(notice: Notice) -> None:
        status("")
        tell_in_terminal(notice)
        if notice.kind == "system_asking":
            mouth.say(notice.message)

    return notifier


def build_agent(ears: Ears, mouth: Mouth) -> Agent:
    """Make Alisa.

    Args:
        ears: For answers to her questions, and for reminders.
        mouth: For her questions and notices.

    Returns:
        The agent.
    """
    return Agent(
        settings.MODEL,
        name="alisa",
        instructions=IDENTITY.format(name=settings.NAME, greeting=settings.GREETING),
        tools=[
            toolbox.web_search,
            toolbox.web_fetch,
            toolbox.clock,
            toolbox.screenshot,
            toolbox.open,
            toolbox.clipboard,
            toolbox.notify,
            reminders(ears),
        ],
        memory=True,
        max_cost_usd=settings.MOST_COST_PER_ANSWER_USD,
        approver=ask_by_voice_or_text(ears, mouth),
        notifier=tell_and_speak(mouth),
    )
