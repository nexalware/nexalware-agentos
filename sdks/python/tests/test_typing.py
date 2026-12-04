from __future__ import annotations

import json
from pathlib import Path

import pytest
from prompt_toolkit.application import create_app_session
from prompt_toolkit.input import create_pipe_input
from prompt_toolkit.output import DummyOutput

from nexalware_agentos import _ask, _typing


def typed(keys: str) -> str:
    """What the line editor returns after these keys are pressed."""
    with create_pipe_input() as pipe, create_app_session(input=pipe, output=DummyOutput()):
        pipe.send_text(keys)
        return _typing.Typing().read("> ")


@pytest.mark.parametrize(
    ("keys", "message"),
    [
        ("hello\r", "hello"),
        ("first\x1b[13;2usecond\r", "first\nsecond"),
        ("first\x1b[27;2;13~second\r", "first\nsecond"),
        ("first\x1b\rsecond\r", "first\nsecond"),
        ("first\\\rsecond\r", "first\nsecond"),
        ("\x1b[200~one\ntwo\nthree\x1b[201~\r", "one\ntwo\nthree"),
    ],
    ids=["enter", "shift-enter", "shift-enter-other", "option-enter", "backslash", "paste"],
)
def test_enter_sends_and_the_new_line_keys_do_not(keys: str, message: str) -> None:
    assert typed(keys) == message


def test_the_shortcut_is_added_to_plain_json_only(tmp_path: Path) -> None:
    fresh = tmp_path / "Code" / "User" / "keybindings.json"
    assert not _typing.has_shortcut(fresh)
    assert _typing.add_shortcut(fresh) and _typing.has_shortcut(fresh)
    assert json.loads(fresh.read_text())[0]["args"]["text"] == "\x1b\r"

    mine = tmp_path / "mine.json"
    mine.write_text('[{"key": "cmd+k", "command": "x"}]')
    assert _typing.add_shortcut(mine)
    assert [k["key"] for k in json.loads(mine.read_text())] == ["cmd+k", "shift+enter"]

    commented = tmp_path / "commented.json"
    commented.write_text('// my keys\n[{"key": "cmd+k", "command": "x"}]')
    assert not _typing.add_shortcut(commented)
    assert commented.read_text().startswith("// my keys")


def test_the_editor_is_known_from_its_terminal(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("TERM_PROGRAM", "vscode")
    monkeypatch.setenv("__CFBundleIdentifier", "com.todesktop.230313mzl4w4u92")
    assert _typing.editor() == "Cursor"
    monkeypatch.setenv("__CFBundleIdentifier", "")
    monkeypatch.setenv("VSCODE_GIT_ASKPASS_NODE", "/Applications/Visual Studio Code.app/x")
    assert _typing.editor() == "Code" and _typing.editor_name("Code") == "VS Code"
    monkeypatch.setenv("TERM_PROGRAM", "iTerm.app")
    assert _typing.editor() is None


def test_long_commands_are_shown_by_their_first_line() -> None:
    command = (
        "cd /tmp && curl -sL https://example.com/a/very/long/path -o page.html\ngrep x page.html\n"
    )
    assert _ask.first_line(command, 30) == ("cd /tmp && curl -sL https://e…", 1)
    assert _ask.more_lines(1) == "(+1 more line)" and _ask.more_lines(0) == ""
    wants = f"run `{command}` in ~/work; let it use the internet"
    short = _ask._short_command_in(wants, command)
    assert (
        short
        == "run `cd /tmp && curl -sL https://example.com/a/very/long/path -o…` in ~/work;"
        + (" let it use the internet")
    )
    other = "write `notes.md` with `{command}`"
    assert _ask._short_command_in(other, command) == other
