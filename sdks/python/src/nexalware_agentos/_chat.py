"""The conversation screen that ``Agent.run()`` opens when it is given no message."""

from __future__ import annotations

import contextlib
import json
import os
import sys
import threading
import time
import uuid
from collections.abc import Mapping, Sequence
from pathlib import Path
from typing import TYPE_CHECKING

from rich.console import Console, RenderableType
from rich.markdown import Markdown
from rich.padding import Padding
from rich.panel import Panel
from rich.status import Status
from rich.table import Table
from rich.text import Text
from rich.theme import Theme

from nexalware_agentos import _ask, _banner, _typing
from nexalware_agentos.errors import EngineUnavailableError, NexalwareError
from nexalware_agentos.models import ImageInput, Labels, Message

if TYPE_CHECKING:
    from nexalware_agentos.agents import (
        Agent,
        AgentReply,
        ApprovalRequest,
        Approver,
        Notice,
        Notifier,
    )

NO_TERMINAL = (
    "run() with no message opens a conversation in the terminal, but no person is at a terminal"
    ' here. Give it a message for one task, e.g. agent.run("Summarise today\'s sales")'
)
NO_MEMORY = (
    "This engine keeps no memory, so the agent will not remember earlier messages in this"
    " conversation. Turn memory on in nexalware.toml to change that."
)
HELP = """\
**Talking with the agent**

- Type a message and press **Enter** to send it.
- **Shift+Enter** starts a new line. If your terminal sends the message instead, use
  **Option+Enter** (Mac) or **Alt+Enter**, or end the line with `\\`. In VS Code, Cursor or
  Windsurf, type `/terminal-setup` once.
- Pasted text arrives as one message, however many lines it has.
- The up arrow brings back what you sent before.
- **Ctrl+C** while it works stops its answer; at the prompt, press it twice to leave.

**Commands**

| Command | What it does |
|---|---|
| `/new` | Start a new conversation; the agent forgets this one |
| `/cost` | What this conversation has cost so far |
| `/help` | Show this help |
| `/terminal-setup` | Make Shift+Enter start a new line in VS Code, Cursor or Windsurf |
| `/exit` | Leave (also `/quit`, or Ctrl+D) |
"""
_ACTIVITY = {
    "find_files": "Searching for files",
    "search_text": "Searching inside files",
    "list_folder": "Looking in a folder",
    "read_file": "Reading a file",
    "read_files": "Reading files",
    "make_folder": "Making a folder",
    "copy": "Copying files",
    "move": "Moving files",
    "delete": "Deleting files",
    "install_program": "Installing a program",
    "command_output": "Reading a command's output",
    "stop_command": "Stopping a command",
    "web_search": "Searching the web",
    "web_fetch": "Reading a web page",
    "read_site": "Reading a website",
    "screenshot": "Taking a screenshot",
    "record_screen": "Starting a screen recording",
    "stop_recording": "Stopping the screen recording",
    "read_clipboard": "Reading the clipboard",
    "write_clipboard": "Copying to the clipboard",
    "open": "Opening",
    "click": "Clicking",
    "type_text": "Typing",
    "press_keys": "Pressing keys",
    "notify": "Sending a notification",
    "clock": "Checking the time",
}
YOU = "cyan"
PROMPT = "\u276f "
AGENT = "green"
THEME = Theme(
    {
        "markdown.h1": f"bold {AGENT}",
        "markdown.h1.border": AGENT,
        "markdown.h2": f"bold {AGENT}",
        "markdown.h3": "bold",
        "markdown.code": "bold magenta",
        "markdown.item.bullet": AGENT,
        "markdown.item.number": AGENT,
        "markdown.link": "underline blue",
        "markdown.block_quote": "italic",
    }
)
_TOLD_BY_NOTICES = {"run_command", "start_command", "write_file", "edit_file", "edit_files"}
_HINTS = {
    "limit_exceeded": "It reached a limit (steps, time or cost). Ask it to carry on, or raise"
    " max_steps, timeout or max_cost_usd on the Agent.",
    "upstream_rate_limited": "The model's provider is busy. Try again in a minute.",
    "upstream_unavailable": "The model's provider is down. Try again in a minute.",
    "upstream_auth_failed": "The provider refused the key. Check it in .env.",
    "upstream_timeout": "The model took too long to answer, so the task stopped.",
}
CARRY_ON = 'What it did so far is kept. Type "carry on" to continue from there.'


