"""The action log: every call to a sensitive tool, kept by the engine so none is ever lost.

A tool is sensitive when it asks for approval or declares effects such as ``money``. The engine
writes each call down before anything happens and records how it ended. A call whose result
never arrived, e.g. because the network failed, is ``unknown``: check where it went, then
record what really happened with :func:`resolve`.
"""

from __future__ import annotations

import datetime as _dt
import json
from collections.abc import Sequence
from dataclasses import dataclass
from typing import Any, Literal

from nexalware_agentos._engine import Engine, default_engine
from nexalware_agentos._proto import engine_pb2 as pb

__all__ = ["Action", "Status", "get", "list", "resolve"]

Status = Literal[
    "refused", "awaiting_approval", "rejected", "expired", "running", "done", "failed", "unknown"
]

_STATUS: dict[pb.ActionStatus, Status] = {
    pb.ACTION_STATUS_REFUSED: "refused",
    pb.ACTION_STATUS_AWAITING_APPROVAL: "awaiting_approval",
    pb.ACTION_STATUS_REJECTED: "rejected",
    pb.ACTION_STATUS_EXPIRED: "expired",
    pb.ACTION_STATUS_RUNNING: "running",
    pb.ACTION_STATUS_DONE: "done",
    pb.ACTION_STATUS_FAILED: "failed",
    pb.ACTION_STATUS_UNKNOWN: "unknown",
}
_STATUS_VALUE = {name: value for value, name in _STATUS.items()}
EFFECTS: dict[pb.Effect, str] = {
    pb.EFFECT_FILES: "files",
    pb.EFFECT_NETWORK: "network",
    pb.EFFECT_SCREEN: "screen",
    pb.EFFECT_COMMANDS: "commands",
    pb.EFFECT_MONEY: "money",
    pb.EFFECT_MESSAGES: "messages",
}
_TIMEOUT = 30


@dataclass(frozen=True, slots=True)
class Action:
    """One call to a sensitive tool, as the engine recorded it.

    Attributes:
        id: The action's id; also the approval id the approver saw.
        status: Where it stands; ``unknown`` means it may or may not have happened.
        tool: The tool that was called.
        arguments: The exact arguments that were approved and run.
        amount: The value of the tool's amount argument, when it has one.
        effects: What the tool can touch, e.g. ``("money",)``.
        reason: Why it was refused, rejected, expired, failed or is unknown.
        approver: Who approved or rejected it.
        idempotency_key: The key the tool received; use it to find the action where it went.
        repeat: The same tool and arguments already ran earlier in the run.
        output: The tool's result, when it finished.
        error: The tool's error, when it failed.
        resolved_by: Who recorded the real outcome later, if anyone.
        resolution_note: What they wrote.
        created, decided, started, finished, resolved: When each step happened, or None.
    """

    id: str
    status: Status
    tool: str
    arguments: dict[str, Any]
    amount: float | None
    effects: tuple[str, ...]
    run_id: str
    agent: str
    user: str
    thread: str
    reason: str
    approver: str
    idempotency_key: str
    repeat: bool
    arguments_sha256: str
    output: Any
    error: str
    resolved_by: str
    resolution_note: str
    created: _dt.datetime | None
    decided: _dt.datetime | None
    started: _dt.datetime | None
    finished: _dt.datetime | None
    resolved: _dt.datetime | None


