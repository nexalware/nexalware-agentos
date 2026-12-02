"""Connection to the local Nexalware AgentOS engine."""

from __future__ import annotations

import os
import shutil
import subprocess
import sys
import threading
from collections.abc import Iterator
from importlib.metadata import PackageNotFoundError, version
from pathlib import Path
from typing import Protocol, TypeVar

import grpc
from google.protobuf.message import Message

from nexalware_agentos._proto import engine_pb2 as pb
from nexalware_agentos.errors import EngineUnavailableError, from_rpc

PROTOCOL_VERSION = "v1"
DEFAULT_ADDRESS = "unix:.nexalware/engine.sock"
ADDRESS_FILE = Path(".nexalware/engine.addr")
SERVICE = "/nexalware.agentos.v1.Engine/"
MAX_MESSAGE_BYTES = 64 << 20

M = TypeVar("M", bound=Message)
M_co = TypeVar("M_co", bound=Message, covariant=True)

_lock = threading.Lock()
_default: Engine | None = None


class StreamCall(Protocol[M_co]):
    """A running server stream: iterable, and cancellable."""

    def __iter__(self) -> Iterator[M_co]: ...

    def cancel(self) -> bool: ...


def binary(name: str) -> str:
    """Return the path of a bundled program, falling back to PATH.

    Args:
        name: ``nexalware`` or ``nexalware-engine``.
    """
    exe = name + (".exe" if sys.platform == "win32" else "")
    bundled = Path(__file__).parent / "bin" / exe
    if bundled.is_file():
        return str(bundled)
    found = shutil.which(exe)
    if found is None:
        raise EngineUnavailableError(
            f"{exe} is not bundled for this platform and not on PATH; "
            "install a platform wheel of nexalware-agentos",
            "engine_missing",
            "UNAVAILABLE",
        )
    return found


def sdk_version() -> str:
    """Return the installed SDK version."""
    try:
        return version("nexalware-agentos")
    except PackageNotFoundError:
        return "0.0.0+local"


class Engine:
    """A connection to one engine, which is started on first use when it runs locally.

    Args:
        address: ``unix:<path>`` or ``tcp:<host>:<port>``; defaults to
            ``NEXALWARE_ENGINE_ADDRESS``, then the address ``nexalware agentos init`` recorded.
        token: Engine token; defaults to ``NEXALWARE_ENGINE_TOKEN``.
        start: Start the engine in this directory when it is not running. Only done
            for the address recorded by ``nexalware agentos init`` or the default one.
    """

    def __init__(
        self, address: str | None = None, token: str | None = None, start: bool = True
    ) -> None:
        explicit = address or os.environ.get("NEXALWARE_ENGINE_ADDRESS")
        self.address = explicit or _recorded_address()
        self._may_start = start and not explicit
        token = token or os.environ.get("NEXALWARE_ENGINE_TOKEN")
        self._metadata = (("authorization", f"Bearer {token}"),) if token else ()
        self._channel = self._open_channel()
        self._ready = False
        self._ready_lock = threading.Lock()

    def close(self) -> None:
        """Close the connection; the engine keeps running."""
        self._channel.close()

    def call(
        self, method: str, request: Message, response_type: type[M], timeout: float | None
    ) -> M:
        """Make a unary call, starting the engine first if needed."""
        self._ensure_ready()
        rpc = self._channel.unary_unary(
            SERVICE + method,
            request_serializer=_serialize,
            response_deserializer=response_type.FromString,
        )
        try:
            response: M = rpc(request, timeout=timeout, metadata=self._metadata)
        except grpc.RpcError as error:
            raise from_rpc(error) from None
        return response

    def stream(
        self, method: str, request: Message, response_type: type[M], timeout: float | None
    ) -> StreamCall[M]:
        """Open a server stream, starting the engine first if needed."""
        self._ensure_ready()
        rpc = self._channel.unary_stream(
            SERVICE + method,
            request_serializer=_serialize,
            response_deserializer=response_type.FromString,
        )
        call: StreamCall[M] = rpc(request, timeout=timeout, metadata=self._metadata)
        return call

    def _open_channel(self) -> grpc.Channel:
        """Open a channel that accepts audio replies as large as the engine sends."""
        return grpc.insecure_channel(
            self.address.removeprefix("tcp:"),
            options=[
                ("grpc.max_receive_message_length", MAX_MESSAGE_BYTES),
                ("grpc.max_send_message_length", MAX_MESSAGE_BYTES),
            ],
        )

    def _ensure_ready(self) -> None:
        """Agree on the protocol once, starting a local engine if it is not running."""
        if self._ready:
            return
        with self._ready_lock:
            if self._ready:
                return
            try:
                self._hello()
            except EngineUnavailableError:
                if not self._may_start:
                    raise
                self._start()
                self._channel.close()
                self._channel = self._open_channel()
                self._hello()
            self._ready = True

    def _hello(self) -> None:
        """Check that the engine speaks this SDK's protocol."""
        request = pb.HelloRequest(
            sdk="python", sdk_version=sdk_version(), protocol_versions=[PROTOCOL_VERSION]
        )
        rpc = self._channel.unary_unary(
            SERVICE + "Hello",
            request_serializer=_serialize,
            response_deserializer=pb.HelloResponse.FromString,
        )
        try:
            rpc(request, timeout=3, metadata=self._metadata)
        except grpc.RpcError as error:
            raise from_rpc(error) from None

    def _start(self) -> None:
        """Start the engine in the background with ``nexalware agentos engine start``."""
        result = subprocess.run(
            [binary("nexalware"), "agentos", "engine", "start", "-listen", self.address],
            capture_output=True,
            text=True,
            check=False,
        )
        if result.returncode != 0:
            raise EngineUnavailableError(
                "could not start the engine: " + (result.stderr or result.stdout).strip(),
                "engine_start_failed",
                "UNAVAILABLE",
            )


def default_engine() -> Engine:
    """Return the shared engine connection, creating it on first use."""
    global _default
    with _lock:
        if _default is None:
            _default = Engine()
        return _default


def events(call: StreamCall[M]) -> Iterator[M]:
    """Iterate a server stream, converting failures to NexalwareError."""
    try:
        yield from call
    except grpc.RpcError as error:
        if isinstance(error, grpc.Call) and error.code() == grpc.StatusCode.CANCELLED:
            return
        raise from_rpc(error) from None


def _recorded_address() -> str:
    """Return the address recorded by ``nexalware agentos engine start``, or the default."""
    try:
        return ADDRESS_FILE.read_text().strip() or DEFAULT_ADDRESS
    except FileNotFoundError:
        return DEFAULT_ADDRESS


def _serialize(message: Message) -> bytes:
    """Serialize a protocol message."""
    return message.SerializeToString()
