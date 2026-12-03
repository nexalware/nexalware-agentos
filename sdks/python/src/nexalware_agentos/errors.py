"""Errors raised by the SDK."""

from __future__ import annotations

import grpc
from google.rpc import error_details_pb2, status_pb2

ERROR_DOMAIN = "nexalware.com"


class NexalwareError(Exception):
    """An error reported by the engine.

    Attributes:
        code: Stable error code such as ``upstream_rate_limited`` or ``model_not_found``;
            safe to branch on. ``engine_error`` when the engine gave none.
        status: The gRPC status name, e.g. ``UNAVAILABLE``.
        retry_after: Seconds to wait before trying again, when the engine knows; else None.
    """

    def __init__(
        self, message: str, code: str, status: str, retry_after: float | None = None
    ) -> None:
        super().__init__(message)
        self.code = code
        self.status = status
        self.retry_after = retry_after


class EngineUnavailableError(NexalwareError):
    """The engine could not be reached or started."""


def from_rpc(error: grpc.RpcError) -> NexalwareError:
    """Convert a failed call into a NexalwareError carrying the engine's code."""
    call = error if isinstance(error, grpc.Call) else None
    status = call.code().name if call else "UNKNOWN"
    message = (call.details() if call else None) or str(error)
    code, retry_after = _details(call) if call else (None, None)
    if code is None and status == "UNAVAILABLE":
        return EngineUnavailableError(
            f"the engine is not reachable ({message}); "
            "check it with: nexalware agentos engine status",
            "engine_unavailable",
            status,
        )
    if code is None and status == "UNIMPLEMENTED":
        return NexalwareError(
            "the running engine is older than this SDK and cannot do this yet; "
            "restart it with: nexalware agentos engine restart",
            "engine_outdated",
            status,
        )
    return NexalwareError(message, code or "engine_error", status, retry_after)


def _details(call: grpc.Call) -> tuple[str | None, float | None]:
    """Return the ErrorInfo reason and RetryInfo delay in the call's status details."""
    reason: str | None = None
    retry_after: float | None = None
    for key, value in call.trailing_metadata() or ():
        if key != "grpc-status-details-bin" or not isinstance(value, bytes):
            continue
        for any_detail in status_pb2.Status.FromString(value).details:
            info = error_details_pb2.ErrorInfo()
            retry = error_details_pb2.RetryInfo()
            if any_detail.Unpack(info) and info.domain == ERROR_DOMAIN:
                reason = str(info.reason)
            elif any_detail.Unpack(retry):
                retry_after = retry.retry_delay.ToTimedelta().total_seconds()
    return reason, retry_after
