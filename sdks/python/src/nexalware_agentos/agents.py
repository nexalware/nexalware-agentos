"""Agents: a model that calls your Python functions as tools until it can answer."""

from __future__ import annotations

import asyncio
import dataclasses
import enum
import inspect
import json
import logging
import os
import queue
import re
import shutil
import sys
import threading
import warnings
from collections.abc import AsyncIterator, Awaitable, Callable, Iterator, Mapping, Sequence
from concurrent.futures import Future, ThreadPoolExecutor
from dataclasses import dataclass, field
from pathlib import Path
from types import TracebackType
from typing import Any, Generic, Literal, TypeVar, get_type_hints, overload

from nexalware_agentos import _ask
from nexalware_agentos import actions as _actions
from nexalware_agentos._engine import Engine, StreamCall, default_engine, events
from nexalware_agentos._proto import engine_pb2 as pb
from nexalware_agentos._schema import ToolDefinitionError, convert, describe, parameters
from nexalware_agentos.driver import Driver
from nexalware_agentos.mcp import (
    MCP,
    SignInAsker,
    SignInRequest,
    _about,
    _sign_in_request,
    open_in_browser,
)
from nexalware_agentos.models import ImageInput, Labels, Message, Usage, _labels, _message, _usage
from nexalware_agentos.toolbox import BuiltinTool

__all__ = [
    "Agent",
    "AgentAdvice",
    "AgentEvent",
    "AgentReply",
    "AgentRun",
    "AgentTool",
    "Approval",
    "ApprovalRequest",
    "AsyncAgentRun",
    "Effect",
    "FindTools",
    "Tool",
    "ToolContext",
    "ToolDefinitionError",
    "tool",
]

T = TypeVar("T")
Effect = Literal["files", "network", "screen", "commands", "money", "messages"]
_EFFECT_VALUE: dict[str, pb.Effect] = {name: value for value, name in _actions.EFFECTS.items()}
FindTools = Literal["always", "when_there_are_many", "never"]
_FIND_TOOLS: dict[str, pb.FindTools] = {
    "always": pb.FIND_TOOLS_ALWAYS,
    "when_there_are_many": pb.FIND_TOOLS_WHEN_THERE_ARE_MANY,
    "never": pb.FIND_TOOLS_NEVER,
}
_MAX_CONNECTABLE = 500
_MAX_APPROVALS = 10
_DEFAULT_APPROVAL_TIMEOUT = 300
_MAX_APPROVAL_TIMEOUT = 3600
_LATE_NOTE = (
    "the run's connection closed before the result arrived; the SDK reported the tool's result"
)
_NEVER_STARTED = "the tool never started: the run ended first"
_log = logging.getLogger("nexalware_agentos")
_MAX_CREW_AGENTS = 16
CONVERSATION_STEPS = 1000
CONVERSATION_SECONDS = 2 * 60 * 60
_MAX_DEPTH = 3
_NAME = re.compile(r"^[A-Za-z0-9_-]{1,64}$")
_TOOL_WORKERS = 8
_MAX_ERROR = 2000
_MAX_TEXT = 256
_PROGRESS = {
    pb.PROGRESS_KIND_TOOL_STARTED: "tool_started",
    pb.PROGRESS_KIND_TOOL_FINISHED: "tool_finished",
    pb.PROGRESS_KIND_CREW_AGENT_STARTED: "crew_agent_started",
    pb.PROGRESS_KIND_CREW_AGENT_FINISHED: "crew_agent_finished",
    pb.PROGRESS_KIND_CREW_AGENT_FAILED: "crew_agent_failed",
    pb.PROGRESS_KIND_CREW_AGENT_CANCELLED: "crew_agent_cancelled",
    pb.PROGRESS_KIND_MESSAGE_RECEIVED: "message_received",
    pb.PROGRESS_KIND_MESSAGE_REFUSED: "message_refused",
    pb.PROGRESS_KIND_SYSTEM_ASKING: "system_asking",
    pb.PROGRESS_KIND_FILE_CHANGED: "file_changed",
    pb.PROGRESS_KIND_COMMAND_RAN: "command_ran",
    pb.PROGRESS_KIND_WAITING: "waiting",
    pb.PROGRESS_KIND_SERVICE_UNAVAILABLE: "service_unavailable",
    pb.PROGRESS_KIND_WORKING_IN_PARTS: "working_in_parts",
    pb.PROGRESS_KIND_LOOKING_FOR_TOOLS: "looking_for_tools",
    pb.PROGRESS_KIND_SERVICE_CAN_BE_CONNECTED: "service_can_be_connected",
}
_NOTICES = (
    pb.PROGRESS_KIND_SYSTEM_ASKING,
    pb.PROGRESS_KIND_FILE_CHANGED,
    pb.PROGRESS_KIND_COMMAND_RAN,
    pb.PROGRESS_KIND_WAITING,
    pb.PROGRESS_KIND_WORKING_IN_PARTS,
)


class AgentAdvice(UserWarning):
    """Advice for the developer about an agent, e.g. that its model cannot lead crew agents.

    It also warns when an agent that runs commands uses a model that has not passed the
    commands test of ``nexalware agentos models check``.

    It is shown once per agent and never reaches the people using your app. Hide it with
    ``warnings.filterwarnings("ignore", category=AgentAdvice)``, or follow the advice.
    """


@dataclass(frozen=True, slots=True)
class ToolContext:
    """What a tool may want to know about the call; add a parameter of this type to receive it.

    Attributes:
        run_id: The agent run that asked.
        call_id: This call.
        idempotency_key: The same if this call is ever repeated, so a tool can skip work it did.
        user: The end user from the run's labels.
        thread: The conversation from the run's labels.
        action_id: For a sensitive tool, its record in the action log; see
            :mod:`nexalware_agentos.actions`.
    """

    run_id: str
    call_id: str
    idempotency_key: str
    user: str = ""
    thread: str = ""
    action_id: str = ""


@dataclass(frozen=True, slots=True)
class Tool:
    """A function the agent may call, with its description and argument schema.

    Attributes:
        name: The name the model sees.
        description: What it does, for the model.
        parameters: JSON Schema of its arguments.
        parallel: False if it must not run twice at the same time.
        approval: The approver is asked before every call.
        effects: What it can touch; a tool with effects or approval is sensitive: each call is
            written to the action log and calls run one at a time.
        amount: The argument holding the amount it moves, for the limits.
        max_amount: The most one call may move.
        max_total: The most all its calls may move in one run.
    """

    name: str
    description: str
    parameters: dict[str, Any]
    function: Callable[..., Any]
    context_parameter: str | None = None
    parallel: bool = True
    approval: bool = False
    effects: tuple[Effect, ...] = ()
    amount: str | None = None
    max_amount: float | None = None
    max_total: float | None = None
    lock: threading.Lock = dataclasses.field(default_factory=threading.Lock, repr=False)


@overload
def tool(
    function: Callable[..., Any],
    *,
    name: str | None = None,
    description: str | None = None,
    parallel: bool = True,
    approval: bool = False,
    effects: Sequence[Effect] = (),
    amount: str | None = None,
    max_amount: float | None = None,
    max_total: float | None = None,
) -> Tool: ...


@overload
def tool(
    function: None = None,
    *,
    name: str | None = None,
    description: str | None = None,
    parallel: bool = True,
    approval: bool = False,
    effects: Sequence[Effect] = (),
    amount: str | None = None,
    max_amount: float | None = None,
    max_total: float | None = None,
) -> Callable[[Callable[..., Any]], Tool]: ...


