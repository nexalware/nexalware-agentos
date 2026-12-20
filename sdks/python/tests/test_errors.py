from __future__ import annotations

import grpc
import pytest

from nexalware_agentos.errors import from_rpc


class _Failed(grpc.RpcError, grpc.Call):
    def __init__(self, code: grpc.StatusCode, details: str) -> None:
        self._code, self._details = code, details

    def code(self) -> grpc.StatusCode:
        return self._code

    def details(self) -> str:
        return self._details

    def trailing_metadata(self) -> tuple[()]:
        return ()

    def initial_metadata(self) -> tuple[()]:
        return ()

    def is_active(self) -> bool:
        return False

    def time_remaining(self) -> float:
        return 0.0

    def cancel(self) -> bool:
        return False

    def add_callback(self, callback: object) -> bool:
        return False


def test_the_sdk_waiting_too_long_tells_the_person_plainly(
    caplog: pytest.LogCaptureFixture,
) -> None:
    raised = from_rpc(
        _Failed(grpc.StatusCode.DEADLINE_EXCEEDED, "Stream removed (Deadline Exceeded)")
    )

    assert raised.code == "timed_out"
    assert str(raised).startswith("This took longer than I'm allowed to spend on it, so I stopped.")
    assert "Deadline" not in str(raised)
    assert "Agent(timeout=...)" in raised.for_developer
    assert raised.for_developer in caplog.text


def test_an_engine_the_sdk_is_about_to_start_prints_no_warning(
    caplog: pytest.LogCaptureFixture,
) -> None:
    down = _Failed(grpc.StatusCode.UNAVAILABLE, "connect failed")
    assert from_rpc(down, will_start=True).code == "engine_unavailable"
    assert caplog.text == ""
    from_rpc(down)
    assert "not reachable" in caplog.text
