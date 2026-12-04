from __future__ import annotations

import asyncio
import dataclasses
import enum
import json
import threading
import warnings
from typing import Literal

import pytest

from nexalware_agentos import (
    Agent,
    AgentAdvice,
    Engine,
    Labels,
    NexalwareError,
    ToolContext,
    ToolDefinitionError,
    tool,
)
from nexalware_agentos._schema import parameters

MODEL = "fake/echo-2026"
pytestmark = pytest.mark.filterwarnings("ignore::nexalware_agentos.AgentAdvice")


def calls(*pairs: tuple[str, dict[str, object]]) -> str:
    """Script the fake model to ask for these tool calls."""
    return "call:" + json.dumps([list(p) for p in pairs])


def weather(city: str, unit: Literal["c", "f"] = "c") -> str:
    """Get the weather in a city.

    Args:
        city: The city's name.
        unit: Celsius or Fahrenheit.
    """
    return f"{city} 31{unit}"


class Size(enum.Enum):
    """Sizes."""

    SMALL = "small"
    LARGE = "large"


@dataclasses.dataclass
class Order:
    """An order."""

    item: str
    size: Size
    count: int = 1


def test_schema_from_hints_and_docstring() -> None:
    schema, context = parameters(weather, ToolContext)
    assert context is None
    assert schema == {
        "type": "object",
        "properties": {
            "city": {"type": "string", "description": "The city's name."},
            "unit": {"enum": ["c", "f"], "description": "Celsius or Fahrenheit."},
        },
        "required": ["city"],
        "additionalProperties": False,
    }


def test_schema_of_records_and_context() -> None:
    def place(order: Order, notes: list[str] | None, ctx: ToolContext) -> str:
        """Place an order."""
        return ""

    schema, context = parameters(place, ToolContext)
    assert context == "ctx"
    order = schema["properties"]["order"]
    assert order["properties"]["size"] == {"enum": ["small", "large"]}
    assert order["required"] == ["item", "size"]
    assert schema["properties"]["notes"] == {
        "anyOf": [{"type": "array", "items": {"type": "string"}}, {"type": "null"}]
    }


def test_bad_tools_say_what_to_change() -> None:
    def undocumented(x: int) -> int:
        return x

    def spread(*args: int) -> int:
        """Add."""
        return 0

    def strange(x: complex) -> int:
        """Odd."""
        return 0

    with pytest.raises(ToolDefinitionError, match="add a docstring"):
        Agent(tools=[undocumented])
    with pytest.raises(ToolDefinitionError, match="list each argument"):
        Agent(tools=[spread])
    with pytest.raises(ToolDefinitionError, match="not supported"):
        Agent(tools=[strange])
    with pytest.raises(ToolDefinitionError, match="two tools"):
        Agent(tools=[weather, tool(weather)])


def test_answers_without_tools(engine: Engine) -> None:
    reply = Agent(MODEL, engine=engine).run("hi")
    assert reply.text == "Hello from the fake"
    assert reply.tool_calls == 0


def test_runs_tools_in_parallel(engine: Engine) -> None:
    both = threading.Barrier(2, timeout=5)

    def slow_weather(city: str) -> str:
        """Get the weather."""
        both.wait()
        return f"{city} 31C"

    agent = Agent(MODEL, tools=[tool(slow_weather, name="weather")], engine=engine)
    reply = agent.run(calls(("weather", {"city": "Lagos"}), ("weather", {"city": "Kano"})))
    assert reply.text == 'Got: "Lagos 31C" | "Kano 31C"'
    assert reply.updates == ("Let me check.",)
    assert reply.tool_calls == 2
    assert reply.steps == 2
    assert reply.cost_usd is None
    assert reply.run_id


def test_one_at_a_time_tools_wait(engine: Engine) -> None:
    running = 0
    most = 0
    lock = threading.Lock()

    def count(n: int) -> int:
        """Count."""
        nonlocal running, most
        with lock:
            running += 1
            most = max(most, running)
        threading.Event().wait(0.05)
        with lock:
            running -= 1
        return n

    agent = Agent(MODEL, tools=[tool(count, parallel=False)], engine=engine)
    reply = agent.run(calls(("count", {"n": 1}), ("count", {"n": 2}), ("count", {"n": 3})))
    assert reply.text == "Got: 1 | 2 | 3"
    assert most == 1


def test_converts_arguments_and_passes_context(engine: Engine) -> None:
    seen: list[object] = []

    def place(order: Order, ctx: ToolContext) -> Order:
        """Place an order."""
        seen.extend([order, ctx])
        return order

    agent = Agent(MODEL, tools=[place], engine=engine)

    reply = agent.run(
        calls(("place", {"order": {"item": "tea", "size": "large"}})),
        labels=Labels(user="u1", thread="t1"),
    )
    assert seen[0] == Order("tea", Size.LARGE)
    ctx = seen[1]
    assert isinstance(ctx, ToolContext)
    assert (ctx.user, ctx.thread, ctx.run_id) == ("u1", "t1", reply.run_id)
    assert ctx.idempotency_key
    assert reply.text == 'Got: {"item": "tea", "size": "large", "count": 1}'


def test_tool_errors_reach_the_model(engine: Engine) -> None:
    def broken(city: str) -> str:
        """Always fails."""
        raise ValueError(f"no data for {city}")

    reply = Agent(MODEL, tools=[broken], engine=engine).run(calls(("broken", {"city": "Jos"})))
    assert "ValueError: no data for Jos" in reply.text