def tool(
    function: Callable[..., Any] | None = None,
    *,
    name: str | None = None,
    description: str | None = None,
    parallel: bool = True,
    approval: bool = False,
    effects: Sequence[Effect] = (),
    amount: str | None = None,
    max_amount: float | None = None,
    max_total: float | None = None,
) -> Tool | Callable[[Callable[..., Any]], Tool]:
    """Make a tool from a function; its type hints and docstring describe it to the model.

    Plain functions in ``Agent(tools=[...])`` become tools automatically. Use this as
    ``@tool`` or ``@tool(...)`` to rename one, describe it differently, stop it running twice at
    the same time, or mark it sensitive::

        @tool(approval=True, effects=["money"], amount="amount", max_amount=500)
        def send_money(to: str, amount: float) -> str:
            '''Send money to a saved payee.'''

    Args:
        function: A function or ``async`` function. Its docstring's first paragraph is the
            description and its ``Args:`` section describes each argument.
        name: The name the model sees; the function's name by default.
        description: Replaces the docstring's description.
        parallel: False if calls must wait for each other.
        approval: Ask the agent's approver before every call.
        effects: What it can touch: ``files``, ``network``, ``screen``, ``commands``, ``money``
            or ``messages``. A ``money`` tool must ask for approval.
        amount: The required number argument holding the amount, e.g. ``"amount"``.
        max_amount: The most one call may move; the engine refuses more before asking anyone.
        max_total: The most all calls of this tool may move in one run.

    Raises:
        ToolDefinitionError: The function cannot be a tool, with what to change.
    """
    if function is None:

        def make(f: Callable[..., Any]) -> Tool:
            return tool(
                f,
                name=name,
                description=description,
                parallel=parallel,
                approval=approval,
                effects=effects,
                amount=amount,
                max_amount=max_amount,
                max_total=max_total,
            )

        return make
    tool_name: str = name or str(getattr(function, "__name__", ""))
    if not _NAME.match(tool_name):
        raise ToolDefinitionError(
            f"tool name {tool_name!r} must be 1-64 letters, digits, - or _; pass name=..."
        )
    summary, _ = describe(function)
    text = description or summary
    if not text:
        raise ToolDefinitionError(
            f"tool {tool_name!r} needs a description: add a docstring saying what it does"
        )
    schema, context = parameters(function, ToolContext)
    kinds = _check_sensitive(tool_name, schema, approval, effects, amount, max_amount, max_total)
    return Tool(
        tool_name,
        text,
        schema,
        function,
        context,
        parallel,
        approval,
        kinds,
        amount,
        max_amount,
        max_total,
    )


def _check_sensitive(
    name: str,
    schema: dict[str, Any],
    approval: bool,
    effects: Sequence[Effect],
    amount: str | None,
    max_amount: float | None,
    max_total: float | None,
) -> tuple[Effect, ...]:
    """Check a tool's approval, effects and limits as the engine will, and say what to change."""
    if isinstance(effects, str):
        raise ToolDefinitionError(f"tool {name!r}: effects is a list, e.g. effects=[{effects!r}]")
    kinds: list[Effect] = []
    for effect in effects:
        if effect not in _EFFECT_VALUE:
            raise ToolDefinitionError(
                f"tool {name!r}: unknown effect {effect!r}; use one of {sorted(_EFFECT_VALUE)}"
            )
        if effect not in kinds:
            kinds.append(effect)
    if "money" in kinds and not approval:
        raise ToolDefinitionError(
            f"tool {name!r} moves money, so it must ask first: add approval=True"
        )
    if (max_amount is not None or max_total is not None) and amount is None:
        raise ToolDefinitionError(
            f"tool {name!r}: max_amount and max_total need amount=..., "
            "the argument holding the amount"
        )
    if amount is None:
        return tuple(kinds)
    if not approval and not kinds:
        raise ToolDefinitionError(
            f"tool {name!r}: amount limits are for sensitive tools; add approval=True or effects"
        )
    prop = schema.get("properties", {}).get(amount, {})
    if prop.get("type") not in ("number", "integer") or amount not in schema.get("required", []):
        raise ToolDefinitionError(
            f"tool {name!r}: amount={amount!r} must name a required argument of type float or int"
        )
    for limit in (max_amount, max_total):
        if limit is not None and limit <= 0:
            raise ToolDefinitionError(f"tool {name!r}: max_amount and max_total must be positive")
    return tuple(kinds)


@dataclass(frozen=True, slots=True)
class ApprovalRequest:
    """A tool call waiting for the approver's answer.

    Show the person ``Your assistant wants to {action}``, then ``why``, ``details`` and
    ``warning``. ``why`` is the model's own reason and may be wrong, so never show it alone; the
    engine builds the rest from the exact call, never from the model's words.

    Attributes:
        id: The approval's id; also the action's id in the action log.
        run_id: The run that asked: the agent's or a crew agent's.
        tool: The tool to be called.
        arguments: The exact arguments that will run if approved.
        summary: The call in plain words, e.g. ``send_money(to="Ada", amount=120)``.
        effects: What the call can touch, e.g. ``("money",)``.
        amount: The value of the tool's amount argument, when it has one.
        repeat: The same call already ran in this run; approving needs ``confirm_repeat=True``.
        can_approve_for_run: ``for_run=True`` is allowed; never for money tools or repeats.
        can_approve_always: ``always=True`` is allowed: only for changing or deleting files in a
            folder, the internet for commands, or one program's commands.
        timeout_seconds: With no answer by then, the call is rejected.
        user: The end user from the run's labels.
        thread: The conversation from the run's labels.
        agent: The agent whose tool it is: this one, or one it uses as a tool.
        asks: What the person is asked to allow, in plain words, e.g. "change files in
            ~/Videos"; empty for a tool that always asks.
        why: The model's reason, in one plain sentence; empty when it gave none.
        action: What will run, e.g. "use Vercel: Request rollback".
        details: The arguments with readable names; long values are cut here, whole in
            ``arguments``.
        warning: What to be careful about; empty for nothing.
        task: The plan's task it belongs to, in a few words; empty for the agent itself.
        reads_from: The service, e.g. "Github", when it says this tool only reads;
            ``all_reading=True`` is then allowed. Empty otherwise.
    """

    id: str
    run_id: str
    tool: str
    arguments: dict[str, Any]
    summary: str
    effects: tuple[str, ...]
    amount: float | None
    repeat: bool
    can_approve_for_run: bool
    timeout_seconds: float
    user: str = ""
    thread: str = ""
    agent: str = ""
    asks: str = ""
    can_approve_always: bool = False
    why: str = ""
    action: str = ""
    details: dict[str, str] = field(default_factory=dict)
    warning: str = ""
    task: str = ""
    reads_from: str = ""


@dataclass(frozen=True, slots=True)
class Approval:
    """The approver's answer; an approver may also return just ``True`` or ``False``.

    Attributes:
        approved: Run the call.
        reason: Why, told to the model when rejected and kept in the action log.
        for_run: Also approve this tool for the rest of the run, where the request allows it; when
            the run has a thread, for the rest of that conversation.
        approver: Who decided, kept in the action log; the approver function's name by default.
        confirm_repeat: Approve a call that repeats one already done in this run.
        always: Approve, and allow what ``asks`` names for this agent in every later task on
            this computer, where the request allows it. The person sees and removes these with
            ``nexalware agentos approvals list`` and ``forget``.
        all_reading: Approve, and for as long as ``for_run`` would, also approve every tool that the
            service in ``reads_from`` says only reads.
    """

    approved: bool
    reason: str = ""
    for_run: bool = False
    approver: str = ""
    confirm_repeat: bool = False
    always: bool = False
    all_reading: bool = False


Approver = Callable[[ApprovalRequest], "bool | Approval | Awaitable[bool | Approval]"]


@dataclass(frozen=True, slots=True)
class Notice:
    """Something the person should know while the agent works.

    Show ``message`` wherever the person is: the terminal, a web page, a chat app or a phone.

    Attributes:
        message: Plain words for the person, e.g. "macOS may be asking whether to let Terminal
            control Safari. If a macOS window is open, please answer it; the agent is waiting."
        kind: What it is about: ``system_asking`` when the operating system is asking the person
            something in its own window and the agent waits for the answer; ``file_changed``
            when a built-in tool made, changed, moved or deleted a file or folder (``message``
            says which, e.g. "Edited ~/app/main.py"); ``command_ran`` when it started a command
            (``message`` is the command); ``waiting`` when the AI service is busy
            and the agent waits (``message`` says why and for how long).
        run_id: The run it is about: the agent's or a crew agent's.
        tool: The tool that was running.
        path: ``file_changed``: the file or folder, from the folder the agent started in when it
            is inside it, else with the home folder as ``~``.
        diff: ``file_changed``: the lines removed (``-``) and added (``+``), numbered, with a
            little context; empty for folders, moves and deletes.
        added: ``file_changed``: lines added.
        removed: ``file_changed``: lines removed.
    """

    message: str
    kind: str
    run_id: str = ""
    tool: str = ""
    path: str = ""
    diff: str = ""
    added: int = 0
    removed: int = 0


Notifier = Callable[[Notice], "Awaitable[None] | None"]