def has_terminal() -> bool:
    """Whether a person can type here: both the keyboard and the screen are a terminal."""
    return sys.stdin.isatty() and sys.stdout.isatty()


def activity(tool: str, message: str = "") -> str:
    """Say in a few plain words what a tool is doing.

    Args:
        tool: The tool's name.
        message: The engine's own words for it, used for tools that are not built in.
    """
    return _ACTIVITY.get(tool) or _ask.safe_text(message) or f"Using {tool}"


def split_blocks(text: str) -> tuple[str, str]:
    """Split streamed text into whole blocks ready to show and the unfinished rest.

    A block ends at a blank line outside a code fence, so a paragraph, list or code block is
    drawn once, complete.

    Args:
        text: Everything received and not yet shown.

    Returns:
        The finished blocks, and the text still being written.
    """
    end = 0
    fenced = False
    position = 0
    for line in text.splitlines(keepends=True):
        position += len(line)
        if line.lstrip().startswith("```"):
            fenced = not fenced
        elif not fenced and not line.strip() and line.endswith("\n"):
            end = position
    return text[:end], text[end:]


class Screen:
    """Draws the conversation and keeps the spinner out of the way of questions.

    Fields:
        console: Where everything is drawn.
        lock: Held while anything is printed, shared with :func:`ask_in_terminal`.
        working: The agent is answering, so the spinner comes back after a question.
        started: When the agent started answering, to show how long it has worked; None when idle.
    """

    def __init__(self, console: Console, lock: threading.Lock) -> None:
        """Make a screen.

        Args:
            console: Where everything is drawn.
            lock: The terminal lock shared with the approver and notifier.
        """
        self.console = console
        self.lock = lock
        self._status: Status | None = None
        self._asking = 0
        self._state = threading.Lock()
        self.working = False
        self.started: float | None = None
        self._words = ""
        self._stop_ticking = threading.Event()

    def busy(self, words: str) -> None:
        """Show a spinner with what the agent is doing, unless a question is on screen."""
        with self._state:
            self._words = words
            if self._asking or not self.console.is_terminal:
                return
            shown = self._with_time(words)
            if self._status is None:
                self._status = self.console.status(shown, spinner="dots")
                self._status.start()
            else:
                self._status.update(shown)

    def _with_time(self, words: str) -> Text:
        """What the spinner says, with how long the agent has been working once it is a while."""
        text = Text(words, style="dim")
        if self.started is not None:
            seconds = int(time.monotonic() - self.started)
            if seconds >= TIME_SHOWN_AFTER:
                text.append(f"  {seconds}s", style="dim")
        return text

    def tick(self) -> None:
        """Bring the spinner's time up to date."""
        with self._state:
            if self._status is not None and not self._asking:
                self._status.update(self._with_time(self._words))

    def start_working(self) -> None:
        """Note that the agent started answering, and keep the spinner's time ticking."""
        self.working = True
        self.started = time.monotonic()
        self._stop_ticking.clear()

        def keep_ticking() -> None:
            while not self._stop_ticking.wait(1.0):
                self.tick()

        threading.Thread(target=keep_ticking, name="spinner-time", daemon=True).start()

    def stop_working(self) -> None:
        """Note that the agent finished answering."""
        self.working = False
        self.started = None
        self._stop_ticking.set()

    def quiet(self) -> None:
        """Stop the spinner."""
        with self._state:
            if self._status is not None:
                self._status.stop()
                self._status = None

    def show(self, *things: object, **options: object) -> None:
        """Print, with the spinner stopped and no question being asked at the same time."""
        self.quiet()
        with self.lock:
            self.console.print(*things, **options)  # type: ignore[arg-type]

    def asking(self, start: bool) -> None:
        """Note that a question starts or ends, pausing the spinner while it is on screen.

        The spinner comes back when the question ends while the agent is still working.
        """
        with self._state:
            self._asking += 1 if start else -1
        if start:
            self.quiet()
        elif self.working:
            self.busy("Carrying on")

    def approver(self, inner: Approver) -> Approver:
        """Wrap an approver so its question is never drawn over by the spinner."""

        def ask(request: ApprovalRequest) -> object:
            self.asking(True)
            try:
                return inner(request)
            finally:
                self.asking(False)

        ask.__name__ = getattr(inner, "__name__", "approver")
        return ask  # type: ignore[return-value]

    def notifier(self, inner: Notifier) -> Notifier:
        """Wrap a notifier so its notice is never drawn over by the spinner."""

        def tell(notice: Notice) -> object:
            self.asking(True)
            try:
                return inner(notice)
            finally:
                self.asking(False)

        return tell  # type: ignore[return-value]


