from __future__ import annotations

import io
import json
import threading
import time
from collections.abc import Iterator

import pytest
from rich.console import Console

from nexalware_agentos import Agent, Engine, _chat, tool

MODEL = "fake/echo-2026"
pytestmark = pytest.mark.filterwarnings("ignore::nexalware_agentos.AgentAdvice")


def weather(city: str) -> str:
    """Get the weather in a city.

    Args:
        city: The city's name.
    """
    return f"{city} 31C"


def typed(monkeypatch: pytest.MonkeyPatch, *lines: str | type[BaseException]) -> list[str]:
    """Answer every prompt in turn with these lines; an exception type is raised instead."""
    queue: Iterator[str | type[BaseException]] = iter(lines)
    prompts: list[str] = []

    def answer(prompt: str = "") -> str:
        prompts.append(prompt)
        line = next(queue)
        if isinstance(line, type):
            raise line
        return line

    monkeypatch.setattr("builtins.input", answer)
    return prompts


def screen() -> tuple[Console, io.StringIO]:
    out = io.StringIO()
    return Console(file=out, width=100, force_terminal=False, highlight=False), out


def sent_texts() -> list[str]:
    from conftest import FakeOpenAI, _content

    messages = FakeOpenAI.last_body["messages"]
    assert isinstance(messages, list)
    return [_content(m) for m in messages[1:]]


