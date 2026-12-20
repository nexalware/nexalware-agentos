"""Lays out an approval question so a person can read it at a terminal."""

from __future__ import annotations

import json
import os
import pydoc
import re
import shutil
import sys
import textwrap
import unicodedata
from collections.abc import Callable, Sequence
from dataclasses import dataclass, field
from typing import Any, Literal, TextIO

PREVIEW_LINES = 40
BLOCK_LINES = 12
SHORT_COMMAND = 60
LEAST_LINES = 3
_HIDDEN = {"​", "‌", "‍", "⁠", "﻿"}
_COMMANDS = {"run_command", "start_command"}
_RISKY = {
    "delete": "Deletes files",
    "install_program": "Installs a program",
    "move": "Moves files",
}
_KINDS = {
    "write_file": "Changes files",
    "edit_file": "Changes files",
    "edit_files": "Changes files",
    "make_folder": "Changes files",
    "copy": "Changes files",
    "run_command": "Runs a command",
    "start_command": "Runs a command",
    "write_clipboard": "Uses your clipboard",
    "read_clipboard": "Uses your clipboard",
}

Kind = Literal["plain", "add", "remove", "command"]


def safe_text(text: str) -> str:
    r"""Make text from the agent harmless to print.

    Control characters, including the escape that starts terminal colour and cursor codes,
    and characters that reverse or hide text are shown as visible codes such as ``\x1b``,
    so a call's arguments cannot rewrite or hide part of the question. New lines and tabs stay.

    Args:
        text: Text that came from the model or a web page.

    Returns:
        The same text with every risky character made visible.
    """
    out = []
    for char in text:
        if char in "\n\t":
            out.append(char)
        elif char in _HIDDEN or unicodedata.category(char) in ("Cc", "Cf", "Zl", "Zp"):
            code = ord(char)
            out.append(f"\\x{code:02x}" if code < 0x100 else f"\\u{code:04x}")
        else:
            out.append(char)
    return "".join(out)


def first_line(text: str, width: int) -> tuple[str, int]:
    """The first line of a long text, cut to fit a width, and how many more lines it has.

    Args:
        text: Text such as a command, from the agent.
        width: The most characters to keep.

    Returns:
        The first line that is not blank, made safe to print, and the number of lines after it.
    """
    lines = [line for line in safe_text(text).splitlines() if line.strip()] or [""]
    first = lines[0].strip()
    if len(first) > width:
        first = first[: max(width - 1, 1)] + "\u2026"
    return first, len(lines) - 1


def more_lines(count: int) -> str:
    """Say how many lines are not shown, e.g. ``(+3 more lines)``; empty for none."""
    if count <= 0:
        return ""
    return f"(+{count} more line{'s' if count != 1 else ''})"


def _short_command_in(wants: str, command: str, width: int = SHORT_COMMAND) -> str:
    """Shorten the command quoted in what the agent wants, when it is printed in full below.

    Args:
        wants: What the agent asks to do, with the command in backticks.
        command: The exact command, which the question shows in full under it.
        width: The most characters of the command to keep.

    Returns:
        The words with each long quote of the command cut to its first line.
    """

    def shorten(match: re.Match[str]) -> str:
        quoted = match.group(1)
        if not command.startswith(quoted.removesuffix("\u2026")):
            return match.group(0)
        if len(quoted) <= width and "\n" not in quoted:
            return match.group(0)
        first, _ = first_line(command, width)
        if not first.endswith("\u2026"):
            first += "\u2026"
        return f"`{first}`"

    return re.sub(r"`([^`]+)`", shorten, wants)


class Style:
    """Bold, dim and colour codes, empty when the terminal should not get them.

    Fields:
        on: Whether codes are written at all.
    """

    def __init__(self, stream: TextIO | None = None) -> None:
        """Decide whether to use colour for a stream.

        Colour is used only on a real terminal, never when NO_COLOR is set or TERM is
        ``dumb``, and on Windows only in terminals known to understand the codes.

        Args:
            stream: Where the question is printed; None turns colour off.
        """
        tty = stream is not None and hasattr(stream, "isatty") and stream.isatty()
        windows_ok = sys.platform != "win32" or bool(
            os.environ.get("WT_SESSION") or os.environ.get("TERM_PROGRAM")
        )
        self.on = (
            tty and windows_ok and "NO_COLOR" not in os.environ and os.environ.get("TERM") != "dumb"
        )

    def paint(self, code: str, text: str) -> str:
        """Wrap text in one colour code when codes are on.

        Args:
            code: The code's number list, e.g. ``1;31`` for bold red.
            text: The text to colour.
        """
        return f"\033[{code}m{text}\033[0m" if self.on else text

    def bold(self, text: str) -> str:
        """Return text in bold."""
        return self.paint("1", text)

    def dim(self, text: str) -> str:
        """Return text dimmed."""
        return self.paint("2", text)


