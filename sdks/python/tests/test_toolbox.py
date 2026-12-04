from __future__ import annotations

import json
import os
import sys
from pathlib import Path

import pytest

from nexalware_agentos import (
    Agent,
    ApprovalRequest,
    Engine,
    Notice,
    ToolDefinitionError,
    tell_in_terminal,
    toolbox,
)

MODEL = "fake/echo-2026"
pytestmark = pytest.mark.filterwarnings("ignore::nexalware_agentos.AgentAdvice")


def calls(*pairs: tuple[str, dict[str, object]]) -> str:
    """Script the fake model to ask for these tool calls."""
    return "call:" + json.dumps([list(p) for p in pairs])


@pytest.fixture
def project(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Path:
    """Run the program in a fresh folder, where the agent starts."""
    folder = tmp_path / "project"
    folder.mkdir()
    (folder / "notes.md").write_text("Buy rice.")
    monkeypatch.chdir(folder)
    return folder


def test_the_computer_works_in_the_programs_folder(engine: Engine, project: Path) -> None:
    agent = Agent(MODEL, tools=[toolbox.computer], engine=engine)
    reply = agent.run(
        calls(
            ("read_file", {"path": "notes.md"}),
            ("clock", {}),
            ("write_file", {"path": "todo.md", "content": "Buy beans."}),
        )
    )
    assert "Buy rice." in reply.text
    assert "weekday" in reply.text
    assert (project / "todo.md").read_text() == "Buy beans."


def test_deleting_asks_in_plain_words(engine: Engine, project: Path) -> None:
    asked: list[ApprovalRequest] = []

    def person(request: ApprovalRequest) -> bool:
        asked.append(request)
        return True

    agent = Agent(MODEL, tools=[toolbox.files], approver=person, engine=engine)
    reply = agent.run(calls(("delete", {"path": "notes.md"})))
    assert [a.tool for a in asked] == ["delete"]
    assert asked[0].asks.startswith("delete ") and "notes.md" in asked[0].asks
    assert not (project / "notes.md").exists()
    assert "trash" in reply.text


def test_secrets_ask_and_the_engines_files_stay_closed(engine: Engine, project: Path) -> None:
    (project / ".env").write_text("KEY=secret")
    asked: list[ApprovalRequest] = []

    def person(request: ApprovalRequest) -> bool:
        asked.append(request)
        return False

    agent = Agent(MODEL, tools=[toolbox.files], approver=person, engine=engine)
    reply = agent.run(
        calls(("read_file", {"path": ".env"}), ("read_file", {"path": "nexalware.toml"}))
    )
    assert "KEY=secret" not in reply.text
    assert len(asked) == 1 and "keys or passwords" in asked[0].asks
    assert "declined" in reply.text
    assert "belongs to the engine" in reply.text


def test_commands_run_on_this_computer(engine: Engine, project: Path) -> None:
    agent = Agent(MODEL, tools=[toolbox.terminal], approver=lambda _: True, engine=engine)
    command = "echo made > made.txt && cat notes.md"
    if os.name == "nt":
        command = "Set-Content -Encoding ascii made.txt made; Get-Content notes.md"
    reply = agent.run(calls(("run_command", {"command": command})))
    assert "Buy rice." in reply.text
    assert (project / "made.txt").read_text().strip() == "made"


def test_ask_settings(engine: Engine) -> None:
    assert dict(toolbox.computer(ask="everything").settings) == {"ask": "everything"}
    assert toolbox.terminal(ask="nothing").name == "terminal"
    assert toolbox.web_fetch.asking_first().approval
    assert dict(toolbox.computer.settings) == {}
    with pytest.raises(ValueError):
        toolbox.files(ask="sometimes")  # type: ignore[arg-type]
    both = toolbox.computer(ask="everything")(can_only_use=Path("~/projects"))
    projects = os.fspath(Path("~/projects"))
    assert dict(both.settings) == {"ask": "everything", "can_only_use": [projects]}
    assert dict(toolbox.files(can_only_use=["a", "b"]).settings) == {"can_only_use": ["a", "b"]}
    for empty in ([], [" "]):
        with pytest.raises(ValueError, match="at least one folder"):
            toolbox.computer(can_only_use=empty)
    with pytest.raises(TypeError):
        toolbox.clock(ask="everything")  # type: ignore[operator]
    with pytest.raises(ToolDefinitionError, match="added twice"):
        Agent(MODEL, tools=[toolbox.clock, toolbox.clock], engine=engine)


def test_agents_stay_in_the_folders_they_can_use(engine: Engine, project: Path) -> None:
    elsewhere = Path.home() / "nexalware-test-elsewhere" / "diary.txt"
    agent = Agent(MODEL, tools=[toolbox.files(can_only_use=[project])], engine=engine)
    reply = agent.run(calls(("read_file", {"path": str(elsewhere)})))
    assert "outside the folders" in reply.text and "can_only_use" in reply.text


def test_the_desktop_tools_are_in_the_toolbox(engine: Engine) -> None:
    assert [
        t.name for t in (toolbox.screenshot, toolbox.clipboard, toolbox.open, toolbox.notify)
    ] == [
        "screenshot",
        "clipboard",
        "open",
        "notify",
    ]
    Agent(MODEL, tools=[toolbox.screenshot, toolbox.open, toolbox.notify], engine=engine)


def test_opening_asks_first_and_refuses_scripts(engine: Engine, project: Path) -> None:
    (project / "run.sh").write_text("echo hi")
    asked: list[ApprovalRequest] = []

    def person(request: ApprovalRequest) -> bool:
        asked.append(request)
        return False

    agent = Agent(MODEL, tools=[toolbox.open], approver=person, engine=engine)
    reply = agent.run(
        calls(("open", {"path": "run.sh"}), ("open", {"link": "https://example.com"}))
    )
    assert "program or script" in reply.text
    assert [a.tool for a in asked] == ["open"] and "example.com" in asked[0].summary


@pytest.mark.skipif(sys.platform != "darwin", reason="macOS asks in its own windows")
def test_the_person_is_told_wherever_they_are(engine: Engine, project: Path) -> None:
    told: list[Notice] = []
    agent = Agent(MODEL, tools=[toolbox.terminal], notifier=told.append, engine=engine)
    waits = "osascript() { sleep 4; }; osascript -e 'tell application \"Safari\" to activate'"
    agent.run(calls(("run_command", {"command": waits})))
    assert [n.kind for n in told] == ["command_ran", "system_asking", "system_asking"]
    assert told[0].message == waits
    assert "control Safari" in told[1].message and told[1].tool == "run_command"
    assert "carrying on" in told[2].message


def test_the_computer_can_never_use_these_tools_parts(engine: Engine, project: Path) -> None:
    lean = toolbox.computer(never_use_these_tools=["clipboard", "screenshot"])(ask="everything")
    assert dict(lean.settings) == {
        "never_use_these_tools": ["clipboard", "screenshot"],
        "ask": "everything",
    }
    with pytest.raises(ValueError, match=r"only for toolbox\.computer"):
        toolbox.files(never_use_these_tools=["terminal"])
    with pytest.raises(ValueError, match="no part 'mouse'"):
        toolbox.computer(never_use_these_tools=["mouse"])
    with pytest.raises(ValueError, match="leaves no tools"):
        toolbox.computer(never_use_these_tools=list(toolbox.COMPUTER_PARTS))
    agent = Agent(
        MODEL, tools=[toolbox.computer(never_use_these_tools=["terminal"])], engine=engine
    )
    reply = agent.run(calls(("run_command", {"command": "echo hi"})))
    assert "hi\n" not in reply.text


def test_the_web_and_mouse_tools_are_in_the_toolbox(engine: Engine) -> None:
    tools = [
        toolbox.web_search,
        toolbox.read_site,
        toolbox.web_fetch,
        toolbox.mouse_and_keyboard,
        toolbox.record_screen,
    ]
    assert [t.name for t in tools] == [
        "web_search",
        "read_site",
        "web_fetch",
        "mouse_and_keyboard",
        "record_screen",
    ]
    Agent(MODEL, tools=[*tools, toolbox.screenshot], engine=engine)


def test_the_person_sees_each_change(
    engine: Engine, project: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    told: list[Notice] = []
    agent = Agent(MODEL, tools=[toolbox.files], notifier=told.append, engine=engine)
    agent.run(
        calls(
            ("edit_file", {"path": "notes.md", "old_text": "rice", "new_text": "beans"}),
            ("make_folder", {"path": "shop"}),
        )
    )
    assert [n.kind for n in told] == ["file_changed", "file_changed"]
    edit = told[0]
    assert edit.message.startswith("Edited ") and edit.path.endswith("notes.md")
    assert (edit.added, edit.removed) == (1, 1)
    assert "- Buy rice." in edit.diff and "+ Buy beans." in edit.diff
    assert told[1].message.startswith("Made ") and told[1].diff == ""
    tell_in_terminal(edit)
    shown = capsys.readouterr().err
    assert "Edited" in shown and "(+1 -1)" in shown and "+ Buy beans." in shown
