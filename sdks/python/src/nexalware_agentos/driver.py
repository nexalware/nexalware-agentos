"""Tool drivers: tools written in any language, installed on this computer, that agents use.

A tool driver is a program the computer's owner adds to ``nexalware.toml``; the engine starts it
and keeps it running. Give its tools to an agent by the driver's name:

    >>> from nexalware_agentos import Agent, Driver
    >>> agent = Agent(tools=[Driver("weather")])

Create one with ``nexalware agentos driver new <name> -kind tool``.
"""

from __future__ import annotations

from collections.abc import Sequence

from nexalware_agentos._proto import engine_pb2 as pb
from nexalware_agentos._schema import ToolDefinitionError
from nexalware_agentos.mcp import _NAME, _about, _names, _shown_tools

__all__ = ["Driver"]


class Driver:
    """The tools of a tool driver in ``nexalware.toml``, for an agent.

    Each tool reaches the model as ``<name>__<tool>``. What a tool touches, and so whether it
    asks first, comes from the driver and the owner's rules in ``nexalware.toml``.

    Args:
        name: The driver's name in ``nexalware.toml``, e.g. ``"weather"`` for
            ``[drivers.weather]``.
        use_only_these_tools: Give the agent only these of the driver's tools.
        never_use_these_tools: Never give the agent these; the model does not even see them.
        always_show_these_tools: Give the model these from the start; it finds the other tools
            when it needs them. For tools nearly every request uses.
        about: What it is for, in a few words, e.g. ``"hosts our websites"``, so the model knows
            when to look here. Empty says nothing.
        ask_before_using: These ask before every call, on top of those the driver and the
            owner already make ask.

    Raises:
        ToolDefinitionError: A setting is wrong, with what to change.
    """

    def __init__(
        self,
        name: str,
        *,
        use_only_these_tools: Sequence[str] = (),
        never_use_these_tools: Sequence[str] = (),
        ask_before_using: Sequence[str] = (),
        always_show_these_tools: Sequence[str] = (),
        about: str = "",
    ) -> None:
        if not _NAME.match(name):
            raise ToolDefinitionError(
                f"tool driver name {name!r} must be 1-64 letters, digits, - or _, as in"
                " [drivers.<name>] in nexalware.toml"
            )
        self.name = name
        self.use_only_these_tools = _names("use_only_these_tools", use_only_these_tools)
        self.never_use_these_tools = _names("never_use_these_tools", never_use_these_tools)
        self.ask_before_using = _names("ask_before_using", ask_before_using)
        both = set(self.use_only_these_tools) & set(self.never_use_these_tools)
        if both:
            raise ToolDefinitionError(
                f"Driver({name!r}): {sorted(both)[0]!r} is in both use_only_these_tools and"
                " never_use_these_tools"
            )
        self.always_show_these_tools = _shown_tools(
            f"Driver({name!r})",
            always_show_these_tools,
            self.use_only_these_tools,
            self.never_use_these_tools,
        )
        self.about = _about(f"Driver({name!r})", about)

    def __repr__(self) -> str:
        return f"Driver({self.name!r})"

    def _spec(self) -> pb.DriverTools:
        """The agent's choice of the driver's tools, for the engine."""
        return pb.DriverTools(
            use_only_these_tools=list(self.use_only_these_tools),
            never_use_these_tools=list(self.never_use_these_tools),
            ask_before_using=list(self.ask_before_using),
            always_show_these_tools=list(self.always_show_these_tools),
            about=self.about,
        )