def tell_in_terminal(notice: Notice) -> None:
    """Show a notice to the person at the terminal: the notifier every agent has by default.

    Args:
        notice: What the person should know.

    Example:
        >>> agent = Agent(tools=[toolbox.computer], notifier=tell_in_terminal)
    """
    color = sys.stderr.isatty() and not os.environ.get("NO_COLOR")

    def paint(text: str, code: str) -> str:
        return f"\033[{code}m{text}\033[0m" if color else text

    if notice.kind == "command_ran":
        width = max(shutil.get_terminal_size((100, 24)).columns - 8, 20)
        first, more = _ask.first_line(notice.message, width)
        text = f"{paint('●', '36')} Ran {paint(first, '1')}"
        if more:
            text += " " + paint(_ask.more_lines(more), "2")
    elif notice.kind == "file_changed":
        counts = f" (+{notice.added} -{notice.removed})" if notice.added or notice.removed else ""
        text = f"{paint('●', '32')} {notice.message}{paint(counts, '2')}"
        for line in notice.diff.splitlines():
            mark = line[5:6]
            code = {"+": "32", "-": "31"}.get(mark, "2")
            text += "\n  " + paint(line, code)
    else:
        text = f"\n{notice.message}"
    with _terminal_lock:
        print(text, file=sys.stderr, flush=True)


_terminal_lock = threading.Lock()


def ask_in_terminal(request: ApprovalRequest) -> Approval:
    """Ask the person at the terminal whether a tool may run: an approver ready to use.

    It says what the agent wants to do and why, warns about risks, shows the exact call, and
    offers yes once, yes for the rest of the task (of the conversation, when it has a thread),
    yes always (typed in full, as it lasts beyond this task), no, and no for the rest of the
    task. Pressing Enter, or having no terminal, is no. Questions from crew agents working at
    the same time are asked one after another. After the answer, one line says what it allowed
    and that the agent carries on.

    Args:
        request: The call waiting for a decision.

    Returns:
        The person's answer, recorded in the action log as ``terminal``.

    Example:
        >>> agent = Agent(tools=[send_email], approver=ask_in_terminal)
    """
    choices = [("y", "yes, this once")]
    if request.can_approve_for_run:
        same = "the same again" if request.asks else f"every {request.tool} call"
        choices.append(("a", f"yes, and to {same} for the rest of this {_lasts(request)}"))
    if request.reads_from:
        reading = f"yes, and to everything that only reads from {request.reads_from}"
        choices.append(("r", f"{reading} for the rest of this {_lasts(request)}"))
    if request.can_approve_always:
        choices.append(
            (
                "always",
                "yes, and always for this agent on this computer"
                " (see: nexalware agentos approvals list)",
            )
        )
    choices += [("n", "no"), ("x", f"no, and to every {request.tool} call in this task")]
    style = _ask.Style(sys.stdout)
    interactive = style.on or (hasattr(sys.stdout, "isatty") and sys.stdout.isatty())

    def build(style: _ask.Style, full: bool) -> tuple[str, bool]:
        """Lay out the question, with long values cut short or in full."""
        return _ask.question(
            tool=request.tool,
            wants=request.action or request.asks or f"use {request.tool}",
            why=request.why,
            warning=request.warning,
            task=request.task,
            readable=bool(request.details),
            arguments=request.arguments,
            effects=request.effects,
            repeat=request.repeat,
            amount=request.amount,
            choices=choices,
            style=style,
            full=full,
        )

    text, cut = build(style, False)
    keys = "/".join(key for key, _ in choices) + ("/v" if cut else "")
    with _terminal_lock:
        print(text, flush=True)
        while True:
            try:
                answer = input(f"Your answer [{keys}, Enter = no]: ").strip().lower()
            except EOFError:
                answer = ""
            if answer != "v" or not cut:
                break
            _ask.show_in_full(build(_ask.Style(), True)[0], interactive)
            if interactive:
                print(text, flush=True)
    if answer in ("y", "yes"):
        decision = Approval(True, approver="terminal", confirm_repeat=request.repeat)
    elif answer == "a" and request.can_approve_for_run:
        decision = Approval(True, for_run=True, approver="terminal")
    elif answer == "r" and request.reads_from:
        decision = Approval(True, all_reading=True, approver="terminal")
    elif answer == "always" and request.can_approve_always:
        decision = Approval(True, always=True, approver="terminal")
    else:
        decision = Approval(
            False, for_run=answer == "x", reason="the person said no", approver="terminal"
        )
    with _terminal_lock:
        print(_said(decision, request, style), flush=True)
    return decision


def _lasts(request: ApprovalRequest) -> str:
    """How long a yes for the rest lasts: the whole conversation when the task has a thread."""
    return "conversation" if request.thread else "task"


def _said(decision: Approval, request: ApprovalRequest, style: _ask.Style) -> str:
    """Tell the person what their answer does next, so they know the agent heard it.

    Args:
        decision: The person's answer.
        request: The call it answers.
        style: Colour codes to use.

    Returns:
        One line: what was allowed or declined, and that the agent carries on.
    """
    if decision.approved:
        if decision.always:
            scope = " always, for this agent on this computer"
        elif decision.all_reading:
            scope = f" all reading from {request.reads_from} for the rest of this {_lasts(request)}"
        elif decision.for_run:
            scope = f" for the rest of this {_lasts(request)}"
        else:
            scope = ""
        return style.paint("1;32", "\u2713 Allowed") + scope + ". The agent is carrying on."
    scope = f" every {request.tool} call for the rest of this task" if decision.for_run else ""
    return (
        style.paint("1;31", "\u2717 Declined")
        + scope
        + ". The agent is told and carries on without it."
    )


@dataclass(frozen=True, slots=True)
class _Screen:
    """What the conversation screen changes for each of its runs.

    Fields:
        memory: Keep the conversation's messages in the engine's memory store.
        approver: Asks the person, with the screen's spinner out of the way.
        notifier: Tells the person, with the screen's spinner out of the way.
    """

    memory: bool
    approver: Approver | None
    notifier: Notifier | None


@dataclass(frozen=True, slots=True)
class CrewAgentSummary:
    """One crew agent the agent brought in for part of a big task.

    Attributes:
        task: The part it worked on, in a few words.
        outcome: ``completed``, ``failed`` or ``cancelled``.
        model: The model it used.
        seconds: How long it worked.
        usage: Tokens it used.
        cost_usd: Its cost in USD; None when its model has no price.
        run_id: Its own run id, as written in the engine's logs.
    """

    task: str
    outcome: Literal["completed", "failed", "cancelled"]
    model: str
    seconds: float
    usage: Usage
    cost_usd: float | None
    run_id: str


@dataclass(frozen=True, slots=True)
class AgentReply:
    """A finished agent run.

    Attributes:
        text: The final answer; it stands on its own.
        updates: What the agent said along the way, e.g. "Let me check.".
        steps: Model calls the agent made.
        tool_calls: Tool calls that ran.
        usage: Tokens used by the whole run.
        cost_usd: The run's cost in USD; None when a model used has no price.
        incomplete: A limit was reached; the text says what is missing.
        run_id: The engine's id for this run, as written in its logs.
        model: The model that started the run.
        crew_agents: Each crew agent the agent brought in, in the order it started them.
    """

    text: str
    updates: tuple[str, ...]
    steps: int
    tool_calls: int
    usage: Usage
    cost_usd: float | None
    incomplete: bool
    run_id: str
    model: str
    crew_agents: tuple[CrewAgentSummary, ...] = ()


@dataclass(frozen=True, slots=True)
class PlanTask:
    """One task of an agent's plan.

    Attributes:
        id: The task's number in the plan.
        label: The task in a few words, for the person.
        task: The task as the agent wrote it.
        after: The ids of the tasks it waits for.
        status: ``waiting``, ``working``, ``done``, ``failed``, ``needs_decision`` (someone must
            say whether it may start) or ``skipped``. Only the engine sets it.
        result: What it found or did, once done; shortened when long.
        why: Why it failed, was skipped or needs a decision.
    """

    id: int
    label: str
    task: str
    after: tuple[int, ...]
    status: str
    result: str = ""
    why: str = ""


@dataclass(frozen=True, slots=True)
class Plan:
    """An agent's plan for a request with several tasks, whole, as it stands now.

    Attributes:
        tasks: Every task, in the agent's order.
        paused: Why nothing new starts until the person answers; empty while the plan runs.
    """

    tasks: tuple[PlanTask, ...]
    paused: str = ""