def test_run_with_no_message_needs_a_person_at_a_terminal(
    engine: Engine, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setattr(_chat, "has_terminal", lambda: False)
    with pytest.raises(RuntimeError, match="no person is at a terminal"):
        Agent(MODEL, engine=engine).run()


def test_a_conversation_remembers_each_message_until_the_person_leaves(
    engine: Engine, monkeypatch: pytest.MonkeyPatch
) -> None:
    typed(monkeypatch, "My name is Ada.", "/cost", "What is my name?", "/exit")
    console, out = screen()
    agent = Agent(MODEL, name="talker", tools=[weather], engine=engine)

    last = _chat.talk(agent, None, console=console)

    assert last is not None and last.text == "You said: What is my name?"
    assert sent_texts() == ["My name is Ada.", "You said: My name is Ada.", "What is my name?"]
    shown = out.getvalue()
    assert "A  G  E  N  T  O  S" in shown and "The open-source operating system" in shown
    assert "1 answers so far" in shown and "Goodbye." in shown


def test_the_title_is_the_developers_and_the_conversation_is_forgotten_after(
    engine: Engine, monkeypatch: pytest.MonkeyPatch
) -> None:
    typed(monkeypatch, "Hi", "/exit")
    console, out = screen()
    agent = Agent(MODEL, name="alisa", tools=[weather], title="Alisa", engine=engine)

    _chat.talk(agent, None, thread="kept-only-with-memory", console=console)

    shown = out.getvalue()
    assert "Powered by Nexalware AgentOS" in shown and "A  G  E  N  T  O  S" not in shown
    assert "███████║██║     ██║███████╗███████║" in shown
    assert agent.forget("kept-only-with-memory") == 0


def test_keep_talking_starts_with_the_task_and_asks_in_the_terminal(
    engine: Engine, monkeypatch: pytest.MonkeyPatch
) -> None:
    ran: list[str] = []

    @tool(approval=True)
    def send_report(to: str) -> str:
        """Send the report to someone.

        Args:
            to: Who gets it.
        """
        ran.append(to)
        return "sent"

    prompts = typed(monkeypatch, "y", "/exit")
    console, out = screen()
    agent = Agent(MODEL, tools=[send_report], engine=engine)
    task = "call:" + json.dumps([["send_report", {"to": "Ada"}]])

    last = _chat.talk(agent, task, console=console)

    assert ran == ["Ada"] and last is not None and "Got: " in last.text
    assert "Your answer" in prompts[0]
    assert "\u276f call:" in out.getvalue()


def test_a_failure_is_shown_and_the_conversation_goes_on(
    engine: Engine, monkeypatch: pytest.MonkeyPatch
) -> None:
    typed(monkeypatch, "hello", KeyboardInterrupt, KeyboardInterrupt)
    console, out = screen()

    last = _chat.talk(Agent("nobody/none", engine=engine), None, console=console)

    shown = out.getvalue()
    assert last is None and "✗" in shown and "Press Ctrl+C again" in shown and "Goodbye." in shown


def test_answers_are_drawn_a_whole_block_at_a_time() -> None:
    ready, rest = _chat.split_blocks("# Title\n\nFirst para.\n\n```py\nx = 1\n\ny = 2\n")
    assert ready == "# Title\n\nFirst para.\n\n" and rest == "```py\nx = 1\n\ny = 2\n"
    ready, rest = _chat.split_blocks(rest + "```\n\nafter")
    assert ready == "```py\nx = 1\n\ny = 2\n```\n\n" and rest == "after"
    assert _chat.activity("find_files") == "Searching for files"
    assert _chat.activity("my_tool") == "Using my_tool"
    said = "Using Vercel: List projects"
    assert _chat.activity("vercel__list_projects", said) == said


def test_a_title_too_wide_or_with_other_letters_is_plain() -> None:
    from nexalware_agentos import _banner

    assert len(_banner.title_lines("Alisa", 100, "x")) == 7
    plain = _banner.title_lines("Émile", 100, "x")
    assert [line.plain for line in plain] == ["Émile", "x"]
    assert [line.plain for line in _banner.title_lines("Alisa", 20, "x")] == ["Alisa", "x"]


def test_commands_and_changes_are_drawn_short_under_the_agent(engine: Engine) -> None:
    from nexalware_agentos.agents import Notice

    console, out = screen()
    chat = _chat.Conversation(Agent(MODEL, title="Alisa", engine=engine), None, console)
    script = "cd /tmp && python3 - <<'E'\nimport re\nprint(re.findall('x', 'xx'))\nE"
    diff = "\n".join(f"   {n:>2} + line {n}" for n in range(1, 26))

    chat._tell(Notice(kind="command_ran", message=script))
    chat._tell(Notice(kind="file_changed", message="Changed notes.md", diff=diff, added=25))
    chat._tell(Notice(kind="system_asking", message="macOS is asking: please answer its window."))

    shown = out.getvalue()
    assert "● Alisa" in shown and "⎿ Ran cd /tmp && python3 - <<'E' (+3 more lines)" in shown
    assert "import re" not in shown
    assert "Changed notes.md +25 -0" in shown and "line 20" in shown and "line 21" not in shown
    assert "(+5 more lines)" in shown and "please answer its window" in shown


def test_an_answer_that_was_not_streamed_is_still_shown(engine: Engine) -> None:
    from nexalware_agentos.agents import AgentReply
    from nexalware_agentos.models import Usage

    console, out = screen()
    chat = _chat.Conversation(Agent(MODEL, title="Alisa", engine=engine), None, console)
    words = "I couldn't finish: my reply ran out of room."
    reply = AgentReply(words, (), 1, 0, Usage(0, 0), None, True, "run-1", MODEL)

    chat._spoke = False
    chat._finished(reply, MODEL)

    shown = out.getvalue()
    assert "● Alisa" in shown and "ran out of room" in shown and 'Type "carry on"' in shown


def test_the_spinner_shows_how_long_the_agent_has_worked(monkeypatch: pytest.MonkeyPatch) -> None:
    console, _ = screen()
    shown = _chat.Screen(console, threading.Lock())
    clock = [100.0]
    monkeypatch.setattr(time, "monotonic", lambda: clock[0])

    shown.start_working()
    assert shown._with_time("Thinking").plain == "Thinking"
    clock[0] += 42
    assert shown._with_time("Thinking").plain == "Thinking  42s"
    shown.stop_working()
    assert shown._with_time("Thinking").plain == "Thinking"


def test_a_conversation_task_may_work_long_unless_the_developer_set_limits(engine: Engine) -> None:
    from nexalware_agentos import agents

    plain = Agent(MODEL, engine=engine)
    talking = plain._spec(conversation=True).limits
    assert talking.max_steps == agents.CONVERSATION_STEPS and talking.timeout_seconds == 7200
    assert not plain._spec().limits.HasField("max_steps")

    mine = Agent(MODEL, max_steps=12, timeout=60, engine=engine)._spec(conversation=True).limits
    assert mine.max_steps == 12 and mine.timeout_seconds == 60
