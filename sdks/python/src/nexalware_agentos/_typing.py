"""Typing a message in the conversation: Enter sends it, Shift+Enter starts a new line."""

from __future__ import annotations

import json
import os
import sys
from pathlib import Path
from typing import TYPE_CHECKING, Any

if TYPE_CHECKING:
    from prompt_toolkit import PromptSession
    from prompt_toolkit.key_binding import KeyPressEvent

NEW_LINE = "\x1b\r"
_BUNDLE = "__CFBundleIdentifier"
SHIFT_ENTER = ("\x1b[13;2u", "\x1b[27;2;13~")
SHORTCUT = {
    "key": "shift+enter",
    "command": "workbench.action.terminal.sendSequence",
    "args": {"text": NEW_LINE},
    "when": "terminalFocus",
}
_EDITORS = {
    "com.microsoft.VSCode": "Code",
    "com.microsoft.VSCodeInsiders": "Code - Insiders",
    "com.todesktop.230313mzl4w4u92": "Cursor",
    "com.exafunction.windsurf": "Windsurf",
}
_NAMES = {
    "Code": "VS Code",
    "Code - Insiders": "VS Code Insiders",
    "Cursor": "Cursor",
    "Windsurf": "Windsurf",
}


def new_line_key() -> str:
    """The key for a new line in every terminal: Option+Enter on a Mac, Alt+Enter elsewhere."""
    return "Option+Enter" if sys.platform == "darwin" else "Alt+Enter"


class Typing:
    """Reads the person's messages with a line editor.

    Enter sends. Shift+Enter (where the terminal tells it apart), Option+Enter or Alt+Enter, and
    a backslash before Enter start a new line. Text pasted in arrives as one message, and the up
    arrow brings back earlier messages.

    Fields:
        colour: The colour of the person's typing, a prompt_toolkit colour name.
    """

    def __init__(self, colour: str = "ansicyan") -> None:
        """Make a reader.

        Args:
            colour: The colour of the person's typing, a prompt_toolkit colour name.
        """
        self.colour = colour
        self._session: PromptSession[str] | None = None

    def read(self, mark: str) -> str:
        """Read one message, which may have many lines.

        Args:
            mark: What is shown before the first line, e.g. the arrow before the person's typing.

        Returns:
            What the person typed.

        Raises:
            KeyboardInterrupt: The person pressed Ctrl+C.
            EOFError: The person pressed Ctrl+D.
        """
        from prompt_toolkit.formatted_text import FormattedText

        session = self._session or self._start()
        indent = " " * len(mark)
        return session.prompt(
            FormattedText([("class:mark", mark)]),
            prompt_continuation=lambda width, line, wrapped: FormattedText(
                [("class:mark", indent)]
            ),
        )

    def _start(self) -> PromptSession[str]:
        """Make the line editor once, with the keys that start a new line."""
        from prompt_toolkit import PromptSession
        from prompt_toolkit.history import InMemoryHistory
        from prompt_toolkit.input.ansi_escape_sequences import ANSI_SEQUENCES
        from prompt_toolkit.key_binding import KeyBindings
        from prompt_toolkit.keys import Keys
        from prompt_toolkit.styles import Style

        for sequence in SHIFT_ENTER:
            ANSI_SEQUENCES[sequence] = (Keys.Escape, Keys.ControlM)
        keys = KeyBindings()

        @keys.add("enter")
        def send(event: KeyPressEvent) -> None:
            buffer = event.current_buffer
            if buffer.document.text_before_cursor.endswith("\\"):
                buffer.delete_before_cursor(1)
                buffer.insert_text("\n")
                return
            buffer.validate_and_handle()

        @keys.add("escape", "enter")
        @keys.add("c-j")
        def new_line(event: KeyPressEvent) -> None:
            event.current_buffer.insert_text("\n")

        style = Style.from_dict({"": self.colour, "mark": f"{self.colour} bold"})
        self._session = PromptSession(
            multiline=True, key_bindings=keys, history=InMemoryHistory(), style=style
        )
        return self._session


def editor() -> str | None:
    """The folder name of the VS Code-like editor whose terminal this is, or None for others."""
    if os.environ.get("TERM_PROGRAM") != "vscode":
        return None
    by_bundle = _EDITORS.get(os.environ.get(_BUNDLE, ""))
    if by_bundle:
        return by_bundle
    helper = os.environ.get("VSCODE_GIT_ASKPASS_NODE", "") + os.environ.get("VSCODE_IPC_HOOK", "")
    for name in ("Cursor", "Windsurf", "Insiders"):
        if name.lower() in helper.lower():
            return "Code - Insiders" if name == "Insiders" else name
    return "Code"


def editor_name(folder: str) -> str:
    """What people call an editor, e.g. ``"VS Code"`` for the folder ``"Code"``."""
    return _NAMES.get(folder, folder)


def shortcuts_file(folder: str) -> Path:
    """Where a VS Code-like editor keeps the person's keyboard shortcuts.

    Args:
        folder: The editor's folder name, e.g. ``"Code"``.
    """
    if sys.platform == "darwin":
        base = Path.home() / "Library" / "Application Support"
    elif sys.platform == "win32":
        base = Path(os.environ.get("APPDATA") or Path.home() / "AppData" / "Roaming")
    else:
        base = Path(os.environ.get("XDG_CONFIG_HOME") or Path.home() / ".config")
    return base / folder / "User" / "keybindings.json"


def has_shortcut(path: Path) -> bool:
    """Whether the editor already sends a new line for Shift+Enter in its terminal."""
    try:
        text = path.read_text(encoding="utf-8")
    except OSError:
        return False
    return '"shift+enter"' in text and "workbench.action.terminal.sendSequence" in text


def add_shortcut(path: Path) -> bool:
    """Add the Shift+Enter shortcut to the editor's keyboard shortcuts.

    The file is changed only when it is plain JSON, so comments the person wrote are never lost.

    Args:
        path: The editor's ``keybindings.json``.

    Returns:
        True when the shortcut was added; False when the file could not be read as plain JSON,
        and the person should add it themselves.
    """
    shortcuts: list[Any] = []
    if path.exists():
        try:
            loaded = json.loads(path.read_text(encoding="utf-8") or "[]")
        except (OSError, ValueError):
            return False
        if not isinstance(loaded, list):
            return False
        shortcuts = loaded
    shortcuts.append(SHORTCUT)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(shortcuts, indent=2) + "\n", encoding="utf-8")
    return True