@dataclass(frozen=True, slots=True)
class AgentEvent:
    """One event of a run, from ``stream(..., events=True)``.

    Attributes:
        kind: ``started``, ``text``, ``progress``, ``tool_call``, ``approval``, ``sign_in``,
            ``plan`` (the agent's plan changed; show it as a checklist) or ``done``.
        text: The agent's words, for ``text``.
        progress: What happened, for ``progress``: ``tool_started``, ``tool_finished``,
            ``message_received``, ``message_refused``, ``system_asking`` (the operating system
            may be asking the person something in its own window; show ``message``),
            ``file_changed``, ``command_ran``, ``working_in_parts`` (a result is too big for the
            app's AI plan at once, so the agent reads it in parts; show ``message``),
            ``service_unavailable`` (a service the agent
            needed could not be used; show ``message``), ``waiting`` (the AI service is busy
            and the agent waits; show ``message``), ``looking_for_tools`` (the agent searches for
            a tool it needs; show ``message``), ``service_can_be_connected`` (the task needs a
            service the person has not connected; show ``message`` and a button to connect
            ``service``) or a ``crew_agent_...`` kind.
        message: Plain words fit for the end user, for ``progress``.
        task: A crew agent's part in a few words, e.g. ``"Nigeria"``, for crew agent progress.
        run_id: The run it is about, for ``progress``: the agent's or a crew agent's.
        tool: The tool's name, for ``tool_call`` and tool progress.
        service: The service it is about, for ``looking_for_tools`` (empty when all are searched)
            and ``service_can_be_connected``.
        agent: The agent that asked, for ``tool_call`` and ``approval``.
        arguments: The tool's arguments, for ``tool_call`` and ``approval``.
        approval: What the approver is being asked, for ``approval``.
        sign_in: The server and link a person is asked to sign in with, for ``sign_in``.
        reply: The finished run, for ``done``.
        plan: The whole plan as it stands now, for ``plan``.
    """

    kind: Literal["started", "text", "progress", "tool_call", "approval", "sign_in", "plan", "done"]
    text: str = ""
    progress: str = ""
    message: str = ""
    task: str = ""
    run_id: str = ""
    tool: str = ""
    agent: str = ""
    arguments: dict[str, Any] | None = None
    approval: ApprovalRequest | None = None
    sign_in: SignInRequest | None = None
    reply: AgentReply | None = None
    service: str = ""
    plan: Plan | None = None


@dataclass(frozen=True, slots=True)
class AgentTool:
    """Another agent used as a tool; made by :meth:`Agent.as_tool`.

    Attributes:
        name: The name the model sees.
        description: When to use it, for the model.
        agent: The agent that does the work.
    """

    name: str
    description: str
    agent: Agent


