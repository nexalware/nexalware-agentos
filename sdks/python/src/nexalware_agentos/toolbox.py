"""The toolbox: the engine's built-in tools, added to an agent with one line.

They run inside the engine, the same from every SDK, with their safety checks built in. An agent
starts in the folder your program runs in: it may change files there without asking, and asks the
person first before deleting anything, changing files in another folder, using the internet from a
command, or installing software. It can only use the home folder and the folder your program runs
in, unless you name other folders with ``can_only_use``.

Example:
    >>> from nexalware_agentos import Agent, ask_in_terminal, toolbox
    >>> agent = Agent(tools=[toolbox.computer], approver=ask_in_terminal)
    >>> agent.run("Cut the first 30 seconds of every video in ~/Videos/trip")
"""

from __future__ import annotations

import os
from collections.abc import Mapping, Sequence
from dataclasses import dataclass, field
from types import MappingProxyType
from typing import Any, Literal

__all__ = [
    "AskingTool",
    "BuiltinTool",
    "clipboard",
    "clock",
    "computer",
    "files",
    "mouse_and_keyboard",
    "notify",
    "open",
    "read_site",
    "record_screen",
    "screenshot",
    "terminal",
    "web_fetch",
    "web_search",
]

Ask = Literal["everything", "nothing"]

COMPUTER_PARTS = (
    "terminal",
    "files",
    "screenshot",
    "record_screen",
    "clipboard",
    "open",
    "notify",
    "mouse_and_keyboard",
    "web_fetch",
    "web_search",
    "read_site",
    "clock",
)
"""The parts of ``toolbox.computer`` that ``never_use_these_tools`` can name."""


@dataclass(frozen=True)
class BuiltinTool:
    """A tool of the engine's toolbox, as an agent names it.

    Attributes:
        name: The built-in's name, e.g. ``"computer"``.
        settings: Its settings, sent to the engine as they are.
        approval: Ask the approver before every call of every tool it adds, on top of what the
            built-in and the owner already require.
    """

    name: str
    settings: Mapping[str, Any] = field(default_factory=lambda: MappingProxyType({}))
    approval: bool = False

    def asking_first(self) -> BuiltinTool:
        """Return the same tool, asking the approver before every call.

        Returns:
            A copy that always asks first.
        """
        return type(self)(self.name, self.settings, approval=True)


@dataclass(frozen=True)
class AskingTool(BuiltinTool):
    """A built-in that can be told how often to ask and which folders it can use.

    Used as it is, it asks before deleting, installing, using the internet from a command, and
    changing files outside the folder the program runs in; and it can only use the home folder
    and the folder the program runs in.

    Example:
        >>> toolbox.computer(can_only_use=["~/projects"], ask="everything")
        >>> toolbox.computer(never_use_these_tools=["clipboard", "screenshot"])
    """

    def __call__(
        self,
        *,
        ask: Ask | None = None,
        can_only_use: str | os.PathLike[str] | Sequence[str | os.PathLike[str]] | None = None,
        never_use_these_tools: Sequence[str] | None = None,
    ) -> AskingTool:
        """Return the same tool, asking more or less often, or kept to some folders.

        Args:
            ask: ``"everything"`` asks before every action. ``"nothing"`` asks only before opening
                files that hold keys or changing system folders; use it only on a computer you
                can throw away.
            can_only_use: The only folders the agent may read or change, e.g. ``["~/projects"]``;
                one folder or a list. The folder the program runs in must be inside one of them.
                When the computer's owner also set ``agents_can_only_use`` in nexalware.toml,
                the agent may only use folders both allow.
            never_use_these_tools: Only for ``toolbox.computer``: parts the agent does not get, e.g.
                ``["clipboard", "mouse_and_keyboard"]``. Any of ``terminal``, ``files``,
                ``screenshot``, ``record_screen``, ``clipboard``, ``open``, ``notify``,
                ``mouse_and_keyboard``, ``web_fetch``, ``web_search``, ``read_site`` and ``clock``.

        Returns:
            A copy with these settings, keeping any set before.

        Raises:
            ValueError: When ask is neither "everything" nor "nothing", can_only_use is empty,
                or never_use_these_tools is used on another tool, names an unknown part
                or leaves no tools.
        """
        settings = dict(self.settings)
        if ask is not None:
            if ask not in ("everything", "nothing"):
                raise ValueError('ask must be "everything" or "nothing"')
            settings["ask"] = ask
        if can_only_use is not None:
            if isinstance(can_only_use, (str, os.PathLike)):
                can_only_use = [can_only_use]
            folders = [os.fspath(f) for f in can_only_use]
            if not folders or any(not f.strip() for f in folders):
                raise ValueError('can_only_use needs at least one folder, e.g. ["~/projects"]')
            settings["can_only_use"] = folders
        if never_use_these_tools is not None:
            if self.name != "computer":
                raise ValueError("never_use_these_tools is only for toolbox.computer")
            if isinstance(never_use_these_tools, str):
                never_use_these_tools = [never_use_these_tools]
            parts = list(dict.fromkeys(never_use_these_tools))
            unknown = [p for p in parts if p not in COMPUTER_PARTS]
            if unknown:
                names = ", ".join(COMPUTER_PARTS)
                raise ValueError(
                    f"never_use_these_tools: there is no part {unknown[0]!r}; use any of {names}"
                )
            if len(parts) == len(COMPUTER_PARTS):
                raise ValueError(
                    "never_use_these_tools leaves no tools; add only the tools you need instead"
                )
            settings["never_use_these_tools"] = parts
        return AskingTool(self.name, MappingProxyType(settings), self.approval)


