from __future__ import annotations

import queue
from unittest import mock

import pytest

from nexalware_agentos import Agent, AgentEvent, CrewAgentSummary, Labels, Plan, PlanTask
from nexalware_agentos._proto import engine_pb2 as pb
from nexalware_agentos.agents import AgentRun, _reply

MODEL = "fake/echo-2026"
pytestmark = pytest.mark.filterwarnings("ignore::nexalware_agentos.AgentAdvice")


def test_the_reply_lists_each_crew_agent() -> None:
    done = pb.RunCompleted(
        run_id="run_lead",
        text="Kenya.",
        crew_agents=[
            pb.CrewAgentSummary(
                run_id="run_h1",
                task="Nigeria",
                outcome=pb.CREW_AGENT_OUTCOME_COMPLETED,
                model="groq/openai/gpt-oss-120b",
                seconds=4.5,
                usage=pb.Usage(input_tokens=900, output_tokens=120),
                cost_usd=0.0004,
                cost_known=True,
            ),
            pb.CrewAgentSummary(
                run_id="run_h2", task="Ghana", outcome=pb.CREW_AGENT_OUTCOME_FAILED
            ),
            pb.CrewAgentSummary(
                run_id="run_h3", task="Kenya", outcome=pb.CREW_AGENT_OUTCOME_CANCELLED
            ),
        ],
    )
    reply = _reply(done, MODEL)
    first, second, third = reply.crew_agents
    assert first == CrewAgentSummary(
        task="Nigeria",
        outcome="completed",
        model="groq/openai/gpt-oss-120b",
        seconds=4.5,
        usage=first.usage,
        cost_usd=0.0004,
        run_id="run_h1",
    )
    assert first.usage.input_tokens == 900
    assert (second.outcome, second.cost_usd) == ("failed", None)
    assert third.outcome == "cancelled"


def test_crew_agent_progress_says_which_part() -> None:
    run: AgentRun[AgentEvent] = AgentRun(
        Agent(MODEL), mock.MagicMock(), queue.Queue(), True, Labels(), None
    )
    progress = pb.Progress(
        kind=pb.PROGRESS_KIND_CREW_AGENT_STARTED,
        run_id="run_h1",
        parent_run_id="run_lead",
        task="Nigeria",
        message="Started a crew agent: Nigeria",
    )
    event = run._handle(pb.AgentEvent(progress=progress))
    run._pool.shutdown(wait=True)
    assert event == AgentEvent(
        "progress",
        progress="crew_agent_started",
        message="Started a crew agent: Nigeria",
        task="Nigeria",
        run_id="run_h1",
    )


def test_a_plan_is_shown_as_it_stands() -> None:
    run: AgentRun[AgentEvent] = AgentRun(
        Agent(MODEL), mock.MagicMock(), queue.Queue(), True, Labels(), None
    )
    changed = pb.PlanChanged(
        run_id="run_lead",
        paused="the person said no",
        tasks=[
            pb.PlanTask(id=1, label="Site", task="Check", status=pb.PLAN_TASK_STATUS_DONE),
            pb.PlanTask(
                id=2, label="Fix", after=[1], status=pb.PLAN_TASK_STATUS_NEEDS_DECISION, why="ask"
            ),
        ],
    )
    event = run._handle(pb.AgentEvent(plan=changed))
    run._pool.shutdown(wait=True)
    tasks = (
        PlanTask(1, "Site", "Check", (), "done"),
        PlanTask(2, "Fix", "", (1,), "needs_decision", why="ask"),
    )
    plan = Plan(tasks, paused="the person said no")
    assert event == AgentEvent("plan", run_id="run_lead", plan=plan)


def test_a_reply_without_crew_agents_has_none(engine: object) -> None:
    reply = Agent(MODEL, engine=engine).run("hi")  # type: ignore[arg-type]
    assert reply.crew_agents == ()


def test_the_old_helpers_name_still_works_with_a_warning() -> None:
    with pytest.warns(DeprecationWarning, match="crew_agents"):
        agent = Agent(MODEL, helpers=2)
    assert agent.crew_agents == 2