_MARKS: dict[Kind, tuple[str, str]] = {
    "plain": ("│ ", "2"),
    "add": ("+ ", "32"),
    "remove": ("- ", "31"),
    "command": ("$ ", "1"),
}


@dataclass
class Part:
    """One labelled piece of a call: a short value on the label's line, or a block of lines.

    Fields:
        label: The argument's name, or a heading such as ``change 2``.
        lines: The value's lines, already made safe.
        kind: How block lines are marked: ``plain``, ``add`` (green +), ``remove`` (red -) or
            ``command`` (bold $).
        block: Show the lines under the label even when there is only one.
        marks: Each line's own mark, used instead of the kind's mark when given.
        note: Words after the label instead of the line count, e.g. ``3 steps: cd, pip, ffmpeg``.
    """

    label: str
    lines: list[str] = field(default_factory=list)
    kind: Kind = "plain"
    block: bool = False
    marks: list[str] | None = None
    note: str = ""


def _lines(value: Any) -> list[str]:
    """Turn one argument into its lines, exactly and in full."""
    if isinstance(value, str):
        text = safe_text(value)
    elif isinstance(value, (dict, list)):
        text = safe_text(json.dumps(value, ensure_ascii=False))
        if len(text) > 80:
            text = safe_text(json.dumps(value, indent=2, ensure_ascii=False))
    else:
        text = safe_text(json.dumps(value, ensure_ascii=False))
    lines = text.split("\n")
    if len(lines) > 1 and lines[-1] == "":
        lines.pop()
    return lines


def _part(name: str, value: Any, kind: Kind = "plain") -> Part:
    """Make the part for one argument; many-line and marked values become blocks."""
    lines = _lines(value)
    return Part(safe_text(name), lines, kind, block=kind != "plain" or len(lines) > 1)


_OPERATORS = ("&&", "||", ";", "|")
_SHELL_WORDS = {
    "for",
    "while",
    "until",
    "if",
    "then",
    "else",
    "elif",
    "fi",
    "do",
    "done",
    "case",
    "esac",
    "select",
    "{",
    "}",
    "!",
    "time",
}


def _pieces(command: str) -> list[tuple[str, str]]:
    """Split a command at new lines and, outside quotes, at ``&&``, ``||``, ``;`` and ``|``.

    Nothing is lost: only the spaces around an operator are dropped, and those mean nothing to
    the shell. Commands that feed text in with ``<<`` are split only at new lines, since their
    text may hold anything.

    Args:
        command: The command line, already made safe.

    Returns:
        Each piece with how it begins: ``start``, ``line`` (after a new line) or ``step`` (after
        an operator, which the piece starts with).
    """
    split_steps = "<<" not in command
    pieces: list[tuple[str, str]] = []
    how, current = "start", ""
    quote = ""
    depth = 0
    i = 0
    while i < len(command):
        char = command[i]
        if char == "\\" and quote != "'" and i + 1 < len(command) and command[i + 1] != "\n":
            current += command[i : i + 2]
            i += 2
            continue
        if char == "\n":
            pieces.append((how, current.rstrip(" ")))
            how, current = "line", ""
            i += 1
            continue
        if quote:
            if char == quote:
                quote = ""
        elif char in "'\"`":
            quote = char
        elif command.startswith("$(", i):
            depth += 1
        elif char == ")" and depth:
            depth -= 1
        elif split_steps and depth == 0 and not command.startswith(";;", i):
            found = next((op for op in _OPERATORS if command.startswith(op, i)), "")
            if found and current.strip():
                pieces.append((how, current.rstrip()))
                i += len(found)
                while i < len(command) and command[i] == " ":
                    i += 1
                how, current = "step", found + " "
                continue
        current += char
        i += 1
    pieces.append((how, current.rstrip(" ")))
    return pieces


def _wrap(text: str, width: int) -> list[str]:
    """Break a long line at spaces, or inside a word too long to fit, keeping every character."""
    rows = []
    while len(text) > width:
        cut = text.rfind(" ", 0, width + 1)
        cut = cut + 1 if cut > 0 else width
        rows.append(text[:cut])
        text = text[cut:]
    rows.append(text)
    return rows


