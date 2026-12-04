"""The agent: what it knows, which tools it has, and how it asks and tells the person things."""

from __future__ import annotations

from collections.abc import Callable

import servers
import settings
from approvals import ask_by_voice
from ears import Ears
from mouth import Mouth
from sign_in import sign_in_in_browser

from nexalware_agentos import Agent, Notice, tell_in_terminal, toolbox

INSTRUCTIONS = f"""You are a voice agent on the person's computer, built with Nexalware AgentOS. The
person wakes you by saying "agent".

What you do:
- You start in the project folder {settings.PROJECT_FOLDER}. Use the computer's terminal and
  files for git work.
- To push code: check `git status` and the current branch first. If there are changes that are
  not committed, tell the person what they are and commit them only if they asked you to. Then
  push. Never force-push, and never push to a branch the person did not mean.
- Use the github tools to look at the repository on GitHub, e.g. the commits you pushed, to link
  to them.
- Use the slack tools to post in {settings.SLACK_CHANNEL}. A community update says, in a
  friendly tone, what is new and why it matters, in a few short lines, with a link to the
  commits or release on GitHub. Write it for the community, not for developers of the project.
- If something fails, stop and explain it; do not try risky fixes.

How you talk:
- The person speaks to you; their words come from speech recognition and may have small
  mistakes. Guess the meaning sensibly.
- Your final answer is spoken aloud: two to four short sentences in plain words, no markdown, no
  lists, no links or code read aloud. Say what you did and anything the person needs to do."""


def tell_and_speak(mouth: Mouth) -> Callable[[Notice], None]:
    """Make a notifier that shows every notice in the terminal and says the urgent ones.

    Args:
        mouth: The voice for notices the person must act on.

    Returns:
        A notifier for ``Agent(notifier=...)``.
    """

    def notifier(notice: Notice) -> None:
        tell_in_terminal(notice)
        if notice.kind == "system_asking":
            mouth.say(notice.message)

    return notifier


def build_agent(ears: Ears, mouth: Mouth) -> Agent:
    """Make the assistant's agent.

    Args:
        ears: The microphone, for yes or no answers.
        mouth: The voice, for questions and notices.

    Returns:
        The agent, with the whole computer, GitHub and Slack.
    """
    return Agent(
        name="voice-github-slack-agent",
        start_in_folder=settings.PROJECT_FOLDER,
        instructions=INSTRUCTIONS,
        tools=[toolbox.computer, *servers.ALL],
        memory=True,
        approver=ask_by_voice(ears, mouth),
        notifier=tell_and_speak(mouth),
        ask_to_sign_in=sign_in_in_browser(mouth),
    )