def test_stream_text_and_events(engine: Engine) -> None:
    agent = Agent(MODEL, tools=[weather], engine=engine)
    with agent.stream(calls(("weather", {"city": "Abuja"}))) as run:
        texts = list(run)
    assert "".join(texts) == 'Let me check.Got: "Abuja 31c"'
    assert run.result().text == 'Got: "Abuja 31c"'

    kinds = [e.kind for e in agent.stream(calls(("weather", {"city": "Abuja"})), events=True)]
    assert kinds[0] == "started"
    assert "tool_call" in kinds
    assert kinds[-1] == "done"


def test_on_text_and_terminal(engine: Engine, capsys: pytest.CaptureFixture[str]) -> None:
    pieces: list[str] = []
    Agent(MODEL, engine=engine).run("hi", on_text=pieces.append)
    assert "".join(pieces) == "Hello from the fake"
    assert capsys.readouterr().out == ""
    Agent(MODEL, stream=True, engine=engine).run("hi")
    assert capsys.readouterr().out == "Hello from the fake\n"


def test_message_while_running(engine: Engine) -> None:
    started = threading.Event()
    release = threading.Event()

    def slow(city: str) -> str:
        """Slow lookup."""
        started.set()
        release.wait(5)
        return city

    agent = Agent(MODEL, tools=[slow], engine=engine)
    run = agent.stream(calls(("slow", {"city": "Ibadan"})), events=True)
    progress: list[str] = []
    for event in run:
        if event.kind == "tool_call":
            assert started.wait(5)
            run.send("also Kano please")
        if event.kind == "progress":
            progress.append(event.progress)
            if event.progress == "message_received":
                release.set()
    assert "message_received" in progress
    assert run.result().text == "You said: also Kano please"
    with pytest.raises(RuntimeError, match="finished"):
        run.send("late")


def test_cancel_stops_the_run(engine: Engine) -> None:
    release = threading.Event()

    def stuck(city: str) -> str:
        """Never returns in time."""
        release.wait(5)
        return city

    run = Agent(MODEL, tools=[stuck], engine=engine).stream(calls(("stuck", {"city": "x"})))
    for _ in run:
        run.cancel()
        break
    release.set()
    with pytest.raises(RuntimeError, match="cancelled"):
        run.result()


def test_limits_reach_the_engine(engine: Engine) -> None:
    agent = Agent(MODEL, tools=[weather], max_cost_usd=0.01, engine=engine)
    with pytest.raises(NexalwareError) as failure:
        agent.run("hi")
    assert failure.value.code == "invalid_request"
    assert "price" in str(failure.value), str(failure.value)


def test_async_run_with_async_tool(engine: Engine) -> None:
    async def lookup(city: str) -> str:
        """Async lookup."""
        await asyncio.sleep(0.01)
        return city.upper()

    async def main() -> tuple[str, list[str]]:
        agent = Agent(MODEL, tools=[lookup], engine=engine)
        pieces: list[str] = []
        async for text in agent.astream(calls(("lookup", {"city": "kano"}))):
            pieces.append(text)
        reply = await agent.arun("hi")
        return reply.text, pieces

    text, pieces = asyncio.run(main())
    assert text == "You said: hi" or text == "Hello from the fake"
    assert "".join(pieces) == 'Let me check.Got: "KANO"'


def test_advice_reaches_the_developer_once(engine: Engine) -> None:
    agent = Agent(MODEL, engine=engine)
    with pytest.warns(AgentAdvice, match="not yet tested at splitting big tasks") as caught:
        agent.run("hi")
        agent.run("hi again")
    assert len(caught) == 1
    assert "nexalware/agent" in str(caught[0].message)


def test_crew_agents_off_hides_the_advice(engine: Engine) -> None:
    with warnings.catch_warnings():
        warnings.simplefilter("error", AgentAdvice)
        Agent(MODEL, crew_agents=0, engine=engine).run("hi")
    with pytest.raises(ValueError, match="between 0 and 16"):
        Agent(MODEL, crew_agents=17)


def sent_texts() -> list[str]:
    """What the fake model was last sent, after the instructions."""
    from conftest import FakeOpenAI, _content

    messages = FakeOpenAI.last_body["messages"]
    assert isinstance(messages, list)
    return [_content(m) for m in messages[1:]]


def test_memory_remembers_the_thread_and_forgets_on_request(engine: Engine) -> None:
    agent = Agent(MODEL, name="memo", tools=[weather], memory=True, engine=engine)
    agent.run("My name is Ada.", thread="chat-ada")
    agent.run("What is my name?", thread="chat-ada")
    assert sent_texts() == ["My name is Ada.", "You said: My name is Ada.", "What is my name?"]

    agent.run("Hi", thread="chat-other")
    assert sent_texts() == ["Hi"]

    assert agent.forget("chat-ada") == 4
    agent.run("Do you know me?", thread="chat-ada")
    assert sent_texts() == ["Do you know me?"]


def test_memory_needs_a_thread(engine: Engine) -> None:
    agent = Agent(MODEL, tools=[weather], memory=True, engine=engine)
    with pytest.raises(NexalwareError, match="memory needs a thread") as failure:
        agent.run("Hi")
    assert failure.value.code == "invalid_request"
    with pytest.raises(ValueError, match="differ"):
        agent.run("Hi", thread="a", labels=Labels(thread="b"))
