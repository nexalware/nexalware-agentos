from __future__ import annotations

import asyncio
import dataclasses
import json
import queue
import re
import threading
import time
import warnings
from typing import Any
from unittest import mock

import pytest

from nexalware_agentos import (
    Agent,
    AgentAdvice,
    Approval,
    ApprovalRequest,
    Engine,
    Labels,
    NexalwareError,
    Notice,
    Tool,
    ToolContext,
    ToolDefinitionError,
    actions,
    ask_in_terminal,
    tell_in_terminal,
    tool,
)
from nexalware_agentos._proto import engine_pb2 as pb
from nexalware_agentos.agents import AgentRun

MODEL = "fake/echo-2026"
pytestmark = pytest.mark.filterwarnings("ignore::nexalware_agentos.AgentAdvice")


def calls(*pairs: tuple[str, dict[str, object]]) -> str:
    """Script the fake model to ask for these tool calls."""
    return "call:" + json.dumps([list(p) for p in pairs])


class Bank:
    """A pretend bank that records every transfer it is asked to make."""

    def __init__(self) -> None:
        self.sent: list[tuple[str, float]] = []
        self.contexts: list[ToolContext] = []

    def tool(self, **options: Any) -> Tool:
        """A send_money tool with the given approval, effects and limits."""

        def send_money(to: str, amount: float, context: ToolContext) -> str:
            """Send money to a saved payee.

            Args:
                to: The payee.
                amount: How much, in dollars.
            """
            self.sent.append((to, amount))
            self.contexts.append(context)
            return f"sent {amount} to {to}"

        made: Tool = tool(send_money, **options)
        return made


def money(bank: Bank, **limits: Any) -> Tool:
    """A money tool that asks first, with optional limits."""
    return bank.tool(approval=True, effects=["money"], amount="amount", **limits)


def test_sensitive_tools_say_what_to_change() -> None:
    bank = Bank()
    with pytest.raises(ToolDefinitionError, match="must ask first"):
        bank.tool(effects=["money"])
    with pytest.raises(ToolDefinitionError, match="need amount"):
        bank.tool(approval=True, max_amount=10)
    with pytest.raises(ToolDefinitionError, match="required argument of type float or int"):
        bank.tool(approval=True, amount="to")
    with pytest.raises(ToolDefinitionError, match="unknown effect"):
        bank.tool(effects=["teleport"])
    with pytest.raises(ToolDefinitionError, match="effects is a list"):
        bank.tool(effects="money")
    with pytest.raises(ToolDefinitionError, match="for sensitive tools"):
        bank.tool(amount="amount")
    with pytest.raises(ToolDefinitionError, match="positive"):
        bank.tool(approval=True, amount="amount", max_total=0)

    @tool(approval=True, effects=["messages", "messages"])
    def notify(text: str) -> str:
        """Send a text message."""
        return text

    assert notify.approval and notify.effects == ("messages",)


@pytest.mark.filterwarnings("default::nexalware_agentos.AgentAdvice")
def test_approval_tools_without_an_approver_are_flagged_once(engine: Engine) -> None:
    agent = Agent(MODEL, tools=[money(Bank())], crew_agents=0, engine=engine)
    with pytest.warns(AgentAdvice, match="send_money need approval but this agent has no approver"):
        agent.run("hi")
    with warnings.catch_warnings():
        warnings.simplefilter("error")
        agent.run("hi")