def _tilde(folder: str) -> str:
    """Write a folder with ~ for the home folder."""
    home = str(Path.home())
    return (
        "~" + folder[len(home) :] if folder == home or folder.startswith(home + os.sep) else folder
    )


DEFAULT_TITLE = "Nexalware AgentOS"
TAGLINE = "The open-source operating system for AI agents"
POWERED = "Powered by Nexalware AgentOS"
DIFF_LINES = 20
TIME_SHOWN_AFTER = 5


def _new_line_hint() -> str:
    """The key for a new line: Shift+Enter, unless this editor's terminal needs setting up."""
    folder = _typing.editor()
    if folder and not _typing.has_shortcut(_typing.shortcuts_file(folder)):
        return _typing.new_line_key()
    return "Shift+Enter"


def _header(agent: Agent, columns: int) -> list[RenderableType]:
    """The welcome: the title in big letters, then where the agent works and the keys to know."""
    title = _ask.safe_text(agent.title)
    tagline = TAGLINE if title == DEFAULT_TITLE else POWERED
    facts = Table.grid(padding=(0, 3))
    facts.add_column(style="dim", no_wrap=True)
    facts.add_column(overflow="fold")
    facts.add_row("Working in", _ask.safe_text(_tilde(agent.start_in_folder or os.getcwd())))
    facts.add_row("Model", _ask.safe_text(agent.model or "picked for you (nexalware/agent)"))
    keys = Text.assemble(
        (_new_line_hint(), f"bold {YOU}"),
        (" new line    ", "dim"),
        ("/help", f"bold {YOU}"),
        (" commands    ", "dim"),
        ("Ctrl+C", f"bold {YOU}"),
        (" stop an answer    ", "dim"),
        ("/exit", f"bold {YOU}"),
        (" leave", "dim"),
    )
    body = Table.grid()
    body.add_row(facts)
    body.add_row("")
    body.add_row(keys)
    box = Panel(body, border_style="dim", padding=(0, 2), expand=False)
    return ["", *_banner.title_lines(title, columns, tagline), "", box]


def _prompt(console: Console, mark: str) -> str:
    """Read one line, the person's typing shown in their colour."""
    console.print(Text(mark, style=f"bold {YOU}"), end="")
    painted = (
        console.is_terminal and console.color_system is not None and not console.legacy_windows
    )
    if painted:
        console.file.write("\033[36m")
        console.file.flush()
    try:
        return input()
    finally:
        if painted:
            console.file.write("\033[0m")
            console.file.flush()


def _read(console: Console, typing: _typing.Typing | None = None) -> str | None:
    """Read one message, with the line editor when there is one. None means leave.

    Without the line editor, a line ending in a backslash goes on to the next.
    """
    if typing is not None:
        return typing.read(PROMPT).strip()
    lines: list[str] = []
    mark = PROMPT
    while True:
        line = _prompt(console, mark)
        if line.endswith("\\"):
            lines.append(line[:-1])
            mark = "… "
            continue
        lines.append(line)
        return "\n".join(lines).strip()