def _command_part(command: str) -> Part:
    """Show a command one step per line, long lines wrapped, and name the programs it runs.

    The first line starts with ``$``, a new line inside the command with ``>``, as a shell shows
    them; a step after ``&&``, ``||``, ``;`` or ``|`` and a wrapped line are indented instead.
    """
    width = max(40, min(shutil.get_terminal_size((100, 24)).columns, 120) - 10)
    pieces = _pieces(safe_text(command))
    lines: list[str] = []
    marks: list[str] = []
    for how, piece in pieces:
        first_mark = {"start": "$ ", "line": "> ", "step": "    "}[how]
        rows = _wrap(piece, width - len(first_mark) - 6)
        lines += rows
        marks += [first_mark] + [" " * (len(first_mark) + 6)] * (len(rows) - 1)
    programs: list[str] = []
    for how, piece in pieces:
        if how == "line":
            continue
        words = [w for w in piece.split() if w not in _OPERATORS and "=" not in w]
        while words and words[0] in _SHELL_WORDS:
            words = [] if words[0] in ("for", "case", "select") else words[1:]
        if words and words[0] not in programs:
            programs.append(words[0])
    real = command.count("\n") + 1
    said = []
    if real > 1:
        said.append(f"{real:,} lines")
    if programs and "<<" not in command:
        said.append("runs " + ", ".join(programs))
    note = ", ".join(said) or "1 line"
    return Part("command", lines, "command", block=True, marks=marks, note=note)


def _file_change(change: dict[str, Any], label: str) -> list[Part]:
    """Show one file change: the path, then new content, or old text and its replacement."""
    parts = [Part(label, _lines(change.get("path", "")))]
    if "content" in change:
        parts.append(_part("content", change["content"], "add"))
    if "old_text" in change:
        parts.append(_part("old text", change["old_text"], "remove"))
    if "new_text" in change:
        parts.append(_part("new text", change["new_text"], "add"))
    parts += [
        _part(k, v)
        for k, v in change.items()
        if k not in ("path", "content", "old_text", "new_text")
    ]
    return parts


def parts_of(tool: str, arguments: dict[str, Any]) -> list[Part]:
    """Lay out a call's arguments in the way that suits its tool.

    File changes show added text in green and removed text in red; commands show the command
    line on its own after a ``$``; any other tool shows each argument as it is.

    Args:
        tool: The tool to be called.
        arguments: The exact arguments that will run if approved.

    Returns:
        The parts to print, in order.
    """
    if tool in ("write_file", "edit_file") and isinstance(arguments.get("path"), str):
        return _file_change(arguments, "path")
    changes = arguments.get("changes")
    if (
        tool == "edit_files"
        and isinstance(changes, list)
        and all(isinstance(c, dict) for c in changes)
    ):
        parts: list[Part] = []
        for number, change in enumerate(changes, 1):
            parts += _file_change(change, f"file {number}")
        return parts
    if tool in _COMMANDS and isinstance(arguments.get("command"), str):
        rest = [_part(k, v) for k, v in arguments.items() if k != "command"]
        return [_command_part(arguments["command"]), *rest]
    return [_part(k, v) for k, v in arguments.items()]


def _readable(name: str) -> str:
    """Turn an argument's name into words, e.g. ``projectId`` into ``Project id``."""
    words = re.sub(r"(?<=[a-z0-9])(?=[A-Z])", " ", re.sub(r"[_.-]+", " ", name)).split()
    text = " ".join(word if word.isupper() else word.lower() for word in words)
    return text[:1].upper() + text[1:] or name


def _render(parts: list[Part], style: Style, full: bool) -> tuple[list[str], bool]:
    """Print parts: each block up to ``BLOCK_LINES``, all up to ``PREVIEW_LINES``, unless full."""
    if not parts:
        return [f"  {style.dim('(no arguments)')}"], False
    width = max(len(p.label) for p in parts)
    budget = PREVIEW_LINES
    out: list[str] = []
    cut = False
    for part in parts:
        label = style.bold(part.label.ljust(width))
        if not part.block:
            out.append(f"  {label}  {part.lines[0] if part.lines else ''}")
            continue
        count = len(part.lines)
        note = part.note or f"{count:,} line" + ("s" if count != 1 else "")
        out.append(f"  {label}  {style.dim(f'({note})')}")
        shown = part.lines if full else part.lines[: max(min(budget, BLOCK_LINES), LEAST_LINES)]
        budget -= len(shown)
        mark, code = _MARKS[part.kind]
        marks = part.marks or [mark] * count
        out += [f"    {style.paint(code, marks[n] + line)}" for n, line in enumerate(shown)]
        if len(shown) < count:
            cut = True
            out.append(f"    {style.dim(f'… {count - len(shown):,} more lines')}")
    return out, cut