def test_approved_call_runs_once_and_is_recorded(engine: Engine) -> None:
    bank = Bank()
    asked: list[ApprovalRequest] = []

    def manager(request: ApprovalRequest) -> bool:
        asked.append(request)
        return True

    agent = Agent(MODEL, tools=[money(bank)], approver=manager, engine=engine)
    reply = agent.run(calls(("send_money", {"to": "Ada", "amount": 120})), thread="t-ok")
    assert bank.sent == [("Ada", 120.0)]
    assert reply.text == 'Got: "sent 120.0 to Ada"'
    request = asked[0]
    assert request.tool == "send_money" and request.arguments == {"to": "Ada", "amount": 120}
    assert request.amount == 120 and request.effects == ("money",)
    assert "Ada" in request.summary and "120" in request.summary
    assert not request.can_approve_for_run and not request.repeat
    assert request.thread == "t-ok"
    action = actions.get(request.id, engine=engine)
    assert bank.contexts[0].action_id == request.id
    assert action.status == "done"
    assert action.approver.endswith("manager")
    assert action.output == "sent 120.0 to Ada"
    assert action.idempotency_key == bank.contexts[0].idempotency_key
    assert action.thread == "t-ok" and action.created and action.finished


def test_no_approver_means_no(engine: Engine) -> None:
    bank = Bank()
    agent = Agent(MODEL, tools=[money(bank)], engine=engine)
    reply = agent.run(calls(("send_money", {"to": "Ada", "amount": 5})))
    assert bank.sent == []
    assert "declined" in reply.text
    found = actions.list(run_id=reply.run_id, engine=engine)
    assert [a.status for a in found] == ["rejected"]
    assert "no approver" in found[0].reason


def test_rejection_reason_and_failing_approvers(engine: Engine) -> None:
    bank = Bank()

    def strict(request: ApprovalRequest) -> Approval:
        return Approval(False, reason="not on the payee list", approver="ops@example.com")

    reply = Agent(MODEL, tools=[money(bank)], approver=strict, engine=engine).run(
        calls(("send_money", {"to": "Eve", "amount": 5}))
    )
    assert "not on the payee list" in reply.text
    rejected = actions.list(run_id=reply.run_id, engine=engine)[0]
    assert rejected.approver == "ops@example.com" and rejected.status == "rejected"

    def broken(request: ApprovalRequest) -> bool:
        raise ConnectionError("approvals service down")

    reply = Agent(MODEL, tools=[money(bank)], approver=broken, engine=engine).run(
        calls(("send_money", {"to": "Eve", "amount": 5}))
    )
    assert "approver failed" in actions.list(run_id=reply.run_id, engine=engine)[0].reason

    def vague(request: ApprovalRequest) -> object:
        return "yes"

    reply = Agent(MODEL, tools=[money(bank)], approver=vague, engine=engine).run(  # type: ignore[arg-type]
        calls(("send_money", {"to": "Eve", "amount": 5}))
    )
    assert "returned str" in actions.list(run_id=reply.run_id, engine=engine)[0].reason
    assert bank.sent == []


def test_limits_refuse_before_asking(engine: Engine) -> None:
    bank = Bank()
    asked: list[ApprovalRequest] = []

    def manager(request: ApprovalRequest) -> bool:
        asked.append(request)
        return True

    agent = Agent(MODEL, tools=[money(bank, max_amount=100)], approver=manager, engine=engine)
    reply = agent.run(calls(("send_money", {"to": "Ada", "amount": 5000})))
    assert asked == [] and bank.sent == []
    refused = actions.list(run_id=reply.run_id, engine=engine)[0]
    assert refused.status == "refused" and refused.amount == 5000


def test_a_repeat_needs_confirming(engine: Engine) -> None:
    bank = Bank()
    asked: list[ApprovalRequest] = []

    def yes(request: ApprovalRequest) -> bool:
        asked.append(request)
        return True

    twice = calls(
        ("send_money", {"to": "Ada", "amount": 10}), ("send_money", {"to": "Ada", "amount": 10})
    )
    reply = Agent(MODEL, tools=[money(bank)], approver=yes, engine=engine).run(twice)
    assert bank.sent == [("Ada", 10.0)]
    assert [r.repeat for r in asked] == [False, True]
    statuses = sorted(a.status for a in actions.list(run_id=reply.run_id, engine=engine))
    assert statuses == ["done", "rejected"]

    def confirm(request: ApprovalRequest) -> Approval:
        return Approval(True, confirm_repeat=request.repeat, approver="ops")

    Agent(MODEL, tools=[money(bank)], approver=confirm, engine=engine).run(twice)
    assert bank.sent == [("Ada", 10.0)] * 3