class Agent:
    """An agent: a model that calls your tools in a loop until it can answer.

    Args:
        model: A model or tier; by default ``nexalware/agent``, models that are good at
            using tools and splitting big tasks among crew agents.
        instructions: How the agent should behave, e.g. its role and tone.
        tools: Functions it may call, plain or made with :func:`tool`, other agents from
            :meth:`as_tool`, built-in tools from :mod:`nexalware_agentos.toolbox`, such as
            ``toolbox.computer``, MCP servers made with :class:`MCP`, and tool drivers made
            with :class:`Driver`.
        find_tools: How the model gets the tools of MCP servers and drivers. ``"always"``, the
            default: it starts with the ones that fit the message and finds others when it needs
            them, so hundreds of tools stay fast and cheap. ``"when_there_are_many"``: only past
            30 tools or about 15,000 tokens of them. ``"never"``: every tool at every step.
        can_be_connected: Services this person could connect but has not, each with what it is
            for, e.g. ``{"notion": "pages and notes"}``. When a task needs one, the agent says so
            and you get a ``service_can_be_connected`` event to show a button. Until then they
            cost nothing. Use the names their MCP servers will have.
        start_in_folder: The folder the agent starts in, and MCP programs run in; the folder
            your program runs in by default. It must exist.
        name: Names the agent in logs and usage records.
        crew_agents: How many crew agents the agent may run at once for big tasks, at most 16;
            0 turns them off and hides the advice about models that cannot lead them.
            ``helpers`` is its old name and still works, with a warning.
        max_steps: Model calls per message; the engine's default is 8, or 50 for an agent that
            uses the computer. In a terminal conversation (``agent.run()`` with no message) a
            task has no step limit unless you set one.
        timeout: Seconds for the whole run; the engine's default is 120, or 30 minutes for an
            agent that uses the computer. In a terminal conversation a task may work for up to
            two hours unless you set a timeout; the person can stop it with Ctrl+C.
        max_cost_usd: Stop the run before it costs more; models without a price are skipped.
        memory: Remember each conversation: the engine keeps its messages, by ``thread``, in
            the store its owner chose. Runs then need a thread.
        shorten_old_results: In a long conversation, send only the start of old tool results,
            such as web pages, so each message costs less. What people and the agent wrote is
            always sent in full, nothing is deleted, and the agent opens an old result again
            when it needs it. ``False`` sends everything every time.
        approver: Decides whether a tool with ``approval=True`` may run: a function, or
            ``async`` function, given an :class:`ApprovalRequest` and returning ``True``,
            ``False`` or an :class:`Approval`. Without one, such calls are rejected.
        approval_timeout: Seconds to wait for each answer, at most 3600; the engine's default
            is 300. Time spent waiting does not count towards ``timeout``.
        ask_to_sign_in: Shows a person the link to sign in to an MCP server on the internet, the
            first time the agent uses it for them: a function, or ``async`` function, given a
            :class:`SignInRequest`. By default it is printed and opened in the browser; pass
            your own to send it where the person is, e.g. a chat message. The run waits up to
            10 minutes for them.
        notifier: Tells the person what they should know while the agent works, such as a
            window of the operating system waiting for their answer: a function, or ``async``
            function, given a :class:`Notice`. By default :func:`tell_in_terminal`; pass your
            own to reach the person where they are, e.g. a web page or chat app, or ``None``
            to say nothing.
        stream: Show the answer live in the terminal during ``run()``; off by default.
        title: The name at the top of the conversation screen that ``run()`` opens when it is
            given no message; "Nexalware AgentOS" by default.
        engine: A specific engine; the local one by default.

    Raises:
        ToolDefinitionError: A tool cannot be used, with what to change.
    """

    def __init__(
        self,
        model: str | None = None,
        *,
        instructions: str = "",
        tools: Sequence[Callable[..., Any] | Tool | AgentTool | BuiltinTool | MCP | Driver] = (),
        find_tools: FindTools = "always",
        can_be_connected: Mapping[str, str] | None = None,
        start_in_folder: str | os.PathLike[str] | None = None,
        name: str = "agent",
        crew_agents: int = 4,
        max_steps: int | None = None,
        timeout: float | None = None,
        max_cost_usd: float | None = None,
        memory: bool = False,
        shorten_old_results: bool = True,
        approver: Approver | None = None,
        approval_timeout: int | None = None,
        notifier: Notifier | None = tell_in_terminal,
        ask_to_sign_in: SignInAsker = open_in_browser,
        stream: bool = False,
        title: str = "Nexalware AgentOS",
        engine: Engine | None = None,
        helpers: int | None = None,
    ) -> None:
        if helpers is not None:
            warnings.warn(
                "Agent(helpers=...) is now Agent(crew_agents=...); the old name will be removed",
                DeprecationWarning,
                stacklevel=2,
            )
            crew_agents = helpers
        if not _NAME.match(name):
            raise ValueError("name must be 1-64 letters, digits, - or _")
        if not 0 <= crew_agents <= _MAX_CREW_AGENTS:
            raise ValueError(f"crew_agents must be between 0 and {_MAX_CREW_AGENTS}")
        if approval_timeout is not None and not 1 <= approval_timeout <= _MAX_APPROVAL_TIMEOUT:
            raise ValueError(
                f"approval_timeout must be between 1 and {_MAX_APPROVAL_TIMEOUT} seconds"
            )
        if find_tools not in _FIND_TOOLS:
            raise ValueError(f"find_tools must be one of {', '.join(map(repr, _FIND_TOOLS))}")
        self.find_tools = find_tools
        self.can_be_connected = _connectable(can_be_connected)
        if self.can_be_connected and find_tools == "never":
            raise ToolDefinitionError(
                'can_be_connected needs the agent to find tools; remove find_tools="never"'
            )
        self.approver = approver
        self.notifier = notifier
        self.ask_to_sign_in = ask_to_sign_in
        self.approval_timeout = approval_timeout
        self.name = name
        self.crew_agents = crew_agents
        self.memory = memory
        self.shorten_old_results = shorten_old_results
        self._advised = False
        self.model = model
        self.instructions = instructions
        self.max_steps = max_steps
        self.timeout = timeout
        self.max_cost_usd = max_cost_usd
        self.stream_to_terminal = stream
        self.title = title
        self._engine = engine
        self.tools: dict[str, Tool] = {}
        self.agents: dict[str, AgentTool] = {}
        self.builtins: dict[str, BuiltinTool] = {}
        self.mcp: dict[str, MCP] = {}
        self.drivers: dict[str, Driver] = {}
        self.start_in_folder = _folder(start_in_folder)
        self._team: dict[str, Agent] = {name: self}
        self._depth = 1
        self._warned_approver = False
        for t in tools:
            if isinstance(t, (MCP, Driver)):
                if t.name in self.mcp or t.name in self.drivers or t.name in self.tools:
                    raise ToolDefinitionError(
                        f"two tools, MCP servers or drivers are named {t.name!r};"
                        " give each its own name"
                    )
                if t.name in self.agents:
                    raise ToolDefinitionError(f"an agent is already named {t.name!r}")
                if isinstance(t, MCP):
                    self.mcp[t.name] = t
                else:
                    self.drivers[t.name] = t
                continue
            if isinstance(t, BuiltinTool):
                if t.name in self.builtins:
                    raise ToolDefinitionError(f"the built-in tool {t.name!r} is added twice")
                self.builtins[t.name] = t
                continue
            made = t if isinstance(t, (Tool, AgentTool)) else tool(t)
            taken = (self.tools, self.agents, self.mcp, self.drivers)
            if any(made.name in names for names in taken):
                raise ToolDefinitionError(
                    f"two tools are named {made.name!r}; pass name=... to one"
                )
            if isinstance(made, AgentTool):
                self._join(made)
            else:
                self.tools[made.name] = made

    def as_tool(self, description: str, *, name: str | None = None) -> AgentTool:
        """Use this agent as a tool of another agent, e.g. a researcher for a writer.

        It works on the task the other agent gives it, with its own instructions, model and
        tools, and sees nothing else of the conversation. Its time and cost count towards the
        other agent's limits, and the other agent's approver decides on its tools.

        Args:
            description: When to use it, for the other agent's model, e.g.
                ``"Finds facts on the web."``.
            name: The name the other agent's model sees; this agent's name by default.

        Raises:
            ToolDefinitionError: It cannot be used as a tool, with what to change.
        """
        if self.name == "agent":
            raise ToolDefinitionError(
                "give the agent its own name before using it as a tool, "
                "e.g. Agent(name='researcher')"
            )
        if self.memory:
            raise ToolDefinitionError(
                f"{self.name} starts fresh with only its task when used as a tool, so it cannot"
                " have memory=True"
            )
        if not description.strip():
            raise ToolDefinitionError("as_tool needs a description saying when to use the agent")
        tool_name = name or self.name
        if not _NAME.match(tool_name):
            raise ToolDefinitionError(
                f"tool name {tool_name!r} must be 1-64 letters, digits, - or _"
            )
        return AgentTool(tool_name, description, self)

    def _join(self, member: AgentTool) -> None:
        """Add an agent used as a tool and its team; names must differ, nesting is bounded."""
        child = member.agent
        if child is self:
            raise ToolDefinitionError(f"{self.name} cannot use itself as a tool")
        if child._depth + 1 > _MAX_DEPTH:
            raise ToolDefinitionError(
                f"agents used as tools can be nested at most {_MAX_DEPTH} levels deep"
            )
        for name in child._team:
            if name in self._team:
                raise ToolDefinitionError(
                    f"two agents are named {name!r}; give each agent its own name"
                )
        self._team.update(child._team)
        self._depth = max(self._depth, child._depth + 1)
        self.agents[member.name] = member

    def _asking(self) -> list[str]:
        """Name every tool of the team that asks for approval."""
        return [
            t.name if a is self else f"{a.name}.{t.name}"
            for a in self._team.values()
            for t in a.tools.values()
            if t.approval
        ]

    @overload
    def run(
        self,
        message: str | Message,
        *,
        keep_talking: Literal[False] = False,
        images: Sequence[ImageInput] = (),
        labels: Labels | None = None,
        thread: str | None = None,
        user_secrets: Mapping[str, str] | None = None,
        on_text: Callable[[str], object] | None = None,
    ) -> AgentReply: ...

    @overload
    def run(
        self,
        message: str | Message | None = None,
        *,
        keep_talking: bool = False,
        images: Sequence[ImageInput] = (),
        labels: Labels | None = None,
        thread: str | None = None,
        user_secrets: Mapping[str, str] | None = None,
        on_text: Callable[[str], object] | None = None,
    ) -> AgentReply | None: ...

    def run(
        self,
        message: str | Message | None = None,
        *,
        keep_talking: bool = False,
        images: Sequence[ImageInput] = (),
        labels: Labels | None = None,
        thread: str | None = None,
        user_secrets: Mapping[str, str] | None = None,
        on_text: Callable[[str], object] | None = None,
    ) -> AgentReply | None:
        """Run the agent on one message and wait for its answer, or talk with it in the terminal.

        Give it a message for one task: it does the task, returns the answer and ends. This is
        what programs, web and mobile backends, bots and scheduled jobs use.

        Give it no message, or ``keep_talking=True``, to talk with the agent in the terminal:
        a person types, the agent answers, and it goes on until they type ``/exit``. Each
        message is remembered for the rest of the conversation. If the agent has no approver,
        its questions are asked in the terminal with :func:`ask_in_terminal`. This needs a
        person at a terminal; elsewhere it raises an error instead of waiting for typing.

        Args:
            message: What the user asked; leave it out to start a conversation.
            keep_talking: After the answer to ``message``, keep the conversation going.
            images: Images sent with the message.
            labels: Who and what the run is for, e.g. ``Labels(user=..., thread=...)``.
            thread: The conversation's id, short for ``labels=Labels(thread=...)``; with
                ``memory=True`` the agent remembers what was said in it.
            user_secrets: The user's own keys for MCP servers, e.g.
                ``{"GITHUB_TOKEN": token}``, by the names in their ``secrets`` and ``headers``.
                They are kept only in memory, for this run.
            on_text: Called with the agent's words as they are written, e.g. to send them on.

        Returns:
            The answer; in a conversation, the last answer, or None if nothing was asked.

        Raises:
            NexalwareError: The run failed; ``code`` says why, e.g. ``limit_exceeded``. In a
                conversation, failures are shown to the person and the conversation goes on.
            RuntimeError: A conversation was asked for where no person is at a terminal.

        Example:
            >>> agent.run("Summarise today's sales")
            >>> agent.run()
        """
        if message is None or keep_talking:
            from nexalware_agentos import _chat

            return _chat.talk(
                self,
                message,
                images=images,
                labels=labels,
                thread=thread,
                user_secrets=user_secrets,
            )
        with self.stream(
            message, images=images, labels=labels, thread=thread, user_secrets=user_secrets
        ) as run:
            for text in run:
                if on_text is not None:
                    on_text(text)
                if self.stream_to_terminal:
                    sys.stdout.write(text)
                    sys.stdout.flush()
            if self.stream_to_terminal:
                sys.stdout.write("\n")
            return run.result()

    @overload
    def stream(
        self,
        message: str | Message,
        *,
        images: Sequence[ImageInput] = (),
        labels: Labels | None = None,
        thread: str | None = None,
        user_secrets: Mapping[str, str] | None = None,
        events: Literal[False] = False,
    ) -> AgentRun[str]: ...

    @overload
    def stream(
        self,
        message: str | Message,
        *,
        images: Sequence[ImageInput] = (),
        labels: Labels | None = None,
        thread: str | None = None,
        user_secrets: Mapping[str, str] | None = None,
        events: Literal[True],
    ) -> AgentRun[AgentEvent]: ...

    def stream(
        self,
        message: str | Message,
        *,
        images: Sequence[ImageInput] = (),
        labels: Labels | None = None,
        thread: str | None = None,
        user_secrets: Mapping[str, str] | None = None,
        events: bool = False,
    ) -> AgentRun[str] | AgentRun[AgentEvent]:
        """Start the agent and return the run: iterate it for the agent's words as they come.

        While it runs, ``run.send(...)`` adds another message from the user.

        Args:
            message: What the user asked.
            images: Images sent with the message.
            labels: Who and what the run is for.
            thread: The conversation's id; see :meth:`run`.
            user_secrets: The user's own keys for MCP servers; see :meth:`run`.
            events: Yield :class:`AgentEvent` objects (progress, tool calls) instead of text.
        """
        return self._start(
            message, images, _with_thread(labels, thread), events, None, user_secrets
        )

    async def arun(
        self,
        message: str | Message,
        *,
        images: Sequence[ImageInput] = (),
        labels: Labels | None = None,
        thread: str | None = None,
        user_secrets: Mapping[str, str] | None = None,
        on_text: Callable[[str], object] | None = None,
    ) -> AgentReply:
        """Like :meth:`run`, for ``async`` programs; ``async`` tools run on the caller's loop."""
        run = self.astream(
            message, images=images, labels=labels, thread=thread, user_secrets=user_secrets
        )
        async for text in run:
            if on_text is not None:
                outcome = on_text(text)
                if inspect.isawaitable(outcome):
                    await outcome
        return run.result()

    def astream(
        self,
        message: str | Message,
        *,
        images: Sequence[ImageInput] = (),
        labels: Labels | None = None,
        thread: str | None = None,
        user_secrets: Mapping[str, str] | None = None,
    ) -> AsyncAgentRun:
        """Like :meth:`stream`, for ``async`` programs: ``async for text in agent.astream(...)``."""
        loop = asyncio.get_running_loop()
        return AsyncAgentRun(
            self._start(message, images, _with_thread(labels, thread), False, loop, user_secrets),
            loop,
        )

    def _start(
        self,
        message: str | Message,
        images: Sequence[ImageInput],
        labels: Labels | None,
        want_events: bool,
        loop: asyncio.AbstractEventLoop | None,
        user_secrets: Mapping[str, str] | None = None,
        screen: _Screen | None = None,
    ) -> AgentRun[Any]:
        """Open the run's stream and send its start.

        Args:
            message: What the user asked.
            images: Images sent with the message.
            labels: Who and what the run is for.
            want_events: Yield events instead of text.
            loop: The caller's event loop, for ``async`` runs.
            user_secrets: The user's own keys for MCP servers.
            screen: The conversation screen's memory, approver and notifier, which replace the
                agent's own for this run.
        """
        user = message if isinstance(message, Message) else Message("user", message, images)
        if user.role != "user":
            raise ValueError("the message must come from the user")
        start = pb.StartRun(
            agent=self._spec(
                screen.memory if screen is not None else None, conversation=screen is not None
            ),
            input=_message(user),
            folder=self.start_in_folder or os.getcwd(),
            user_secrets=dict(user_secrets or {}),
        )
        if labels is not None:
            start.labels.CopyFrom(_labels(labels))
        outbox: queue.Queue[pb.AgentClientMessage | None] = queue.Queue()
        outbox.put(pb.AgentClientMessage(start=start))
        engine = self._engine or default_engine()
        asking = self._asking()
        approver = screen.approver if screen is not None else self.approver
        if asking and approver is None and not self._warned_approver:
            self._warned_approver = True
            warnings.warn(
                f"{', '.join(asking)} need approval but this agent has no approver, so their calls"
                " will be rejected; pass Agent(approver=...)",
                AgentAdvice,
                stacklevel=3,
            )
        timeout = None if self.timeout is None else self.timeout + 60
        if timeout is not None and asking:
            wait = self.approval_timeout or _DEFAULT_APPROVAL_TIMEOUT
            timeout += _MAX_APPROVALS * wait
        call = engine.bidi("RunAgent", _outgoing(outbox), pb.AgentEvent, timeout)
        return AgentRun(self, call, outbox, want_events, labels or Labels(), loop, screen)

    def forget(self, thread: str) -> int:
        """Delete everything this agent remembers of a conversation, e.g. when a user asks.

        Args:
            thread: The conversation's id.

        Returns:
            How many stored messages were deleted.

        Raises:
            NexalwareError: Memory is off on the engine (``memory_off``) or its store cannot be
                reached (``memory_unavailable``).
        """
        request = pb.ForgetThreadRequest(agent=self.name, thread=thread)
        engine = self._engine or default_engine()
        return engine.call("ForgetThread", request, pb.ForgetThreadResponse, 30).messages_deleted

    def _advise(self, advice: str) -> None:
        """Show the engine's advice to the developer once per agent."""
        if advice and not self._advised:
            self._advised = True
            warnings.warn(advice, AgentAdvice, stacklevel=2)

    def _spec(self, memory: bool | None = None, conversation: bool = False) -> pb.AgentSpec:
        """Describe the agent for the engine.

        Args:
            memory: Replaces the agent's own memory setting, when given.
            conversation: The run is a terminal conversation, where a person watches and can
                stop it, so a task may work for up to two hours with no step limit unless the
                developer set limits of their own.
        """
        spec = pb.AgentSpec(
            name=self.name,
            model=self.model or "",
            instructions=self.instructions,
            crew_agents=self.crew_agents,
            memory=self.memory if memory is None else memory,
            shorten_old_results=self.shorten_old_results,
            find_tools=_FIND_TOOLS[self.find_tools],
            can_be_connected=[
                pb.ConnectableService(name=service, about=about)
                for service, about in self.can_be_connected.items()
            ],
        )
        limits = pb.AgentLimits()
        if self.max_steps is not None:
            limits.max_steps = self.max_steps
        elif conversation:
            limits.max_steps = CONVERSATION_STEPS
        if self.timeout is not None:
            limits.timeout_seconds = self.timeout
        elif conversation:
            limits.timeout_seconds = CONVERSATION_SECONDS
        if self.max_cost_usd is not None:
            limits.max_cost_usd = self.max_cost_usd
        if self.approval_timeout is not None:
            limits.approval_timeout_seconds = self.approval_timeout
        spec.limits.CopyFrom(limits)
        for t in self.tools.values():
            ts = pb.ToolSpec(
                name=t.name,
                description=t.description,
                parameters_json=json.dumps(t.parameters),
                requires_approval=t.approval,
                effects=[_EFFECT_VALUE[e] for e in t.effects],
                function=pb.FunctionTool(),
            )
            if t.amount is not None:
                ts.limits.amount_argument = t.amount
                if t.max_amount is not None:
                    ts.limits.max_amount = t.max_amount
                if t.max_total is not None:
                    ts.limits.max_total = t.max_total
            spec.tools.append(ts)
        for b in self.builtins.values():
            spec.tools.append(
                pb.ToolSpec(
                    name=b.name,
                    requires_approval=b.approval,
                    builtin=pb.BuiltinTool(name=b.name, settings_json=json.dumps(dict(b.settings))),
                )
            )
        for server in self.mcp.values():
            spec.tools.append(pb.ToolSpec(name=server.name, mcp=server._spec()))
        for d in self.drivers.values():
            spec.tools.append(pb.ToolSpec(name=d.name, driver=d._spec()))
        for member in self.agents.values():
            spec.tools.append(
                pb.ToolSpec(
                    name=member.name, description=member.description, agent=member.agent._spec()
                )
            )
        return spec


