"""The engine's health: providers, modules and drivers."""

from __future__ import annotations

from dataclasses import dataclass
from datetime import UTC, datetime

from nexalware_agentos._engine import Engine, default_engine
from nexalware_agentos._proto import engine_pb2 as pb


@dataclass(frozen=True, slots=True)
class ModuleStatus:
    """One engine module, e.g. ``models``.

    Attributes:
        state: ``ready``, ``degraded`` or ``failed``.
        reason: Why it is not ready; empty when ready.
    """

    name: str
    state: str
    reason: str


@dataclass(frozen=True, slots=True)
class DriverStatus:
    """One driver from ``nexalware.toml``.

    Attributes:
        kind: e.g. ``model``.
        state: ``starting``, ``ready``, ``restarting`` or ``failed``.
        reason: Why it is not ready; empty when ready.
        version: What the driver reported; empty until it starts.
        restarts: Restarts since the engine started.
    """

    name: str
    kind: str
    state: str
    reason: str
    version: str
    restarts: int


@dataclass(frozen=True, slots=True)
class EngineStatus:
    """The engine's condition.

    Attributes:
        version: The engine's version.
        listen: Where it listens, e.g. ``unix:.nexalware/engine.sock``.
        providers: Providers with a key or URL set, ready to use.
        known_providers: Every provider the engine supports.
        started_at: When the engine started.
        pid: The engine's process id.
        modules: Each module's state.
        drivers: Each driver's state.
    """

    version: str
    listen: str
    providers: tuple[str, ...]
    known_providers: tuple[str, ...]
    started_at: datetime
    pid: int
    modules: tuple[ModuleStatus, ...]
    drivers: tuple[DriverStatus, ...]


def status(*, timeout: float | None = 10, engine: Engine | None = None) -> EngineStatus:
    """Report the engine's providers, modules and drivers."""
    r = (engine or default_engine()).call("Status", pb.StatusRequest(), pb.StatusResponse, timeout)
    return EngineStatus(
        version=r.engine_version,
        listen=r.listen,
        providers=tuple(r.providers),
        known_providers=tuple(r.known_providers),
        started_at=datetime.fromtimestamp(r.started_at_unix, tz=UTC),
        pid=r.pid,
        modules=tuple(ModuleStatus(m.name, m.state, m.reason) for m in r.modules),
        drivers=tuple(
            DriverStatus(d.name, d.kind, d.state, d.reason, d.version, d.restarts)
            for d in r.drivers
        ),
    )