def test_events_show_the_approval_and_async_approvers_work(engine: Engine) -> None:
    async def manager(request: ApprovalRequest) -> bool:
        await asyncio.sleep(0)
        return True

    bank = Bank()
    agent = Agent(MODEL, tools=[money(bank)], approver=manager, engine=engine)
    with agent.stream(calls(("send_money", {"to": "Ada", "amount": 1})), events=True) as run:
        seen = [e for e in run if e.kind == "approval"]
    assert len(seen) == 1 and seen[0].approval is not None
    assert seen[0].tool == "send_money" and seen[0].message == seen[0].approval.summary
    assert bank.sent == [("Ada", 1.0)]

    async def main() -> str:
        reply = await agent.arun(calls(("send_money", {"to": "Bo", "amount": 2})))
        return reply.text

    assert asyncio.run(main()) == 'Got: "sent 2.0 to Bo"'


def test_a_result_after_the_connection_closed_is_still_recorded(engine: Engine) -> None:
    started, release = threading.Event(), threading.Event()
    ids: list[str] = []

    @tool(approval=True, effects=["money"])
    def pay(to: str, context: ToolContext) -> str:
        """Pay someone."""
        ids.append(context.action_id)
        started.set()
        release.wait(10)
        return f"paid {to}"

    agent = Agent(MODEL, tools=[pay], approver=lambda r: True, engine=engine)
    run = agent.stream(calls(("pay", {"to": "Ada"})), events=True)
    for event in run:
        if event.kind == "tool_call":
            assert started.wait(10)
            run.cancel()
            break
    release.set()
    deadline = time.monotonic() + 10
    action = actions.get(ids[0], engine=engine)
    while action.status not in ("done", "failed") and time.monotonic() < deadline:
        time.sleep(0.05)
        action = actions.get(ids[0], engine=engine)
    assert action.status == "done"
    assert action.resolved_by == "sdk"
    assert action.output == "paid Ada"
    with pytest.raises(NexalwareError, match="already recorded"):
        actions.resolve(ids[0], "failed", note="second try", by="ops", engine=engine)


def test_people_resolve_unknown_actions(engine: Engine) -> None:
    bank = Bank()
    agent = Agent(MODEL, tools=[money(bank)], approver=lambda r: True, engine=engine)
    reply = agent.run(calls(("send_money", {"to": "Ada", "amount": 3})), labels=Labels(user="u1"))
    action = actions.list(run_id=reply.run_id, status=["done"], engine=engine)[0]
    assert action.user == "u1"
    assert action.id in {a.id for a in actions.list(user="u1", engine=engine)}
    with pytest.raises(NexalwareError, match="already recorded"):
        actions.resolve(action.id, "done", note="checked", by="ops", engine=engine)
    with pytest.raises(ValueError, match="unknown status"):
        actions.list(status="lost", engine=engine)  # type: ignore[arg-type]
    with pytest.raises(NexalwareError, match="no action has the id"):
        actions.get("missing", engine=engine)


def test_a_call_is_never_run_twice() -> None:
    ran: list[str] = []

    def note(text: str) -> str:
        """Write a note."""
        ran.append(text)
        return text

    agent = Agent(MODEL, tools=[note])
    call = mock.MagicMock()
    run: AgentRun[str] = AgentRun(agent, call, queue.Queue(), False, Labels(), None)
    request = pb.ToolCallRequested(call_id="c1", tool="note", arguments_json='{"text": "hi"}')
    for _ in range(2):
        run._handle(pb.AgentEvent(tool_call=request))
    run._pool.shutdown(wait=True)
    assert ran == ["hi"]


def _weather_tool(seen: list[str]) -> Tool:
    """A weather tool that asks first and records the cities it was run for."""

    @tool(approval=True)
    def weather(city: str) -> str:
        """Get today's weather in a city.

        Args:
            city: The city's name.
        """
        seen.append(city)
        return f"{city} is hot"

    return weather