class AgentRun(Generic[T]):
    """A running agent: iterate it for its words (or events), send it more messages, or cancel it.

    Use it in a ``with`` block, or call :meth:`cancel`, to stop a run you no longer need.
    """

    def __init__(
        self,
        agent: Agent,
        call: StreamCall[pb.AgentEvent],
        outbox: queue.Queue[pb.AgentClientMessage | None],
        want_events: bool,
        labels: Labels,
        loop: asyncio.AbstractEventLoop | None,
        screen: _Screen | None = None,
    ) -> None:
        self._agent = agent
        self._approver = screen.approver if screen is not None else agent.approver
        self._notifier = screen.notifier if screen is not None else agent.notifier
        self._call = call
        self._outbox = outbox
        self._events = events(call)
        self._want_events = want_events
        self._labels = labels
        self._loop = loop
        self._pool = ThreadPoolExecutor(max_workers=_TOOL_WORKERS, thread_name_prefix="agent-tool")
        self._notices = ThreadPoolExecutor(max_workers=1, thread_name_prefix="agent-notice")
        self._reply: AgentReply | None = None
        self._finished = threading.Event()
        self._send_lock = threading.Lock()
        self._seen: set[str] = set()
        self._pending: dict[str, tuple[Future[None], pb.ToolCallRequested]] = {}
        self.run_id = ""
        self.model = ""
        self.text = ""

    def __iter__(self) -> Iterator[T]:
        """Yield the agent's words, or events with ``events=True``, until the run ends."""
        try:
            for event in self._events:
                item = self._handle(event)
                if item is not None:
                    yield item
        finally:
            self._finish()

    def send(
        self, message: str, *, images: Sequence[ImageInput] = (), interrupt: bool = False
    ) -> None:
        """Add another message from the user while the agent works; safe from any thread.

        The agent reads it before its next step; tools already running finish first.

        Args:
            message: What the user said.
            images: Images sent with it.
            interrupt: Stop the agent's current reply and read this at once.
        """
        if self._finished.is_set():
            raise RuntimeError("the run has finished; start a new one with agent.run(...)")
        add = pb.AddMessage(message=_message(Message("user", message, images)), interrupt=interrupt)
        self._outbox.put(pb.AgentClientMessage(add_message=add))

    def cancel(self) -> None:
        """Stop the run and every tool call the engine is waiting for."""
        if not self._finished.is_set():
            self._outbox.put(pb.AgentClientMessage(cancel=pb.CancelRun()))
        self._call.cancel()
        self._finish()

    def result(self) -> AgentReply:
        """Wait for the run to finish and return the answer.

        Raises:
            NexalwareError: The run failed; ``code`` says why.
        """
        if self._reply is None:
            for _ in self:
                pass
        if self._reply is None:
            raise RuntimeError("the run ended without an answer; it was cancelled")
        return self._reply

    def __enter__(self) -> AgentRun[T]:
        return self

    def __exit__(
        self,
        exc_type: type[BaseException] | None,
        exc: BaseException | None,
        tb: TracebackType | None,
    ) -> None:
        if self._reply is None:
            self.cancel()
        self._finish()

    def _handle(self, event: pb.AgentEvent) -> Any:
        """React to one engine event and return what the caller should see, if anything."""
        kind = event.WhichOneof("event")
        if kind == "started":
            self.run_id, self.model = event.started.run_id, event.started.model
            self._agent._advise(event.started.advice)
            return AgentEvent("started") if self._want_events else None
        if kind == "text":
            self.text += event.text.text
            if self._want_events:
                return AgentEvent("text", text=event.text.text)
            return event.text.text
        if kind == "progress":
            p = event.progress
            if p.for_developer:
                _log.warning("%s", p.for_developer)
            telling = self._notifier is not None and not self._finished.is_set()
            if p.kind in _NOTICES and telling:
                notice = Notice(
                    p.message,
                    _PROGRESS[p.kind],
                    run_id=p.run_id,
                    tool=p.tool,
                    path=p.path,
                    diff=p.diff,
                    added=p.added,
                    removed=p.removed,
                )
                self._notices.submit(self._notify, notice)
            if not self._want_events:
                return None
            return AgentEvent(
                "progress",
                progress=_PROGRESS.get(p.kind, "other"),
                message=p.message,
                task=p.task,
                run_id=p.run_id,
                tool=p.tool,
                service=p.service,
            )
        if kind == "tool_call":
            call = event.tool_call
            if call.call_id in self._seen:
                _log.warning(
                    "ignored a second request for tool call %s; it runs only once", call.call_id
                )
                return None
            self._seen.add(call.call_id)
            self._submit(call)
            if not self._want_events:
                return None
            arguments = json.loads(call.arguments_json or "{}")
            return AgentEvent("tool_call", tool=call.tool, agent=call.agent, arguments=arguments)
        if kind == "approval":
            request = _approval_request(event.approval, self._labels)
            if request.id in self._seen:
                return None
            self._seen.add(request.id)
            with self._send_lock:
                if not self._finished.is_set():
                    self._pool.submit(self._decide, request)
            if not self._want_events:
                return None
            return AgentEvent(
                "approval",
                tool=request.tool,
                agent=request.agent,
                arguments=request.arguments,
                message=request.summary,
                approval=request,
            )
        if kind == "sign_in_required":
            sign_in = _sign_in_request(event.sign_in_required)
            self._notices.submit(self._ask_sign_in, sign_in)
            return AgentEvent("sign_in", sign_in=sign_in) if self._want_events else None
        if kind == "plan":
            if not self._want_events:
                return None
            return AgentEvent("plan", run_id=event.plan.run_id, plan=_plan(event.plan))
        if kind == "completed":
            self._reply = _reply(event.completed, self.model)
            self._finish()
            return AgentEvent("done", reply=self._reply) if self._want_events else None
        return None

    def _submit(self, call: pb.ToolCallRequested) -> None:
        """Queue a tool call; remember it until it starts, so the run's end can account for it."""
        with self._send_lock:
            ended = self._finished.is_set()
            if not ended:
                self._pending[call.call_id] = (self._pool.submit(self._run_tool, call), call)
        if ended and call.action_id:
            self._report(call.action_id, "failed", _NEVER_STARTED, "", "")

    def _run_tool(self, call: pb.ToolCallRequested) -> None:
        """Run one tool call and send its result; an exception becomes an error result.

        If the run's connection has closed by the time a sensitive tool finishes, the result is
        recorded in the action log instead, so the engine's ``unknown`` becomes what happened.
        """
        with self._send_lock:
            self._pending.pop(call.call_id, None)
        result = pb.ToolResult(call_id=call.call_id)
        try:
            output = self._call_function(call)
            result.output_json = json.dumps(output, default=_jsonable, ensure_ascii=False)
        except Exception as error:
            text = f"{type(error).__name__}: {error}"
            result.error = text[:_MAX_ERROR]
        with self._send_lock:
            if not self._finished.is_set():
                self._outbox.put(pb.AgentClientMessage(tool_result=result))
                return
        if call.action_id:
            outcome: Literal["done", "failed"] = "failed" if result.HasField("error") else "done"
            self._report(call.action_id, outcome, _LATE_NOTE, result.output_json, result.error)

    def _decide(self, request: ApprovalRequest) -> None:
        """Ask the approver and send its answer; no approver, or one that fails, means no."""
        approver = self._approver
        if approver is None:
            decision = Approval(False, "this program has no approver for this tool", approver="sdk")
        else:
            try:
                decision = _decision(self._invoke(lambda: approver(request)), _name(approver))
            except Exception as error:
                reason = f"the approver failed ({type(error).__name__}: {error})"
                decision = Approval(False, reason[:_MAX_TEXT], approver=_name(approver))
        message = pb.ApprovalDecision(
            approval_id=request.id,
            approved=decision.approved,
            reason=decision.reason[:_MAX_TEXT],
            for_run=decision.for_run,
            approver=decision.approver[:_MAX_TEXT],
            confirm_repeat=decision.confirm_repeat,
            always=decision.always,
            all_reading=decision.all_reading,
        )
        with self._send_lock:
            if not self._finished.is_set():
                self._outbox.put(pb.AgentClientMessage(approval=message))

    def _report(
        self,
        action_id: str,
        outcome: Literal["done", "failed"],
        note: str,
        output_json: str,
        error: str,
    ) -> None:
        """Record a sensitive call's outcome in the action log after the run's connection closed."""
        try:
            _actions._resolve(
                action_id, outcome, note, "sdk", output_json, error, self._agent._engine
            )
        except Exception as failure:
            _log.warning(
                "could not record the outcome of action %s (%s: %s); it stays in the action log as"
                " unknown: check it, then record it with `nexalware agentos actions resolve %s`",
                action_id,
                outcome,
                failure,
                action_id,
            )

    def _call_function(self, call: pb.ToolCallRequested) -> Any:
        """Call the tool's function with converted arguments, on the caller's loop if async."""
        owner = self._agent._team.get(call.agent or self._agent.name)
        t = owner.tools.get(call.tool) if owner is not None else None
        if t is None:
            raise LookupError(f"this program has no tool named {call.tool!r} for {call.agent!r}")
        arguments = json.loads(call.arguments_json or "{}")
        hints = get_type_hints(t.function)
        kwargs = {key: convert(value, hints.get(key, Any)) for key, value in arguments.items()}
        if t.context_parameter is not None:
            kwargs[t.context_parameter] = ToolContext(
                run_id=call.run_id,
                call_id=call.call_id,
                idempotency_key=call.idempotency_key,
                user=self._labels.user,
                thread=self._labels.thread,
                action_id=call.action_id,
            )
        if t.parallel:
            return self._invoke(lambda: t.function(**kwargs))
        with t.lock:
            return self._invoke(lambda: t.function(**kwargs))

    def _notify(self, notice: Notice) -> None:
        """Pass a notice to the agent's notifier; a failing notifier is logged, never fatal."""
        notifier = self._notifier
        if notifier is None:
            return
        try:
            self._invoke(lambda: notifier(notice))
        except Exception as error:
            _log.warning(
                "the notifier failed (%s: %s): %s", type(error).__name__, error, notice.message
            )

    def _ask_sign_in(self, request: SignInRequest) -> None:
        """Show a sign-in link with the agent's ask_to_sign_in; a failure is logged, never fatal."""
        ask = self._agent.ask_to_sign_in
        try:
            self._invoke(lambda: ask(request))
        except Exception as error:
            _log.warning(
                "ask_to_sign_in failed (%s: %s); the link was %s",
                type(error).__name__,
                error,
                request.link,
            )

    def _invoke(self, function: Callable[[], Any]) -> Any:
        """Call a function; a coroutine result is awaited on the caller's loop, or a new one."""
        output = function()
        if not inspect.isawaitable(output):
            return output
        if self._loop is not None and self._loop.is_running():
            return asyncio.run_coroutine_threadsafe(_awaited(output), self._loop).result()
        return asyncio.run(_awaited(output))

    def _finish(self) -> None:
        """Stop sending and release the tool threads once.

        Sensitive calls that never started are recorded as failed, since they did not happen;
        those still running record their own outcome when they finish.
        """
        with self._send_lock:
            if self._finished.is_set():
                return
            self._finished.set()
            self._outbox.put(None)
            never = [call for future, call in self._pending.values() if future.cancel()]
            self._pending.clear()
        self._pool.shutdown(wait=False, cancel_futures=True)
        self._notices.shutdown(wait=False)
        for call in never:
            if call.action_id:
                self._report(call.action_id, "failed", _NEVER_STARTED, "", "")


