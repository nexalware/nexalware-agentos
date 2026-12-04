"""Approvals by voice: before the agent pushes code or posts in Slack, it asks out loud.

The person answers "yes", "no", or "yes for this task" (which allows the same kind of action
until the task ends, where the engine allows it). Silence or anything unclear is a no.
"""

from __future__ import annotations

import re
from collections.abc import Callable

import settings
from ears import Ears
from mouth import Mouth

from nexalware_agentos import Approval, ApprovalRequest

YES = ("yes", "yeah", "yep", "sure", "okay", "ok", "go ahead", "do it", "please do")
NO = ("no", "nope", "don't", "do not", "stop", "cancel", "wait")
FOR_TASK = ("for this task", "for the task", "to all", "for all", "every time")


def understand(answer: str) -> tuple[bool | None, bool]:
    """Read a spoken answer.

    Args:
        answer: What the person said, as text.

    Returns:
        (decision, for_task): decision is True for yes, False for no and None when unclear;
        for_task is True when they allowed it for the rest of the task.
    """
    words = " " + re.sub(r"[^a-z' ]", " ", answer.lower()) + " "
    if any(f" {no} " in words for no in NO):
        return False, False
    if any(f" {yes} " in words for yes in YES):
        return True, any(phrase in words for phrase in FOR_TASK)
    return None, False


def question_for(request: ApprovalRequest) -> str:
    """Put an approval request into one short spoken question.

    Args:
        request: What the agent wants to do.

    Returns:
        The question to say out loud.
    """
    wants = request.asks or f"use {request.tool.replace('_', ' ')}"
    if request.repeat:
        return (
            f"I already did this once in this task: {wants}. Should I do it again? Say yes or no."
        )
    if request.can_approve_for_run:
        return f"Before I go on, I need to {wants}. Say yes, no, or yes for this task."
    return f"Before I go on, I need to {wants}. Say yes or no."


def ask_by_voice(ears: Ears, mouth: Mouth) -> Callable[[ApprovalRequest], Approval]:
    """Make an approver that asks the person out loud and listens for the answer.

    Args:
        ears: The microphone; the name listener is paused while asking.
        mouth: The voice that asks.

    Returns:
        An approver for ``Agent(approver=...)``.
    """

    def approver(request: ApprovalRequest) -> Approval:
        print(f"  exact action: {request.summary}", flush=True)
        with ears.paused():
            for attempt in range(2):
                mouth.say(
                    question_for(request) if attempt == 0 else "Sorry, was that a yes or a no?"
                )
                decision, for_task = understand(ears.hear(settings.WAIT_FOR_ANSWER_SECONDS))
                if decision is not None:
                    break
            else:
                mouth.say("I didn't hear a clear answer, so I won't do that.")
                return Approval(False, reason="No clear answer by voice", approver="voice")
        if not decision:
            mouth.say("Okay, I won't.")
            return Approval(False, reason="The person said no by voice", approver="voice")
        return Approval(
            True,
            for_run=for_task and request.can_approve_for_run,
            confirm_repeat=request.repeat,
            approver="voice",
        )

    return approver