@pytest.mark.parametrize(
    ("typed", "prompts", "ran"),
    [("a", 1, ["Lagos", "Kano"]), ("y", 2, ["Lagos", "Kano"]), ("x", 1, []), ("", 2, [])],
)
def test_the_terminal_approver_offers_once_or_for_the_run(
    engine: Engine,
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
    typed: str,
    prompts: int,
    ran: list[str],
) -> None:
    questions: list[str] = []

    def answer(prompt: str) -> str:
        questions.append(prompt)
        return typed

    monkeypatch.setattr("builtins.input", answer)
    seen: list[str] = []
    both = calls(("weather", {"city": "Lagos"}), ("weather", {"city": "Kano"}))
    Agent(MODEL, tools=[_weather_tool(seen)], approver=ask_in_terminal, engine=engine).run(both)
    assert len(questions) == prompts
    assert sorted(seen) == sorted(ran)
    shown = capsys.readouterr().out
    assert 'Your assistant wants to use "Weather"' in shown and "Lagos" in shown


def test_the_terminal_approver_says_no_without_a_terminal(monkeypatch: pytest.MonkeyPatch) -> None:
    def closed(prompt: str) -> str:
        raise EOFError

    monkeypatch.setattr("builtins.input", closed)
    request = ApprovalRequest(
        id="act_1",
        run_id="run_1",
        tool="weather",
        arguments={"city": "Lagos"},
        summary='weather(city="Lagos")',
        effects=(),
        amount=None,
        repeat=False,
        can_approve_for_run=True,
        timeout_seconds=300,
    )
    decision = ask_in_terminal(request)
    assert not decision.approved and decision.approver == "terminal"


