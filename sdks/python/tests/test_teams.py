from __future__ import annotations

import json
import warnings

import pytest

from nexalware_agentos import (
    Agent,
    AgentAdvice,
    ApprovalRequest,
    Engine,
    ToolContext,
    ToolDefinitionError,
    actions,
    tool,
)

MODEL = "fake/echo-2026"
pytestmark = pytest.mark.filterwarnings("ignore::nexalware_agentos.AgentAdvice")


def calls(*pairs: tuple[str, dict[str, object]]) -> str:
    """Script the fake model to ask for these tool calls."""
    return "call:" + json.dumps([list(p) for p in pairs])


def test_an_agent_uses_another_as_a_tool(engine: Engine) -> None:
    seen: list[tuple[str, str]] = []

    def weather(city: str) -> str:
        """Get the weather in a city."""
        return f"{city} 31C"

    def notes(text: str, context: ToolContext) -> str:
        """Write a note."""
        seen.append((text, context.run_id))
        return "noted"

    researcher = Agent(MODEL, name="researcher", tools=[weather], engine=engine)
    writer = Agent(
        MODEL, name="writer", tools=[researcher.as_tool("Finds facts."), notes], engine=engine
    )
    task = calls(("weather", {"city": "Lagos"}))
    with writer.stream(calls(("researcher", {"task": task})), events=True) as run:
        events = list(run)
    reply = run.result()
    assert reply.text == 'Got: "Got: \\"Lagos 31C\\""'
    asked = [(e.agent, e.tool) for e in events if e.kind == "tool_call"]
    assert asked == [("researcher", "weather")]
    words = "".join(e.text for e in events if e.kind == "text")
    assert "Lagos 31C" not in words.replace(reply.text, "")


def test_a_child_s_approvals_go_to_the_parent_s_approver(engine: Engine) -> None:
    asked: list[ApprovalRequest] = []
    sent: list[str] = []

    @tool(approval=True, effects=["money"])
    def pay(to: str) -> str:
        """Pay someone."""
        sent.append(to)
        return f"paid {to}"

    def manager(request: ApprovalRequest) -> bool:
        asked.append(request)
        return True

    bank = Agent(MODEL, name="bank", tools=[pay], engine=engine)
    boss = Agent(
        MODEL, name="boss", tools=[bank.as_tool("Moves money.")], approver=manager, engine=engine
    )
    reply = boss.run(calls(("bank", {"task": calls(("pay", {"to": "Ada"}))})))
    assert sent == ["Ada"] and len(asked) == 1 and asked[0].agent == "bank"
    action = actions.get(asked[0].id, engine=engine)
    assert action.agent == "bank" and action.status == "done"
    assert "paid Ada" in reply.text


@pytest.mark.filterwarnings("default::nexalware_agentos.AgentAdvice")
def test_the_approver_warning_covers_the_team(engine: Engine) -> None:
    @tool(approval=True)
    def wipe(path: str) -> str:
        """Delete a folder."""
        return path

    with warnings.catch_warnings():
        warnings.simplefilter("error")
        cleaner = Agent(MODEL, name="cleaner", tools=[wipe], engine=engine)
    boss = Agent(
        MODEL, name="boss", tools=[cleaner.as_tool("Cleans up.")], crew_agents=0, engine=engine
    )
    with pytest.warns(AgentAdvice, match="cleaner.wipe need approval"):
        boss.run("hi")


def test_teams_say_what_to_change() -> None:
    plain = Agent(MODEL)
    with pytest.raises(ToolDefinitionError, match="its own name"):
        plain.as_tool("Helps.")
    with pytest.raises(ToolDefinitionError, match="cannot have memory"):
        Agent(MODEL, name="keeper", memory=True).as_tool("Remembers.")
    with pytest.raises(ToolDefinitionError, match="needs a description"):
        Agent(MODEL, name="quiet").as_tool(" ")
    a = Agent(MODEL, name="a")
    with pytest.raises(ToolDefinitionError, match="two agents are named 'a'"):
        Agent(MODEL, name="a", tools=[a.as_tool("Helps.", name="crew_agent")])
    b = Agent(MODEL, name="b", tools=[a.as_tool("Helps.")])
    c = Agent(MODEL, name="c", tools=[b.as_tool("Helps.")])
    with pytest.raises(ToolDefinitionError, match="at most 3 levels"):
        Agent(MODEL, name="d", tools=[c.as_tool("Helps.")])
    with pytest.raises(ToolDefinitionError, match="two tools are named 'a'"):
        Agent(
            MODEL, name="e", tools=[a.as_tool("Helps."), tool(lambda: 1, name="a", description="x")]
        )
