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
    """

    def __init__(self, message: str, code: str, status: str) -> None:
        super().__init__(message)
        self.code = code
        self.status = status


class EngineUnavailableError(NexalwareError):
    """The engine could not be reached or started."""


def from_rpc(error: grpc.RpcError) -> NexalwareError:
    """Convert a failed call into a NexalwareError carrying the engine's code."""
    call = error if isinstance(error, grpc.Call) else None
    status = call.code().name if call else "UNKNOWN"
    message = (call.details() if call else None) or str(error)
    code = _reason(call) if call else None
    if code is None and status == "UNAVAILABLE":
        return EngineUnavailableError(
            f"the engine is not reachable ({message}); "
            "check it with: nexalware agentos engine status",
            "engine_unavailable",
            status,
        )
    return NexalwareError(message, code or "engine_error", status)


def _reason(call: grpc.Call) -> str | None:
    """Return the ErrorInfo reason in the call's status details, if any."""
    for key, value in call.trailing_metadata() or ():
        if key != "grpc-status-details-bin" or not isinstance(value, bytes):
            continue
        details = status_pb2.Status.FromString(value)
        for any_detail in details.details:
            info = error_details_pb2.ErrorInfo()
            if any_detail.Unpack(info) and info.domain == ERROR_DOMAIN:
                return str(info.reason)
    return None