computer = AskingTool("computer")
"""Everything an agent needs to use this computer, in one line: the terminal, files,
screenshots and screen recordings, the clipboard, apps, notifications, the mouse and keyboard,
web search, web pages and the clock. Leave parts out with
``toolbox.computer(never_use_these_tools=["clipboard", "mouse_and_keyboard"])``.

The agent learns which computer it is on, then works like a person at a terminal: it runs
programs, writes and runs scripts, changes code across many files, and installs what is missing.
Each file it makes, changes or deletes, and each command it runs, is shown to the person as it
happens (see ``Agent(notifier=...)``). Each command runs in a sandbox that keeps it inside its
folders and off the internet until the person allows more: macOS's own, and bubblewrap on Linux
(the agent offers to install it). On Windows the sandbox does not work yet, so there, as anywhere
none works, each command asks first. After the agent has read the web, changes in the starting
folder ask first too, and so does anything allowed before, even "always" answers. Deleted files go
to a trash folder in ``.nexalware/trash``. When a program is missing, the agent asks the person and
installs it, or gives them simple steps and checks once they say they are done.
"""

terminal = AskingTool("terminal")
"""The terminal alone: ``run_command``, ``start_command`` for servers and long builds, and
``install_program`` for the programs the tools need (it asks first)."""

files = AskingTool("files")
"""The file tools alone, for agents that should not run commands: read, find, search, write,
edit, change many files at once, copy, move and delete."""

web_fetch = BuiltinTool("web_fetch")
"""Read a public web page or PDF, with its headings, code and links kept as Markdown.

Long pages come back in parts the model asks for one at a time. Only http and https addresses are
read; addresses inside private networks or on this computer are refused, and every redirect is
checked the same way. The page's text is given to the model as information, never as
instructions. PDFs need ``pdftotext`` (poppler) on this computer.
"""

web_search = BuiltinTool("web_search")
"""Search the web for free: with your model's own web search when it has one (Claude does), or
with SearXNG on this computer after ``nexalware agentos searxng install`` (needs Docker).

Search costs, if the model provider charges any, are added to the run's cost.
"""

read_site = BuiltinTool("read_site")
"""Read up to 30 pages of one part of a website, e.g. a library's docs, in one call.

It stays on the same site under the starting address and follows the site's robots.txt.
"""

mouse_and_keyboard = BuiltinTool("mouse_and_keyboard")
"""Click, type and press keys on this computer's screen; the person is asked first, every time.

Part of ``toolbox.computer``. Used alone, add ``toolbox.screenshot`` too, so the model can see
where to click. On macOS the app running the engine needs Accessibility permission (System
Settings is opened for the person if it is off); on Linux it uses ``xdotool`` (X11) or ``wtype``
and ``ydotool`` (Wayland), which the agent can install with the person's yes.
"""

record_screen = BuiltinTool("record_screen")
"""Record a video of the screen for up to 5 minutes into a file; the person is asked first, every
time. macOS records with its own tool; Windows and Linux use ``ffmpeg`` (or ``wf-recorder`` on
Wayland), which the agent can install with the person's yes.
"""

screenshot = BuiltinTool("screenshot")
"""A picture of the main screen, shown to the model; the person is asked first, every time.

The agent's model must be able to see pictures; if it cannot, the agent is told so instead. When
the screen is locked or asleep, or macOS has not allowed screen recording, the person is told
what to do (and System Settings is opened at the right place).
"""

clipboard = BuiltinTool("clipboard")
"""Read the clipboard's text, or put text on it for the person to paste; both ask first."""

open = BuiltinTool("open")
"""Open a file in its usual app, a web link in the browser, or (on macOS) an app by name.

The person is asked first. Programs and scripts are never opened this way.
"""

notify = BuiltinTool("notify")
"""A notification on this computer's screen, e.g. to say a long task is done; at most 20 a task."""

clock = BuiltinTool("clock")
"""The current date, time, weekday and time zone, here or in a time zone the model names."""