def you_said(text: str) -> Text:
    """The person's message as it is shown: their mark and their colour."""
    return Text.assemble((PROMPT, f"bold {YOU}"), (_ask.safe_text(text), YOU))


def _footer(reply: AgentReply, model: str) -> Text:
    """The dim line under an answer: the model, steps and cost."""
    parts = [model] if model else []
    parts.append(f"{reply.steps} step" + ("s" if reply.steps != 1 else ""))
    if reply.cost_usd is not None:
        parts.append(f"${reply.cost_usd:.4f}")
    return Text(" · ".join(parts), style="dim")


class Conversation:
    """One conversation in the terminal: read a message, run the agent, show the answer, repeat.

    Fields:
        agent: The agent being talked with.
        screen: Where the conversation is drawn.
        thread: The conversation's id in the engine's memory.
        remember: Whether the engine keeps the conversation's messages.
        last: The latest answer.
        spent: What the conversation has cost, in USD.
        answers: How many answers the agent has given.
    """

    def __init__(self, agent: Agent, thread: str | None, console: Console) -> None:
        """Start a conversation.

        Args:
            agent: The agent being talked with.
            thread: An existing conversation to continue; a new one by default.
            console: Where the conversation is drawn.
        """
        from nexalware_agentos.agents import _terminal_lock, ask_in_terminal, tell_in_terminal

        self.agent = agent
        self.screen = Screen(console, _terminal_lock)
        self.thread = thread or self._new_thread()
        self.remember = True
        self.last: AgentReply | None = None
        self._named = False
        self.spent = 0.0
        self.answers = 0
        self._approver = self.screen.approver(agent.approver or ask_in_terminal)
        told = self._tell if agent.notifier is tell_in_terminal else agent.notifier
        self._notifier = self.screen.notifier(told) if told else None

    @staticmethod
    def _new_thread() -> str:
        """A fresh conversation id."""
        return "terminal-" + uuid.uuid4().hex[:12]

    def ask(
        self,
        message: str | Message,
        images: Sequence[ImageInput] = (),
        labels: Labels | None = None,
        user_secrets: Mapping[str, str] | None = None,
    ) -> None:
        """Run the agent on one message and draw what happens; failures are shown, not raised."""
        from nexalware_agentos.agents import _Screen, _with_thread

        hooks = _Screen(self.remember, self._approver, self._notifier)
        run = self.agent._start(
            message,
            images,
            _with_thread(labels, self.thread),
            True,
            None,
            user_secrets,
            hooks,
        )
        written = ""
        self._named = False
        self._spoke = False
        self.screen.start_working()
        self.screen.busy("Thinking")
        try:
            with run:
                for event in run:
                    if event.kind == "text":
                        written += _ask.safe_text(event.text)
                        ready, written = split_blocks(written)
                        if ready.strip():
                            self._speak(ready)
                        self.screen.busy("Writing")
                    elif event.kind == "progress" and event.progress == "tool_started":
                        if written.strip():
                            self._speak(written)
                            written = ""
                        if event.tool not in _TOLD_BY_NOTICES:
                            self._step(activity(event.tool, event.message))
                        self.screen.busy(activity(event.tool, event.message) + "…")
                    elif event.kind == "approval" and written.strip():
                        self._speak(written)
                        written = ""
                    elif event.kind == "progress" and event.progress.startswith("crew_agent_"):
                        self._step(_ask.safe_text(event.message))
                    elif event.kind == "done" and event.reply is not None:
                        if written.strip():
                            self._speak(written)
                            written = ""
                        self._finished(event.reply, run.model)
        except KeyboardInterrupt:
            run.cancel()
            if written.strip():
                self._speak(written)
            self.screen.show(Text("Stopped. Type your next message.", style="yellow"))
        except NexalwareError as error:
            if written.strip():
                self._speak(written)
            if error.code in ("memory_off", "memory_unavailable") and self.remember:
                self.remember = False
                self.screen.show(Text(NO_MEMORY, style="yellow"))
                self.ask(message, images, labels, user_secrets)
                return
            self._failed(error)
        finally:
            self.screen.stop_working()
            self.screen.quiet()

    def _name(self) -> None:
        """Start the agent's turn with its name, once per answer."""
        if not self._named:
            self._named = True
            self.screen.show(Text("\n● " + _ask.safe_text(self.agent.title), style=f"bold {AGENT}"))

    def _speak(self, markdown: str) -> None:
        """Draw finished blocks of the answer under the agent's name."""
        self._spoke = True
        self._name()
        self.screen.show(Padding(Markdown(markdown), (0, 0, 0, 2)))

    def _step(self, words: str | Text) -> None:
        """Draw one thing the agent did, quietly, under its name."""
        self._name()
        shown = Text(words, style="dim") if isinstance(words, str) else words
        self.screen.show(Text.assemble(("  ⎿ ", "dim"), shown))

    def _tell(self, notice: Notice) -> None:
        """Draw a notice from the engine: a command that ran, a changed file, or a message."""
        width = max(self.screen.console.width - 12, 20)
        if notice.kind == "command_ran":
            first, more = _ask.first_line(notice.message, width)
            words = Text.assemble(("Ran ", "dim"), (first, "bold"))
            if more:
                words.append(" " + _ask.more_lines(more), style="dim")
            self._step(words)
            return
        if notice.kind == "file_changed":
            words = Text(_ask.safe_text(notice.message), style="bold")
            if notice.added or notice.removed:
                words.append(f" +{notice.added}", style="green")
                words.append(f" -{notice.removed}", style="red")
            self._step(words)
            lines = _ask.safe_text(notice.diff).splitlines()
            for line in lines[:DIFF_LINES]:
                mark = line[5:6]
                style = {"+": "green", "-": "red"}.get(mark, "dim")
                self.screen.show(
                    Text("      " + line[:width], style=style), overflow="crop", no_wrap=True
                )
            if len(lines) > DIFF_LINES:
                self.screen.show(
                    Text("      " + _ask.more_lines(len(lines) - DIFF_LINES), style="dim")
                )
            return
        self._name()
        self.screen.show(
            Padding(Text(_ask.safe_text(notice.message), style="yellow"), (0, 0, 0, 2))
        )

    def _finished(self, reply: AgentReply, model: str) -> None:
        """Note the answer and draw its footer.

        An answer that was not streamed, such as the note of a run that stopped, is drawn here.
        """
        self.last = reply
        self.answers += 1
        self.spent += reply.cost_usd or 0.0
        if not self._spoke and reply.text.strip():
            self._speak(_ask.safe_text(reply.text))
        if reply.incomplete and self.remember:
            self.screen.show(Text(CARRY_ON, style="dim"))
        self.screen.show(_footer(reply, model), justify="right")
        self.screen.show("")

    def _failed(self, error: NexalwareError) -> None:
        """Draw a failure in plain words, with what to do about it."""
        words = Text.assemble(("✗ ", "bold red"), (_ask.safe_text(str(error)), "red"))
        hint = _HINTS.get(error.code, "")
        if isinstance(error, EngineUnavailableError):
            hint = "Start the engine with `nexalware agentos start`, then send your message again."
        if self.remember and not isinstance(error, EngineUnavailableError):
            hint = f"{hint} {CARRY_ON}".strip()
        self.screen.show(words)
        if hint:
            self.screen.show(Text(hint, style="dim"))

    def command(self, line: str) -> bool:
        """Carry out a /command; False means leave."""
        name = line.split()[0].lower()
        if name in ("/exit", "/quit"):
            return False
        if name == "/help":
            self.screen.show(Markdown(HELP))
        elif name == "/new":
            self.forget()
            self.thread = self._new_thread()
            self.screen.show(Text("Started a new conversation.", style="green"))
        elif name == "/terminal-setup":
            self.setup_terminal()
        elif name == "/cost":
            self.screen.show(
                Text(
                    f"{self.answers} answers so far, costing ${self.spent:.4f} in all.", style="dim"
                )
            )
        else:
            self.screen.show(Text(f"There is no {name} command; /help lists them.", style="yellow"))
        return True

    def setup_terminal(self) -> None:
        """Offer to make Shift+Enter start a new line in a VS Code-like editor's terminal."""
        folder = _typing.editor()
        if folder is None:
            self.screen.show(
                Text(
                    "Shift+Enter starts a new line in most terminals. If it sends your message"
                    f" here, use {_typing.new_line_key()} or end the line with \\ instead.",
                    style="dim",
                )
            )
            return
        name = _typing.editor_name(folder)
        path = _typing.shortcuts_file(folder)
        if _typing.has_shortcut(path):
            self.screen.show(
                Text(f"{name} already starts a new line with Shift+Enter.", style="dim")
            )
            return
        snippet = json.dumps(_typing.SHORTCUT, indent=2)
        self.screen.show(
            Text(
                f"{name}'s terminal sends the same key for Shift+Enter as for Enter. This adds one"
                f" keyboard shortcut to {_tilde(str(path))} so Shift+Enter starts a new line:"
            ),
            Padding(Text(snippet, style="dim"), (0, 0, 0, 2)),
        )
        with self.screen.lock:
            answer = input("Add it? [y/N] ").strip().lower()
        if answer not in ("y", "yes"):
            self.screen.show(Text("Nothing was changed.", style="dim"))
            return
        if _typing.add_shortcut(path):
            self.screen.show(Text("Added. Shift+Enter now starts a new line.", style="green"))
            return
        self.screen.show(
            Text(
                f"{_tilde(str(path))} has comments, so it was not changed. In {name}, open the"
                ' Command Palette, choose "Preferences: Open Keyboard Shortcuts (JSON)" and paste'
                " the shortcut above inside the [ ].",
                style="yellow",
            )
        )

    def forget(self) -> None:
        """Delete the conversation from memory when the agent was not asked to remember."""
        if self.agent.memory or not self.remember or not self.answers:
            return
        with contextlib.suppress(NexalwareError):
            self.agent.forget(self.thread)