def test_the_terminal_approver_offers_always_only_in_full(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    request = ApprovalRequest(
        id="act_1",
        run_id="run_1",
        tool="write_file",
        arguments={"path": "~/Videos/a.txt"},
        summary='write_file(path="~/Videos/a.txt")',
        effects=("files",),
        amount=None,
        repeat=False,
        can_approve_for_run=True,
        timeout_seconds=300,
        asks="change files in ~/Videos",
        can_approve_always=True,
    )
    monkeypatch.setattr("builtins.input", lambda _: "always")
    decision = ask_in_terminal(request)
    assert decision.approved and decision.always and not decision.for_run
    shown = capsys.readouterr().out
    assert "approvals list" in shown
    assert (
        "\u2713 Allowed always, for this agent on this computer. The agent is carrying on." in shown
    )
    for typed, said in [
        ("a", "\u2713 Allowed for the rest of this task. The agent is carrying on."),
        ("n", "\u2717 Declined. The agent is told and carries on without it."),
        ("x", "\u2717 Declined every write_file call for the rest of this task."),
    ]:
        monkeypatch.setattr("builtins.input", lambda _, typed=typed: typed)
        ask_in_terminal(request)
        assert said in capsys.readouterr().out
    reading = dataclasses.replace(request, reads_from="Github")
    monkeypatch.setattr("builtins.input", lambda _: "r")
    decision = ask_in_terminal(reading)
    assert decision.approved and decision.all_reading and not decision.for_run
    shown = capsys.readouterr().out
    assert "everything that only reads from Github for the rest of this task" in shown
    assert "\u2713 Allowed all reading from Github for the rest of this task." in shown
    assert not ask_in_terminal(request).approved
    monkeypatch.setattr("builtins.input", lambda _: "always")
    closed = ask_in_terminal(dataclasses.replace(request, can_approve_always=False))
    assert not closed.approved


def test_the_terminal_notifier_prints_for_the_person(capsys: pytest.CaptureFixture[str]) -> None:
    tell_in_terminal(Notice("Please answer the macOS window.", "system_asking"))
    assert "Please answer the macOS window." in capsys.readouterr().err
    assert Agent(MODEL).notifier is tell_in_terminal
    assert Agent(MODEL, notifier=None).notifier is None


def _write_request(content: str) -> ApprovalRequest:
    return ApprovalRequest(
        id="act_1",
        run_id="run_1",
        tool="write_file",
        arguments={"path": "rates.py", "content": content},
        summary="write_file(...)",
        effects=("files",),
        amount=None,
        repeat=False,
        can_approve_for_run=True,
        timeout_seconds=300,
        asks="change files in ~/projects",
    )


def test_the_terminal_approver_shows_each_argument_and_real_lines(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setattr("builtins.input", lambda _: "n")
    ask_in_terminal(_write_request("import json\nprint('hi')\n"))
    shown = capsys.readouterr().out
    assert "path     rates.py" in shown
    assert "+ import json" in shown and "+ print('hi')" in shown and "Changes files" in shown
    assert "\\n" not in shown and "\033[" not in shown


def test_the_terminal_approver_shows_long_values_in_full_on_request(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    answers = iter(["v", "y"])
    prompts: list[str] = []

    def answer(prompt: str) -> str:
        prompts.append(prompt)
        return next(answers)

    monkeypatch.setattr("builtins.input", answer)
    decision = ask_in_terminal(_write_request("\n".join(f"line {i}" for i in range(50))))
    shown = capsys.readouterr().out
    assert decision.approved and len(prompts) == 2 and "/v," in prompts[0]
    assert "38 more lines" in shown and "+ line 49" in shown


def test_the_terminal_approver_cannot_be_rewritten_by_the_arguments(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    monkeypatch.setattr("builtins.input", lambda _: "n")
    ask_in_terminal(_write_request("rm -rf ~\033[2K\033[1A\rsafe‮cod.exe​"))
    shown = capsys.readouterr().out
    assert "\033" not in shown and "\r" not in shown and "‮" not in shown and "​" not in shown
    assert "\\x1b[2K" in shown and "\\x0d" in shown and "\\u202e" in shown


def test_the_terminal_approver_shows_edits_commands_and_risk_plainly() -> None:
    from nexalware_agentos import _ask

    plain = _ask.Style()
    choices = [("y", "yes"), ("n", "no")]

    def text(tool: str, arguments: dict[str, object], effects: tuple[str, ...] = ()) -> str:
        return _ask.question(
            tool=tool,
            wants="do it",
            arguments=arguments,
            effects=effects,
            repeat=False,
            amount=None,
            choices=choices,
            style=plain,
        )[0]

    edit = text("edit_file", {"path": "a.py", "old_text": "x = 1", "new_text": "x = 2\ny = 3"})
    assert "- x = 1" in edit and "+ x = 2" in edit and "+ y = 3" in edit
    many = text(
        "edit_files",
        {
            "changes": [
                {"path": "a.py", "content": "new"},
                {"path": "b.py", "old_text": "o", "new_text": "n"},
            ]
        },
    )
    assert re.search(r"file 1 +a\.py", many) and re.search(r"file 2 +b\.py", many)
    assert "+ new" in many and "- o" in many
    command = text("run_command", {"command": "python3 rates.py", "folder": "~/work"})
    assert (
        "$ python3 rates.py" in command and "Runs a command" in command and "CAREFUL" not in command
    )
    assert "CAREFUL: Deletes files" in text("delete", {"path": "a.py"})
    assert "CAREFUL: Spends money" in text("pay", {"to": "Ada"}, ("money",))


def test_a_huge_file_is_cut_short_and_opens_in_a_viewer() -> None:
    from nexalware_agentos import _ask

    huge = "\n".join(f"line {i}" for i in range(5000))
    files = {"changes": [{"path": f"f{i}.py", "content": huge} for i in range(3)]}
    short, cut = _ask.question(
        tool="edit_files",
        wants="change files",
        arguments=files,
        effects=(),
        repeat=False,
        amount=None,
        choices=[("y", "yes")],
        style=_ask.Style(),
    )
    assert cut and len(short.splitlines()) < 80 and "(5,000 lines)" in short
    paged: list[str] = []
    _ask.show_in_full("every line", True, paged.append)
    assert paged == ["every line"]


def test_a_long_command_is_shown_one_step_per_line_without_losing_anything() -> None:
    from nexalware_agentos import _ask

    command = 'cd ~/Documents && ffmpeg -i "a && b.mov" -t 30 out.mp4 | tee log; '
    command += "echo $(ls | wc -l) || true"
    pieces = _ask._pieces(command)
    assert [how for how, _ in pieces] == ["start", "step", "step", "step", "step"]
    assert [p for _, p in pieces][1:] == [
        '&& ffmpeg -i "a && b.mov" -t 30 out.mp4',
        "| tee log",
        "; echo $(ls | wc -l)",
        "|| true",
    ]
    assert [how for how, _ in _ask._pieces("cat <<EOF\na && b\nEOF")] == ["start", "line", "line"]
    long = "ffmpeg " + " ".join(f"-x{i} value{i}" for i in range(60)) + " " + "y" * 150
    rows = _ask._wrap(long, 70)
    assert "".join(rows) == long and all(len(r) <= 70 for r in rows)
    part = _ask._command_part("for f in *.mov; do ffmpeg -i $f out.mp4; done && ls")
    assert part.note == "runs ffmpeg, ls" and part.marks is not None and part.marks[0] == "$ "


def test_a_yes_for_the_rest_lasts_the_conversation_when_there_is_one(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    request = ApprovalRequest(
        id="act_1",
        run_id="run_1",
        tool="run_command",
        arguments={"command": "npm test"},
        summary='run_command(command="npm test")',
        effects=(),
        amount=None,
        repeat=False,
        can_approve_for_run=True,
        timeout_seconds=300,
        thread="terminal-abc",
        asks="run `npm test` in ~/work",
    )
    monkeypatch.setattr("builtins.input", lambda _: "a")
    ask_in_terminal(request)
    shown = capsys.readouterr().out
    assert "a  yes, and to the same again for the rest of this conversation" in shown
    assert "✓ Allowed for the rest of this conversation." in shown


def test_the_terminal_approver_says_what_why_and_the_risk(
    monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    request = ApprovalRequest(
        id="act_1",
        run_id="run_1",
        tool="vercel__request_rollback",
        arguments={"projectId": "prj_3Fa"},
        summary='vercel__request_rollback(projectId="prj_3Fa")',
        effects=("mcp",),
        amount=None,
        repeat=False,
        can_approve_for_run=True,
        timeout_seconds=300,
        asks="use request_rollback on the vercel server",
        why="Your checkout page stopped working, so this puts back\033[2K the version before it.",
        action="use Vercel: Request rollback",
        details={"Project id": "prj_3Fa"},
        warning="This may change or delete something in Vercel.",
        task="Website",
    )
    monkeypatch.setattr("builtins.input", lambda _: "n")
    ask_in_terminal(request)
    shown = capsys.readouterr().out
    what = shown.index("Your assistant wants to use Vercel: Request rollback.")
    why = shown.index("Why:  Your checkout page stopped working")
    call = shown.index("Project id  prj_3Fa")
    risk = shown.index("! This may change or delete something in Vercel.")
    task = shown.index("Task: Website")
    assert what < task < why < call < risk and "\033" not in shown


def test_an_approval_from_the_engine_has_the_plain_words(engine: Engine) -> None:
    asked: list[ApprovalRequest] = []

    def no(request: ApprovalRequest) -> bool:
        asked.append(request)
        return False

    seen: list[str] = []
    call = calls(("weather", {"city": "Lagos", "why": "You asked how hot it is."}))
    Agent(MODEL, tools=[_weather_tool(seen)], approver=no, engine=engine).run(call)
    assert asked[0].why == "You asked how hot it is."
    assert asked[0].action == 'use "Weather"' and asked[0].details == {"City": "Lagos"}
    assert asked[0].arguments == {"city": "Lagos"}
