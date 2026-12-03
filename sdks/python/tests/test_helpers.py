from __future__ import annotations

import queue
from unittest import mock

import pytest

from nexalware_agentos import Agent, AgentEvent, HelperSummary, Labels
from nexalware_agentos._proto import engine_pb2 as pb
from nexalware_agentos.agents import AgentRun, _reply

MODEL = "fake/echo-2026"
pytestmark = pytest.mark.filterwarnings("ignore::nexalware_agentos.AgentAdvice")


def test_the_reply_lists_each_helper() -> None:
    done = pb.RunCompleted(
        run_id="run_lead",
        text="Kenya.",
        helpers=[
            pb.HelperSummary(
                run_id="run_h1",
                task="Nigeria",
                outcome=pb.HELPER_OUTCOME_COMPLETED,
                model="groq/openai/gpt-oss-120b",
                seconds=4.5,
                usage=pb.Usage(input_tokens=900, output_tokens=120),
                cost_usd=0.0004,
                cost_known=True,
            ),
            pb.HelperSummary(run_id="run_h2", task="Ghana", outcome=pb.HELPER_OUTCOME_FAILED),
            pb.HelperSummary(run_id="run_h3", task="Kenya", outcome=pb.HELPER_OUTCOME_CANCELLED),
        ],
    )
    reply = _reply(done, MODEL)
    first, second, third = reply.helpers
    assert first == HelperSummary(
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


def test_helper_progress_says_which_part() -> None:
    run: AgentRun[AgentEvent] = AgentRun(
        Agent(MODEL), mock.MagicMock(), queue.Queue(), True, Labels(), None
    )
    progress = pb.Progress(
        kind=pb.PROGRESS_KIND_HELPER_STARTED,
        run_id="run_h1",
        parent_run_id="run_lead",
        task="Nigeria",
        message="Started a helper: Nigeria",
    )
    event = run._handle(pb.AgentEvent(progress=progress))
    run._pool.shutdown(wait=True)
    assert event == AgentEvent(
        "progress",
        progress="helper_started",
        message="Started a helper: Nigeria",
        task="Nigeria",
        run_id="run_h1",
    )


def test_a_reply_without_helpers_has_none(engine: object) -> None:
    reply = Agent(MODEL, engine=engine).run("hi")  # type: ignore[arg-type]
    assert reply.helpers == ()