def list(
    *,
    status: Status | Sequence[Status] = (),
    agent: str = "",
    user: str = "",
    thread: str = "",
    run_id: str = "",
    limit: int = 50,
    before: _dt.datetime | None = None,
    engine: Engine | None = None,
) -> tuple[Action, ...]:
    """List recorded actions: unknown ones first, then the newest.

    Args:
        status: Only these statuses, e.g. ``"unknown"`` for actions that need checking.
        agent: Only this agent's actions.
        user: Only this end user's.
        thread: Only this conversation's.
        run_id: Only this run's.
        limit: At most this many, up to 500.
        before: Only actions created before this time, to page back.
        engine: A specific engine; the local one by default.

    Raises:
        NexalwareError: The log cannot be reached (``actions_unavailable``).
    """
    statuses = [status] if isinstance(status, str) else status
    request = pb.ListActionsRequest(
        agent=agent, user=user, thread=thread, run_id=run_id, limit=limit
    )
    for name in statuses:
        if name not in _STATUS_VALUE:
            raise ValueError(f"unknown status {name!r}; use one of {sorted(_STATUS_VALUE)}")
        request.statuses.append(_STATUS_VALUE[name])
    if before is not None:
        request.before_ms = int(before.timestamp() * 1000)
    response = (engine or default_engine()).call(
        "ListActions", request, pb.ListActionsResponse, _TIMEOUT
    )
    return tuple(_action(a) for a in response.actions)


def get(action_id: str, *, engine: Engine | None = None) -> Action:
    """Return one action.

    Raises:
        NexalwareError: No action has this id (``invalid_request``), or the log cannot be reached.
    """
    request = pb.GetActionRequest(action_id=action_id)
    return _action((engine or default_engine()).call("GetAction", request, pb.Action, _TIMEOUT))


def resolve(
    action_id: str,
    outcome: Literal["done", "failed"],
    *,
    note: str,
    by: str,
    engine: Engine | None = None,
) -> Action:
    """Record what really happened to a running or unknown action, once.

    Check first where the action went, e.g. with the bank, using its ``idempotency_key``.

    Args:
        action_id: The action's id.
        outcome: ``done`` if it happened, ``failed`` if it did not.
        note: How you know, e.g. ``"bank shows transfer 8812 went through"``.
        by: Who checked, e.g. a name or email.
        engine: A specific engine; the local one by default.

    Raises:
        NexalwareError: The action is not running or unknown, or its outcome is already
            recorded (``invalid_request``).
    """
    if outcome not in ("done", "failed"):
        raise ValueError('outcome must be "done" or "failed"')
    return _resolve(action_id, outcome, note, by, "", "", engine)


def _resolve(
    action_id: str,
    outcome: Literal["done", "failed"],
    note: str,
    by: str,
    output_json: str,
    error: str,
    engine: Engine | None,
) -> Action:
    """Send a resolution, with the tool's own result when the SDK reports one."""
    request = pb.ResolveActionRequest(
        action_id=action_id,
        outcome=_STATUS_VALUE[outcome],
        note=note,
        resolved_by=by,
        output_json=output_json,
        error=error,
    )
    return _action((engine or default_engine()).call("ResolveAction", request, pb.Action, _TIMEOUT))


def _action(a: pb.Action) -> Action:
    """Convert the engine's record."""
    return Action(
        id=a.action_id,
        status=_STATUS.get(a.status, "unknown"),
        tool=a.tool,
        arguments=_json(a.arguments_json) or {},
        amount=a.amount if a.HasField("amount") else None,
        effects=tuple(EFFECTS[e] for e in a.effects if e in EFFECTS),
        run_id=a.run_id,
        agent=a.agent,
        user=a.user,
        thread=a.thread,
        reason=a.reason,
        approver=a.approver,
        idempotency_key=a.idempotency_key,
        repeat=a.repeat,
        arguments_sha256=a.arguments_sha256,
        output=_json(a.output_json),
        error=a.error,
        resolved_by=a.resolved_by,
        resolution_note=a.resolution_note,
        created=_time(a.created_ms),
        decided=_time(a.decided_ms),
        started=_time(a.started_ms),
        finished=_time(a.finished_ms),
        resolved=_time(a.resolved_ms),
    )


def _json(text: str) -> Any:
    """Read stored JSON; text that is not JSON is returned as it is."""
    if not text:
        return None
    try:
        return json.loads(text)
    except ValueError:
        return text


def _time(ms: int) -> _dt.datetime | None:
    """Convert Unix milliseconds to a local time, or None for a step that has not happened."""
    return _dt.datetime.fromtimestamp(ms / 1000).astimezone() if ms else None