class AsyncAgentRun:
    """A running agent for ``async`` programs: ``async for text in run``."""

    def __init__(self, run: AgentRun[str], loop: asyncio.AbstractEventLoop) -> None:
        self._run = run
        self._loop = loop
        self._queue: asyncio.Queue[tuple[str, object]] = asyncio.Queue()
        self._thread: threading.Thread | None = None

    def __aiter__(self) -> AsyncIterator[str]:
        """Yield the agent's words as they are written."""
        return self._texts()

    async def _texts(self) -> AsyncIterator[str]:
        """Read the run in a thread and hand its words to the loop."""
        if self._thread is None:
            self._thread = threading.Thread(target=self._pump, daemon=True, name="agent-run")
            self._thread.start()
        while True:
            kind, value = await self._queue.get()
            if kind == "text":
                yield str(value)
            elif kind == "error":
                raise value if isinstance(value, BaseException) else RuntimeError(str(value))
            else:
                return

    def _pump(self) -> None:
        """Pass each piece of text, then the end or the error, to the loop."""
        try:
            for text in self._run:
                self._loop.call_soon_threadsafe(self._queue.put_nowait, ("text", text))
        except BaseException as error:
            self._loop.call_soon_threadsafe(self._queue.put_nowait, ("error", error))
            return
        self._loop.call_soon_threadsafe(self._queue.put_nowait, ("end", None))

    def send(
        self, message: str, *, images: Sequence[ImageInput] = (), interrupt: bool = False
    ) -> None:
        """Add another message from the user while the agent works; see :meth:`AgentRun.send`."""
        self._run.send(message, images=images, interrupt=interrupt)

    def cancel(self) -> None:
        """Stop the run."""
        self._run.cancel()

    def result(self) -> AgentReply:
        """Return the answer once the run has been read to the end."""
        return self._run.result()

    @property
    def text(self) -> str:
        """Everything the agent has written so far."""
        return self._run.text