def talk(
    agent: Agent,
    first: str | Message | None,
    *,
    images: Sequence[ImageInput] = (),
    labels: Labels | None = None,
    thread: str | None = None,
    user_secrets: Mapping[str, str] | None = None,
    console: Console | None = None,
) -> AgentReply | None:
    """Talk with an agent in the terminal until the person leaves.

    Args:
        agent: The agent to talk with.
        first: A message to start with, if any.
        images: Images sent with the first message.
        labels: Who and what the runs are for; its thread, if any, is the conversation.
        thread: An existing conversation to continue; with ``memory=True`` it is kept.
        user_secrets: The user's own keys for MCP servers, for every run.
        console: Where to draw; the terminal by default.

    Returns:
        The last answer, or None if nothing was asked.

    Raises:
        RuntimeError: No person is at a terminal.
    """
    if console is None:
        if not has_terminal():
            raise RuntimeError(NO_TERMINAL)
        console = Console(highlight=False, theme=THEME)
    chat = Conversation(agent, thread or (labels.thread if labels else None), console)
    for part in _header(agent, console.width):
        chat.screen.show(part)
    chat.screen.show("")
    if first is not None:
        shown = first.text if isinstance(first, Message) else first
        chat.screen.show(you_said(shown))
        chat.ask(first, images, labels, user_secrets)
    typing = _typing.Typing() if sys.stdin.isatty() and console.is_terminal else None
    leaving = False
    try:
        while True:
            try:
                line = _read(console, typing)
            except KeyboardInterrupt:
                if leaving:
                    break
                leaving = True
                chat.screen.show(
                    Text("\nPress Ctrl+C again, or type /exit, to leave.", style="dim")
                )
                continue
            except EOFError:
                break
            leaving = False
            if line is None:
                break
            if not line:
                continue
            if line.startswith("/"):
                if not chat.command(line):
                    break
                continue
            if line.lower() in ("exit", "quit"):
                break
            chat.ask(line, (), labels, user_secrets)
    finally:
        chat.forget()
        chat.screen.show(Text("Goodbye.", style="dim"))
    return chat.last