def heading(tool: str, effects: Sequence[str]) -> tuple[str, bool]:
    """Say in two or three words what kind of action this is, and whether it needs extra care.

    Args:
        tool: The tool to be called.
        effects: What the call can touch, e.g. ``("money",)``.

    Returns:
        The words, and True for actions that are hard to undo: spending money, deleting,
        moving or installing.
    """
    if "money" in effects:
        return "Spends money", True
    if tool in _RISKY:
        return _RISKY[tool], True
    return _KINDS.get(tool, "Approval needed"), False


def question(
    *,
    tool: str,
    wants: str,
    arguments: dict[str, Any],
    effects: Sequence[str],
    repeat: bool,
    amount: float | None,
    choices: Sequence[tuple[str, str]],
    style: Style,
    full: bool = False,
    why: str = "",
    warning: str = "",
    task: str = "",
    readable: bool = False,
) -> tuple[str, bool]:
    """Build the whole approval question.

    Args:
        tool: The tool to be called.
        wants: What the agent asks to do, in plain words.
        arguments: The exact arguments that will run if approved.
        effects: What the call can touch.
        repeat: The same call already ran in this run.
        amount: The call's amount, when it has one.
        choices: Answer keys and what each means.
        style: Colour codes to use.
        full: Show every line instead of the first ``PREVIEW_LINES``.
        why: The model's own reason; empty when it gave none.
        warning: The engine's warning; empty for nothing.
        task: The plan's task it belongs to; empty for the agent itself.
        readable: Show argument names as words, unless ``full``.

    Returns:
        The text to print, and whether some lines were left out.
    """
    width = min(shutil.get_terminal_size((80, 24)).columns, 80)
    title, risky = heading(tool, effects)
    colour = "1;31" if risky else "1;33"
    rule = style.paint(colour, "─" * width)
    title = style.paint(colour, ("CAREFUL: " if risky else "") + title)
    parts = parts_of(tool, arguments)
    if readable and not full:
        for part in parts:
            part.label = _readable(part.label)
    body, cut = _render(parts, style, full)
    command = arguments.get("command")
    if isinstance(command, str) and command:
        wants = _short_command_in(wants, command)
    lines = [
        "",
        rule,
        f"{title}  {style.dim('·')}  {safe_text(tool)}",
        rule,
        f"Your assistant wants to {style.bold(safe_text(wants))}.",
        "",
    ]
    if task:
        lines += [f"{style.bold('Task:')} {first_line(task, width - 6)[0]}", ""]
    if why:
        rows = textwrap.wrap(safe_text(why), max(width - 6, 20))
        lines += [f"{style.bold('Why:')}  {rows[0]}", *(f"      {row}" for row in rows[1:]), ""]
    lines += body
    if warning:
        rows = textwrap.wrap(safe_text(warning), max(width - 3, 20))
        lines += [
            "",
            *(
                style.paint("1;33", f"{'! ' if n == 0 else '  '}{row}")
                for n, row in enumerate(rows)
            ),
        ]
    if amount is not None:
        lines += ["", f"  {style.bold('Amount')}  {amount:g}"]
    if repeat:
        lines += [
            "",
            style.paint("1;33", "  It already did exactly this in this run; yes does it again."),
        ]
    if cut:
        choices = [*choices, ("v", "see every line first (q closes the viewer)")]
    key_width = max(len(key) for key, _ in choices)
    lines += ["", "Your choices:"]
    lines += [f"  {style.paint('1;36', key.ljust(key_width))}  {words}" for key, words in choices]
    lines.append(rule)
    return "\n".join(lines), cut


def show_in_full(text: str, interactive: bool, page: Callable[[str], None] = pydoc.pager) -> None:
    """Show a long question in a scrolling viewer at a terminal, or print it otherwise.

    Args:
        text: The question with every line, without colour codes.
        interactive: Whether a person is at a terminal.
        page: The viewer; ``pydoc.pager`` uses ``less`` or ``more``.
    """
    if interactive:
        page(text)
    else:
        print(text, flush=True)