def _connectable(services: Mapping[str, str] | None) -> dict[str, str]:
    """Check the services a person could connect and return them as a dict."""
    if services is not None and not isinstance(services, Mapping):
        raise ToolDefinitionError(
            "can_be_connected maps each service's name to what it is for,"
            ' e.g. {"notion": "pages and notes"}'
        )
    out: dict[str, str] = {}
    for name, about in (services or {}).items():
        if not isinstance(name, str) or not _NAME.match(name):
            raise ToolDefinitionError(
                f"can_be_connected: {name!r} must be 1-64 letters, digits, - or _, e.g. 'notion'"
            )
        out[name] = _about(f"can_be_connected[{name!r}]", about)
        if not out[name]:
            raise ToolDefinitionError(
                f"can_be_connected: say in a few words what {name!r} is for, e.g."
                ' {"notion": "pages and notes"}'
            )
    if len(out) > _MAX_CONNECTABLE:
        raise ToolDefinitionError(f"can_be_connected may have at most {_MAX_CONNECTABLE} services")
    return out


def _folder(folder: str | os.PathLike[str] | None) -> str:
    """Return the starting folder as a full path, or empty for the program's own folder."""
    if folder is None:
        return ""
    path = Path(folder).expanduser().resolve()
    if not path.is_dir():
        raise ValueError(
            f"start_in_folder: {path} is not a folder on this computer; create it or name another"
        )
    return str(path)


def _with_thread(labels: Labels | None, thread: str | None) -> Labels | None:
    """Put the thread into the labels; a different thread in both is a mistake."""
    if thread is None:
        return labels
    if labels is not None and labels.thread and labels.thread != thread:
        raise ValueError("thread and labels.thread differ; pass only one")
    return dataclasses.replace(labels or Labels(), thread=thread)


def _outgoing(outbox: queue.Queue[pb.AgentClientMessage | None]) -> Iterator[pb.AgentClientMessage]:
    """Yield the messages to send until the run ends."""
    while True:
        item = outbox.get()
        if item is None:
            return
        yield item


def _approval_request(a: pb.ApprovalRequired, labels: Labels) -> ApprovalRequest:
    """Convert the engine's question for the approver."""
    return ApprovalRequest(
        id=a.approval_id,
        run_id=a.run_id,
        tool=a.tool,
        arguments=json.loads(a.arguments_json or "{}"),
        summary=a.summary,
        effects=tuple(_actions.EFFECTS[e] for e in a.effects if e in _actions.EFFECTS),
        amount=a.amount if a.HasField("amount") else None,
        repeat=a.repeat,
        can_approve_for_run=a.can_approve_for_run,
        timeout_seconds=a.timeout_seconds,
        user=labels.user,
        thread=labels.thread,
        agent=a.agent,
        asks=a.asks,
        can_approve_always=a.can_approve_always,
        why=a.why,
        action=a.action,
        details={d.label: d.value for d in a.details},
        warning=a.warning,
        task=a.task,
        reads_from=a.reads_from,
    )


def _plan(p: pb.PlanChanged) -> Plan:
    """Turn the engine's plan into the one apps see."""
    return Plan(
        tasks=tuple(
            PlanTask(
                id=t.id,
                label=t.label,
                task=t.task,
                after=tuple(t.after),
                status=pb.PlanTaskStatus.Name(t.status).removeprefix("PLAN_TASK_STATUS_").lower(),
                result=t.result,
                why=t.why,
            )
            for t in p.tasks
        ),
        paused=p.paused,
    )


def _decision(answer: Any, name: str) -> Approval:
    """Turn what the approver returned into an answer; anything but a bool or Approval is a no."""
    if isinstance(answer, Approval):
        return answer if answer.approver else dataclasses.replace(answer, approver=name)
    if isinstance(answer, bool):
        return Approval(answer, approver=name)
    return Approval(
        False,
        f"the approver returned {type(answer).__name__}, not True, False or Approval",
        approver=name,
    )


def _name(approver: Callable[..., Any]) -> str:
    """Name an approver for the action log."""
    return str(getattr(approver, "__qualname__", "") or type(approver).__name__)


def _reply(done: pb.RunCompleted, model: str) -> AgentReply:
    """Convert the engine's result."""
    return AgentReply(
        text=done.text,
        updates=tuple(done.updates),
        steps=done.steps,
        tool_calls=done.tool_calls,
        usage=_usage(done.usage),
        cost_usd=done.cost_usd if done.cost_known else None,
        incomplete=done.incomplete,
        run_id=done.run_id,
        model=model,
        crew_agents=tuple(_crew_agent(h) for h in done.crew_agents),
    )


_OUTCOMES: dict[pb.CrewAgentOutcome, Literal["completed", "failed", "cancelled"]] = {
    pb.CREW_AGENT_OUTCOME_COMPLETED: "completed",
    pb.CREW_AGENT_OUTCOME_FAILED: "failed",
}


def _crew_agent(h: pb.CrewAgentSummary) -> CrewAgentSummary:
    """Convert one crew agent's summary."""
    return CrewAgentSummary(
        task=h.task,
        outcome=_OUTCOMES.get(h.outcome, "cancelled"),
        model=h.model,
        seconds=h.seconds,
        usage=_usage(h.usage),
        cost_usd=h.cost_usd if h.cost_known else None,
        run_id=h.run_id,
    )


def _jsonable(value: Any) -> Any:
    """Turn common Python values into JSON: dataclasses, enums, sets and the rest as text."""
    if dataclasses.is_dataclass(value) and not isinstance(value, type):
        return dataclasses.asdict(value)
    if isinstance(value, enum.Enum):
        return value.value
    if isinstance(value, (set, frozenset, tuple)):
        return list(value)
    return str(value)


async def _awaited(value: Awaitable[Any]) -> Any:
    """Await any awaitable, so it can be run as a coroutine."""
    return await value
