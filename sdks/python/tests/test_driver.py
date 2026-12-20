from __future__ import annotations

import json
import shutil

import pytest

from nexalware_agentos import (
    Agent,
    ApprovalRequest,
    Driver,
    Engine,
    NexalwareError,
    ToolDefinitionError,
)

MODEL = "fake/echo-2026"
pytestmark = pytest.mark.filterwarnings("ignore::nexalware_agentos.AgentAdvice")
needs_go = pytest.mark.skipif(
    shutil.which("go") is None, reason="building the test driver needs Go"
)


def calls(*pairs: tuple[str, dict[str, object]]) -> str:
    """Script the fake model to ask for these tool calls."""
    return "call:" + json.dumps([list(p) for p in pairs])


@needs_go
def test_an_agent_uses_a_tool_driver_and_its_rules(engine: Engine) -> None:
    asked: list[ApprovalRequest] = []

    def approver(request: ApprovalRequest) -> bool:
        asked.append(request)
        return True

    agent = Agent(
        MODEL,
        tools=[Driver("weather", never_use_these_tools=["hidden"], ask_before_using=["forecast"])],
        approver=approver,
        engine=engine,
    )
    reply = agent.run(
        calls(
            ("weather__forecast", {"city": "Lagos"}),
            ("weather__send_alert", {"city": "Lagos"}),
        )
    )
    assert "sunny in Lagos" in reply.text
    assert "alert sent about Lagos" in reply.text
    assert sorted(r.tool for r in asked) == ["weather__forecast", "weather__send_alert"]


def test_driver_settings_are_checked_in_plain_words(engine: Engine) -> None:
    with pytest.raises(ToolDefinitionError, match=r"\[drivers.<name>\]"):
        Driver("my weather")
    with pytest.raises(ToolDefinitionError, match="list of tool names"):
        Driver("weather", ask_before_using="forecast")
    with pytest.raises(ToolDefinitionError, match="both"):
        Driver("weather", use_only_these_tools=["a"], never_use_these_tools=["a"])
    with pytest.raises(ToolDefinitionError, match="always_show_these_tools and never"):
        Driver("weather", always_show_these_tools=["a"], never_use_these_tools=["a"])
    with pytest.raises(ToolDefinitionError, match="named 'weather'"):
        Agent(MODEL, tools=[Driver("weather"), Driver("weather")], engine=engine)


@needs_go
def test_a_missing_driver_is_explained(engine: Engine) -> None:
    agent = Agent(MODEL, tools=[Driver("snow")], engine=engine)
    with pytest.raises(NexalwareError, match='no tool driver "snow"'):
        agent.run("hi")
