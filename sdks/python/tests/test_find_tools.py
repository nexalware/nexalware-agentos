from __future__ import annotations

import json
import sys
from pathlib import Path

import pytest
from conftest import FakeOpenAI

from nexalware_agentos import MCP, Agent, Driver, Engine, NexalwareError, ToolDefinitionError, tool

MODEL = "fake/echo-2026"
SERVER = str(Path(__file__).with_name("fake_mcp_server.py"))
pytestmark = pytest.mark.filterwarnings("ignore::nexalware_agentos.AgentAdvice")


def notes(engine: Engine, **settings: object) -> MCP:
    return MCP("notes", start_command=[sys.executable, SERVER], engine=engine, **settings)  # type: ignore[arg-type]


def calls(*pairs: tuple[str, dict[str, object]]) -> str:
    return "call:" + json.dumps([list(p) for p in pairs])


def sent_tools() -> set[str]:
    tools = FakeOpenAI.last_body["tools"]
    assert isinstance(tools, list)
    return {t["function"]["name"] for t in tools}


def sent_text() -> str:
    return json.dumps(FakeOpenAI.last_body["messages"])


def test_tools_are_held_back_until_needed(engine: Engine) -> None:
    Agent(MODEL, tools=[notes(engine)], engine=engine).run("zzz")
    assert "find_tools" in sent_tools()
    assert not any(name.startswith("notes__") for name in sent_tools())


def test_found_tools_can_then_be_called(engine: Engine) -> None:
    agent = Agent(MODEL, tools=[notes(engine)], engine=engine)
    run = agent.stream(calls(("find_tools", {"what": "delete a note"})), events=True)
    progress = [(e.progress, e.service) for e in run if e.kind == "progress"]
    assert "looking_for_tools" in [kind for kind, _ in progress]
    assert "notes__delete" in sent_tools()


def test_always_show_these_tools_and_about_reach_the_model(engine: Engine) -> None:
    server = notes(engine, always_show_these_tools=["where"], about="our office notebook")
    Agent(MODEL, tools=[server], engine=engine).run("zzz")
    assert "notes__where" in sent_tools()
    assert "notes__delete" not in sent_tools()
    assert "our office notebook" in sent_text()


@pytest.mark.parametrize("setting", ["never", "when_there_are_many"])
def test_few_tools_are_all_sent_when_asked(engine: Engine, setting: str) -> None:
    Agent(MODEL, tools=[notes(engine)], find_tools=setting, engine=engine).run("zzz")  # type: ignore[arg-type]
    assert "find_tools" not in sent_tools()
    assert {"notes__search", "notes__delete", "notes__where"} <= sent_tools()


def test_a_service_to_connect_reaches_the_app(engine: Engine) -> None:
    agent = Agent(MODEL, can_be_connected={"notion": "pages and wikis"}, engine=engine)
    run = agent.stream(calls(("find_tools", {"what": "save it in a wiki page"})), events=True)
    offers = [e for e in run if e.progress == "service_can_be_connected"]
    assert [e.service for e in offers] == ["notion"]
    assert "Connect it" in offers[0].message


def test_services_to_connect_cost_nothing_until_needed(engine: Engine) -> None:
    Agent(MODEL, can_be_connected={"notion": "pages and wikis"}, engine=engine).run("zzz")
    assert "pages and wikis" not in json.dumps(FakeOpenAI.last_body)


def test_a_wrong_tool_name_lists_the_right_ones(engine: Engine) -> None:
    server = notes(engine, always_show_these_tools=["serch"])
    with pytest.raises(NexalwareError) as caught:
        Agent(MODEL, tools=[server], engine=engine).run("hi")
    assert "always_show_these_tools" in str(caught.value) + caught.value.for_developer


def test_settings_are_checked_in_plain_words(engine: Engine) -> None:
    with pytest.raises(ValueError, match="'when_there_are_many'"):
        Agent(MODEL, find_tools="sometimes", engine=engine)  # type: ignore[arg-type]
    with pytest.raises(ToolDefinitionError, match='remove find_tools="never"'):
        Agent(MODEL, find_tools="never", can_be_connected={"notion": "notes"}, engine=engine)
    with pytest.raises(ToolDefinitionError, match="maps each service"):
        Agent(MODEL, can_be_connected=["notion"], engine=engine)  # type: ignore[arg-type]
    with pytest.raises(ToolDefinitionError, match="what 'notion' is for"):
        Agent(MODEL, can_be_connected={"notion": " "}, engine=engine)
    with pytest.raises(ToolDefinitionError, match="1-64 letters"):
        Agent(MODEL, can_be_connected={"my notion": "notes"}, engine=engine)
    with pytest.raises(ToolDefinitionError, match="list of tool names"):
        notes(engine, always_show_these_tools="search")
    with pytest.raises(ToolDefinitionError, match="add it there too"):
        notes(engine, always_show_these_tools=["where"], use_only_these_tools=["search"])
    with pytest.raises(ToolDefinitionError, match="at most 500"):
        Driver("weather", about="x" * 501)


def test_old_results_are_shortened_unless_turned_off(engine: Engine) -> None:
    @tool
    def report() -> str:
        """Read the report."""
        return "Report start. " + "All is well. " * 460

    for shorten in (True, False):
        agent = Agent(
            MODEL,
            name=f"reader-{shorten}",
            tools=[report],
            memory=True,
            shorten_old_results=shorten,
            engine=engine,
        )
        for _ in range(14):
            agent.run(calls(("report", {})), thread="chat-report")
        agent.run("Thanks", thread="chat-report")
        assert ("read_old_result" in sent_tools()) is shorten
        assert ("call read_old_result with id" in sent_text()) is shorten
