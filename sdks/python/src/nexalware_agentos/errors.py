"""Errors raised by the SDK."""

from __future__ import annotations

import logging

import grpc
from google.rpc import error_details_pb2, status_pb2

ERROR_DOMAIN = "nexalware.com"

_log = logging.getLogger("nexalware_agentos")


class NexalwareError(Exception):
    """An error reported by the engine.

    Attributes:
        code: Stable error code such as ``upstream_rate_limited`` or ``model_not_found``;
            safe to branch on. ``engine_error`` when the engine gave none.
        status: The gRPC status name, e.g. ``UNAVAILABLE``.
        retry_after: Seconds to wait before trying again, when the engine knows; else None.
        for_developer: Technical details for the developer, also printed in the terminal; the
            message itself is written for the person using the app. Empty when there are none.
    """

    def __init__(
        self,
        message: str,
        code: str,
        status: str,
        retry_after: float | None = None,
        for_developer: str = "",
    ) -> None:
        super().__init__(message)
        self.code = code
        self.status = status
        self.retry_after = retry_after
        self.for_developer = for_developer


class EngineUnavailableError(NexalwareError):
    """The engine could not be reached or started."""


_UNREACHABLE = (
    "I can't work right now because part of this app isn't running. Please try again in a minute; "
    "if it keeps happening, let the app's team know."
)
_OUTDATED = (
    "I can't do this right now because part of this app needs an update. "
    "Please let the app's team know."
)
_TOO_LONG = (
    "This took longer than I'm allowed to spend on it, so I stopped. Please try again; "
    "asking for a smaller part of the task at a time may help."
)


def engine_unavailable(code: str, details: str) -> EngineUnavailableError:
    """An engine that cannot be used: plain words for the person, details for the developer."""
    _log.warning("%s", details)
    return EngineUnavailableError(_UNREACHABLE, code, "UNAVAILABLE", for_developer=details)


def from_rpc(error: grpc.RpcError, *, will_start: bool = False) -> NexalwareError:
    """Convert a failed call into a NexalwareError: plain words for the person, details apart.

    The details for the developer are also printed in the terminal through the
    ``nexalware_agentos`` logger.

    Args:
        error: The failed call.
        will_start: The SDK starts the engine next, so one that is not running is no problem.
    """
    call = error if isinstance(error, grpc.Call) else None
    status = call.code().name if call else "UNKNOWN"
    message = (call.details() if call else None) or str(error)
    code, retry_after, for_developer = _details(call) if call else (None, None, "")
    if code is None and status == "UNAVAILABLE":
        raised: NexalwareError = EngineUnavailableError(
            _UNREACHABLE,
            "engine_unavailable",
            status,
            for_developer=f"the engine is not reachable ({message}); "
            "check it with: nexalware agentos engine status",
        )
    elif code is None and status == "UNIMPLEMENTED":
        raised = NexalwareError(
            _OUTDATED,
            "engine_outdated",
            status,
            for_developer="the running engine is older than this SDK and cannot do this yet; "
            "restart it with: nexalware agentos engine restart",
        )
    elif code is None and status == "DEADLINE_EXCEEDED":
        raised = NexalwareError(
            _TOO_LONG,
            "timed_out",
            status,
            for_developer=f"the SDK stopped waiting for the engine ({message}); the run took "
            "longer than the agent's timeout plus a minute. Give the agent more time with "
            "Agent(timeout=...) if tasks like this need longer.",
        )
    else:
        raised = NexalwareError(message, code or "engine_error", status, retry_after, for_developer)
    expected = will_start and isinstance(raised, EngineUnavailableError)
    if raised.for_developer and not expected:
        _log.warning("%s", raised.for_developer)
    return raised


def _details(call: grpc.Call) -> tuple[str | None, float | None, str]:
    """Return the ErrorInfo reason, its developer details and the RetryInfo delay of a call."""
    reason: str | None = None
    retry_after: float | None = None
    for_developer = ""
    for key, value in call.trailing_metadata() or ():
        if key != "grpc-status-details-bin" or not isinstance(value, bytes):
            continue
        for any_detail in status_pb2.Status.FromString(value).details:
            info = error_details_pb2.ErrorInfo()
            retry = error_details_pb2.RetryInfo()
            if any_detail.Unpack(info) and info.domain == ERROR_DOMAIN:
                reason = str(info.reason)
                for_developer = str(info.metadata.get("for_developer", ""))
            elif any_detail.Unpack(retry):
                retry_after = retry.retry_delay.ToTimedelta().total_seconds()
    return reason, retry_after, for_developer
