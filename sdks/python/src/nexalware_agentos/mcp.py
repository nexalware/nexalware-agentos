"""MCP servers: tools other people made, such as GitHub's or Slack's, for your agents.

An MCP server is a program on this computer (``start_command``) or a server on the internet
(``url``). Give it to an agent like any tool; the engine starts or connects to it, asks it which
tools it has and gives those to the model. Every tool asks before it runs unless you name it in
``run_without_asking``. Nothing is downloaded unless you allow it.

Example:
    >>> from nexalware_agentos import MCP, Agent, ask_in_terminal
    >>> notes = MCP("notes", start_command="npx @modelcontextprotocol/server-filesystem ~/notes")
    >>> print(notes.check())
    []
    >>> agent = Agent(tools=[notes], approver=ask_in_terminal)
"""

from __future__ import annotations

import asyncio
import contextlib
import copy
import inspect
import json
import os
import re
import shlex
import sys
import urllib.parse
import webbrowser
from collections.abc import Awaitable, Callable, Mapping, Sequence
from dataclasses import dataclass, field
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from nexalware_agentos._engine import Engine, default_engine, events
from nexalware_agentos._proto import engine_pb2 as pb
from nexalware_agentos._schema import ToolDefinitionError
from nexalware_agentos.errors import NexalwareError
from nexalware_agentos.models import Image

__all__ = [
    "MCP",
    "McpProblem",
    "McpResult",
    "McpTool",
    "McpToolFailed",
    "SignIn",
    "SignInRequest",
    "finish_sign_in",
    "open_in_browser",
    "sign_ins",
]

_NAME = re.compile(r"^[A-Za-z0-9_-]{1,64}$")
_ENV_NAME = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*$")
_PLACEHOLDER = re.compile(r"\$\{(?:env:)?([A-Za-z_][A-Za-z0-9_]*)\}")
_MAX_SECONDS_PER_CALL = 900
_MAX_ABOUT = 500
_INSPECT_TIMEOUT = 120.0
_SIGN_IN_TIMEOUT = 11 * 60.0


class McpProblem(NexalwareError):
    """An MCP server cannot be used; the message says why and how to fix it.

    Attributes:
        problems: Each problem in plain words, with steps.
    """

    def __init__(self, problems: Sequence[str]) -> None:
        super().__init__("\n\n".join(problems), "mcp_problem", "FAILED_PRECONDITION")
        self.problems = list(problems)


class McpToolFailed(NexalwareError):
    """The server ran the tool and says it failed; the message is the server's reason.

    Attributes:
        result: Everything the server returned.
    """

    def __init__(self, result: McpResult) -> None:
        super().__init__(result.text or "the server gave no reason", "mcp_tool_failed", "OK")
        self.result = result


@dataclass(frozen=True)
class McpTool:
    """One tool an MCP server offers.

    Attributes:
        name: The server's own name for it, as ``use_only_these_tools`` and the other lists use it.
        description: What the server says it does.
        parameters: Its arguments, as a JSON Schema.
        offered: The agent gets it, after ``use_only_these_tools`` and ``never_use_these_tools``.
        asks_first: It asks before every call; False for tools in ``run_without_asking``.
        model_name: The name the model sees, ``<server>__<tool>``; empty when not offered.
    """

    name: str
    description: str
    parameters: dict[str, Any]
    offered: bool
    asks_first: bool
    model_name: str


@dataclass(frozen=True)
class McpResult:
    """What a tool returned.

    Attributes:
        text: Its text.
        data: Its structured result, when it gave one; else None.
        images: Its pictures.
        also: Other parts, each described in one line, e.g. a link to a file.
    """

    text: str
    data: Any = None
    images: list[Image] = field(default_factory=list)
    also: list[str] = field(default_factory=list)


@dataclass(frozen=True)
class SignInRequest:
    """A server on the internet needs someone to sign in; show them the link.

    Attributes:
        server: The server's name, e.g. ``"github"``.
        link: Where to sign in. Open it in the person's browser, or send it to them.
        site: The sign-in page's host, e.g. ``"github.com"``, to tell people where they go.
        user: The user who should sign in (``Labels(user=...)``); empty for you, the owner.
        message: Why, in plain words for the person, when the agent asks while it works; show
            it with the link. Empty when the sign-in is needed before the agent starts.
    """

    server: str
    link: str
    site: str
    user: str = ""
    message: str = ""


SignInAsker = Callable[[SignInRequest], "Awaitable[None] | None"]


def open_in_browser(request: SignInRequest) -> None:
    """Show the sign-in link in the terminal and open it in the browser: the default.

    Args:
        request: The server and its link.
    """
    why = f"{request.message}\n" if request.message else ""
    print(
        f"\n{why}Sign in to {request.server} at {request.site}. Opening your browser…\n"
        f"If it does not open, copy this link into it:\n{request.link}\n",
        file=sys.stderr,
        flush=True,
    )
    with contextlib.suppress(webbrowser.Error):
        webbrowser.open(request.link)


@dataclass(frozen=True)
class SignIn:
    """One sign-in the engine keeps; its tokens are never sent to programs.

    Attributes:
        server: The server's name when it was signed in.
        url: The server's address.
        user: Whose account; empty for yours.
        site: The sign-in service's address.
        scope: The permissions given.
        signed_in: When they signed in.
        expires: When the current access token ends, or None; it renews by itself.
    """

    server: str
    url: str
    user: str
    site: str
    scope: str
    signed_in: datetime
    expires: datetime | None


def _when(ms: int) -> datetime:
    """A time in Unix milliseconds."""
    return datetime.fromtimestamp(ms / 1000, tz=UTC)


def sign_ins(engine: Engine | None = None) -> list[SignIn]:
    """List the sign-ins the engine keeps.

    Args:
        engine: A specific engine; the local one by default.

    Returns:
        Every sign-in, by server and user.
    """
    got = (engine or default_engine()).call(
        "ListSignIns", pb.ListSignInsRequest(), pb.ListSignInsResponse, 30
    )
    return [
        SignIn(
            server=s.server,
            url=s.url,
            user=s.user,
            site=s.site,
            scope=s.scope,
            signed_in=_when(s.signed_in_ms),
            expires=_when(s.expires_ms) if s.expires_ms else None,
        )
        for s in got.sign_ins
    ]


def finish_sign_in(address: str, engine: Engine | None = None) -> str:
    """Finish a sign-in that came back to your app's own address.

    Only for apps on a server that set ``sign_in_return_address`` under ``[tools.mcp]`` in
    ``nexalware.toml``: give it the full address the browser came back to, e.g.
    ``request.url`` in your web framework. On one computer the engine does this by itself.

    Args:
        address: The address with its ``state`` and ``code``, or ``error`` when the person said no.
        engine: A specific engine; the local one by default.

    Returns:
        The name of the server signed in to.

    Raises:
        NexalwareError: The sign-in failed or the link was old (``sign_in_failed``).
    """
    query = urllib.parse.parse_qs(urllib.parse.urlsplit(address).query)
    request = pb.FinishSignInRequest(
        state=query.get("state", [""])[0],
        code=query.get("code", [""])[0],
        error=query.get("error", [""])[0],
        iss=query.get("iss", [""])[0],
    )
    got = (engine or default_engine()).call("FinishSignIn", request, pb.FinishSignInResponse, 60)
    return got.server


def _names(setting: str, value: Sequence[str]) -> tuple[str, ...]:
    """Check a list of tool names and return it as a tuple."""
    if isinstance(value, str):
        raise ToolDefinitionError(
            f'{setting} takes a list of tool names, e.g. {setting}=["{value}"]'
        )
    names = tuple(value)
    for name in names:
        if not isinstance(name, str) or not name.strip():
            raise ToolDefinitionError(f"{setting}: tool names must be text, not {name!r}")
    if len(set(names)) != len(names):
        raise ToolDefinitionError(f"{setting} names a tool twice")
    return names


def _shown_tools(
    where: str, shown: Sequence[str], only: Sequence[str], never: Sequence[str]
) -> tuple[str, ...]:
    """Check always_show_these_tools against the tools the agent may use."""
    names = _names("always_show_these_tools", shown)
    for name in names:
        if name in never:
            raise ToolDefinitionError(
                f"{where}: {name!r} is in both always_show_these_tools and never_use_these_tools"
            )
        if only and name not in only:
            raise ToolDefinitionError(
                f"{where}: always_show_these_tools has {name!r}, but use_only_these_tools does"
                " not; add it there too"
            )
    return names


def _about(where: str, about: str) -> str:
    """Check the words that say what a service is for."""
    if not isinstance(about, str):
        raise ToolDefinitionError(f'{where}: about must be text, e.g. about="pages and notes"')
    words = about.strip()
    if len(words.encode()) > _MAX_ABOUT:
        raise ToolDefinitionError(f"{where}: about may be at most {_MAX_ABOUT} characters")
    return words


def _env_names(setting: str, value: Mapping[str, str] | None) -> dict[str, str]:
    """Check a mapping of variable names and return it as a dict."""
    out = dict(value or {})
    for variable, name in out.items():
        if not (isinstance(variable, str) and isinstance(name, str)):
            raise ToolDefinitionError(
                f"{setting} maps names to names, e.g. {{'TOKEN': 'MY_TOKEN'}}"
            )
        if setting == "secrets" and not (_ENV_NAME.match(variable) and _ENV_NAME.match(name)):
            raise ToolDefinitionError(
                f"secrets: {variable!r}: {name!r} must be the names of variables, not their values:"
                " letters, digits and _; the value goes in .env"
            )
    return out


def split_command(command: str) -> list[str]:
    """Split a start command into the program and its arguments, as a terminal would.

    Args:
        command: e.g. ``"npx @modelcontextprotocol/server-filesystem ~/notes"``.

    Returns:
        The program and its arguments.
    """
    if os.name != "nt":
        return shlex.split(command)
    return [
        part[1:-1] if len(part) > 1 and part[0] == part[-1] == '"' else part
        for part in shlex.split(command, posix=False)
    ]


class MCP:
    """An MCP server whose tools agents may use, or your own code may call.

    Give exactly one of ``start_command`` and ``url``. Keys are never written in code: name the
    variables in ``.env`` that hold them, with ``secrets`` for a program and ``headers`` for a
    server on the internet.

    Args:
        name: A short name, e.g. ``"github"``; the model sees its tools as ``github__<tool>``.
        start_command: A program on this computer, as you would type it in a terminal, e.g.
            ``"npx @modelcontextprotocol/server-filesystem ~/notes"``; or a list of its parts.
            It starts in the agent's starting folder.
        url: A server on the internet, e.g. ``"https://api.githubcopilot.com/mcp/"``.
        secrets: For a program: the variable the server reads, to the variable in ``.env`` that
            holds it, e.g. ``{"GITHUB_PERSONAL_ACCESS_TOKEN": "GITHUB_TOKEN"}``. Any number.
        headers: For a server on the internet: each header, with ``{NAME}`` where the value of
            ``NAME`` from ``.env`` goes, e.g. ``{"Authorization": "Bearer {GITHUB_TOKEN}"}``.
        use_only_these_tools: Give the agent only these of the server's tools.
        never_use_these_tools: Never give the agent these; the model does not even see them.
        always_show_these_tools: Give the model these from the start; it finds the other tools
            when it needs them. For tools nearly every request uses.
        about: What it is for, in a few words, e.g. ``"hosts our websites"``, so the model knows
            when to look here. Empty uses the server's own description.
        run_without_asking: These run without asking; every other tool asks first.
        each_user_has_own_account: Each user of your app (``Labels(user=...)``) uses their own
            account: keys come only from that user's ``user_secrets`` or their own sign-in, never
            from ``.env``. On by default; ``False`` shares one account, or the keys in ``.env``,
            with everyone.
        download_if_missing: Let ``npx``, ``uvx`` and ``docker`` download what the command
            needs. Off by default: nothing is downloaded unless someone asks.
        seconds_per_call: How long one call may take; 60 by default, at most 900.
        sign_in_app_id: For services that do not let apps register themselves: the variable in
            ``.env`` with the id of the app you registered with them.
        sign_in_app_secret: The variable in ``.env`` with that app's secret.
        sign_in_permissions: What signing in asks the person to allow, e.g. ``["repo"]`` for
            GitHub or ``["channels:read", "chat:write"]`` for Slack (OAuth scopes). Ask only for
            what your agent needs. Empty asks for what the server says it needs.
        engine: A specific engine; the local one by default.

    Raises:
        ToolDefinitionError: A setting is wrong, with what to change.
    """

    def __init__(
        self,
        name: str,
        *,
        start_command: str | Sequence[str] | None = None,
        url: str | None = None,
        secrets: Mapping[str, str] | None = None,
        headers: Mapping[str, str] | None = None,
        use_only_these_tools: Sequence[str] = (),
        never_use_these_tools: Sequence[str] = (),
        always_show_these_tools: Sequence[str] = (),
        about: str = "",
        run_without_asking: Sequence[str] = (),
        each_user_has_own_account: bool = True,
        download_if_missing: bool = False,
        seconds_per_call: float | None = None,
        sign_in_app_id: str | None = None,
        sign_in_app_secret: str | None = None,
        sign_in_permissions: Sequence[str] = (),
        engine: Engine | None = None,
    ) -> None:
        if not _NAME.match(name):
            raise ToolDefinitionError(
                f"MCP server name {name!r} must be 1-64 letters, digits, - or _, e.g. 'github'"
            )
        if (start_command is None) == (url is None):
            raise ToolDefinitionError(
                f"MCP({name!r}): give either start_command (a program on this computer) or url"
                " (a server on the internet)"
            )
        command = split_command(start_command) if isinstance(start_command, str) else start_command
        self.name = name
        self.start_command: tuple[str, ...] = tuple(command or ())
        if start_command is not None and not self.start_command:
            raise ToolDefinitionError(f"MCP({name!r}): start_command is empty")
        self.url = url or ""
        self.secrets = _env_names("secrets", secrets)
        self.headers = _env_names("headers", headers)
        if self.url and self.secrets:
            raise ToolDefinitionError(
                f"MCP({name!r}): secrets are for programs on this computer; a server on the"
                ' internet gets its keys with headers, e.g. {"Authorization": "Bearer {TOKEN}"}'
            )
        if self.start_command and self.headers:
            raise ToolDefinitionError(
                f"MCP({name!r}): headers are for servers on the internet; a program gets its keys"
                " with secrets"
            )
        self.use_only_these_tools = _names("use_only_these_tools", use_only_these_tools)
        self.never_use_these_tools = _names("never_use_these_tools", never_use_these_tools)
        self.run_without_asking = _names("run_without_asking", run_without_asking)
        both = set(self.use_only_these_tools) & set(self.never_use_these_tools)
        if both:
            raise ToolDefinitionError(
                f"MCP({name!r}): {sorted(both)[0]!r} is in both use_only_these_tools and"
                " never_use_these_tools"
            )
        self.always_show_these_tools = _shown_tools(
            f"MCP({name!r})",
            always_show_these_tools,
            self.use_only_these_tools,
            self.never_use_these_tools,
        )
        self.about = _about(f"MCP({name!r})", about)
        if seconds_per_call is not None and not 1 <= seconds_per_call <= _MAX_SECONDS_PER_CALL:
            raise ToolDefinitionError(
                f"seconds_per_call must be between 1 and {_MAX_SECONDS_PER_CALL}"
            )
        if (sign_in_app_id is None) != (sign_in_app_secret is None):
            raise ToolDefinitionError("give sign_in_app_id and sign_in_app_secret together")
        for setting in (sign_in_app_id, sign_in_app_secret):
            if setting is not None and not _ENV_NAME.match(setting):
                raise ToolDefinitionError(
                    f"{setting!r} must be the name of a variable in .env, not its value"
                )
        if isinstance(sign_in_permissions, str):
            raise ToolDefinitionError(
                f'sign_in_permissions must be a list, e.g. ["{sign_in_permissions}"]'
            )
        for permission in sign_in_permissions:
            if not permission or any(c in permission for c in ' \t\n,"'):
                raise ToolDefinitionError(
                    f"sign_in_permissions: {permission!r} is not one permission; give each as"
                    ' its own name, e.g. ["repo", "read:org"]'
                )
        if sign_in_permissions and not self.url:
            raise ToolDefinitionError(
                "sign_in_permissions are for servers on the internet that you sign in to"
            )
        self.sign_in_permissions = tuple(dict.fromkeys(sign_in_permissions))
        self.each_user_has_own_account = each_user_has_own_account
        self.download_if_missing = download_if_missing
        self.seconds_per_call = seconds_per_call
        self.sign_in_app_id = sign_in_app_id or ""
        self.sign_in_app_secret = sign_in_app_secret or ""
        self._engine = engine
        self._user = ""
        self._user_secrets: dict[str, str] = {}

    def __repr__(self) -> str:
        where = (
            f"url={self.url!r}" if self.url else f"start_command={' '.join(self.start_command)!r}"
        )
        user = f", user={self._user!r}" if self._user else ""
        return f"MCP({self.name!r}, {where}{user})"

    @classmethod
    def load(
        cls,
        path: str | os.PathLike[str] = "mcp.json",
        *,
        each_user_has_own_account: bool = True,
    ) -> list[MCP]:
        """Read the servers of an ``mcp.json`` file, as Claude Desktop, Cursor and VS Code use.

        Values typed into the file's ``env`` and ``headers`` are never used, so keys are not
        kept in it: each ``env`` name is read from ``.env`` instead, and ``${NAME}`` in a header
        is filled in from ``.env``. A header without one is read from ``.env`` under the
        header's name, e.g. ``X-Api-Key`` from ``X_API_KEY``, and ``Bearer ...`` from
        ``<SERVER>_TOKEN``. Servers with ``"disabled": true`` are left out.

        Args:
            path: The file; ``mcp.json`` in this folder by default.
            each_user_has_own_account: As for :class:`MCP`. ``False`` shares the keys in ``.env``
                with everyone, e.g. for a program only you use.

        Returns:
            One :class:`MCP` per server, every tool asking first; pass them to ``Agent(tools=...)``.

        Raises:
            ToolDefinitionError: The file or a server in it cannot be used, with what to change.
        """
        source = Path(path)
        try:
            raw = json.loads(source.read_text(encoding="utf-8"))
        except FileNotFoundError:
            raise ToolDefinitionError(f"there is no {source} file here") from None
        except json.JSONDecodeError as err:
            raise ToolDefinitionError(f"{source} is not valid JSON: {err}") from None
        servers = raw.get("mcpServers", raw.get("servers")) if isinstance(raw, dict) else None
        if not isinstance(servers, dict):
            raise ToolDefinitionError(f'{source} must have "mcpServers": {{"name": {{...}}}}')
        out = []
        for name, entry in servers.items():
            if not isinstance(entry, dict):
                raise ToolDefinitionError(f"{source}: {name!r} must be an object")
            if entry.get("disabled"):
                continue
            out.append(cls._from_entry(str(source), name, entry, each_user_has_own_account))
        return out

    @classmethod
    def _from_entry(cls, source: str, name: str, entry: dict[str, Any], own: bool) -> MCP:
        """Make one server from its entry in an mcp.json file."""
        kind = entry.get("type", "")
        if kind == "sse":
            raise ToolDefinitionError(
                f"{source}: {name!r} uses the old SSE transport, which is not supported; ask its"
                " makers for its Streamable HTTP address (it often ends in /mcp)"
            )
        if "url" in entry:
            headers = {}
            for header, value in dict(entry.get("headers") or {}).items():
                headers[header] = _header_template(name, header, str(value))
            return cls(name, url=str(entry["url"]), headers=headers, each_user_has_own_account=own)
        if "command" not in entry:
            raise ToolDefinitionError(f"{source}: {name!r} needs a command or a url")
        command = [str(entry["command"]), *(str(a) for a in entry.get("args") or ())]
        secrets = {variable: variable for variable in dict(entry.get("env") or {})}
        return cls(name, start_command=command, secrets=secrets, each_user_has_own_account=own)

    def for_user(self, user: str, user_secrets: Mapping[str, str] | None = None) -> MCP:
        """The same server for one user of your app, e.g. for :meth:`call` with their account.

        Args:
            user: The user's id in your app.
            user_secrets: Their keys, by name in ``secrets`` and ``headers``, kept only in memory.

        Returns:
            A copy for that user.
        """
        other = copy.copy(self)
        other._user = user
        other._user_secrets = dict(user_secrets or {})
        return other

    def check(self) -> list[str]:
        """Check the program, its download, the keys, the connection and the tool lists.

        A server that needs someone to sign in first is not a problem: agents ask for it the
        first time they use it, and :meth:`sign_in` does it now.

        Returns:
            Each problem in plain words with steps to fix it; empty when the server is ready.
        """
        return list(self._inspect().problems)

    def tools(self) -> list[McpTool]:
        """List every tool the server offers, whether the agent gets it and whether it asks.

        Raises:
            McpProblem: The server cannot be reached, with steps to fix it.
        """
        got = self._inspect()
        if got.sign_in_needed and got.problems:
            raise McpProblem(got.problems)
        if got.sign_in_needed:
            raise McpProblem([got.sign_in_needed + " In Python: server.sign_in()."])
        if not got.tools and got.problems:
            raise McpProblem(got.problems)
        return [
            McpTool(
                name=t.name,
                description=t.description,
                parameters=json.loads(t.parameters_json) if t.parameters_json else {},
                offered=t.offered,
                asks_first=t.asks_first,
                model_name=t.model_name,
            )
            for t in got.tools
        ]

    def call(self, tool: str, /, **arguments: Any) -> McpResult:
        """Call one of the server's tools from your own code, with no agent and no model.

        It does not ask anyone first: your code chose the call. Tools in
        ``never_use_these_tools``, or left out by ``use_only_these_tools``, are refused.

        Args:
            tool: The server's own name for the tool, e.g. ``"list_issues"``.
            **arguments: Its arguments, e.g. ``owner="nexalware"``.

        Returns:
            What the tool returned.

        Raises:
            McpToolFailed: The server says the call failed.
            NexalwareError: The call could not be made, e.g. ``mcp_tool_not_offered``.
        """
        request = pb.CallMcpToolRequest(
            target=self._target(), tool=tool, arguments_json=json.dumps(arguments)
        )
        timeout = (self.seconds_per_call or 60) + _INSPECT_TIMEOUT
        got = self._engine_or_default().call(
            "CallMcpTool", request, pb.CallMcpToolResponse, timeout
        )
        result = McpResult(
            text=got.text,
            data=json.loads(got.structured_json) if got.structured_json else None,
            images=[Image(i.data, i.media_type) for i in got.images],
            also=list(got.also),
        )
        if got.failed:
            raise McpToolFailed(result)
        return result

    def sign_in(self, ask_to_sign_in: SignInAsker = open_in_browser) -> bool:
        """Sign in to this server now, rather than when an agent first uses it.

        Waits up to 10 minutes for the person. For one user of your app, use
        ``server.for_user("ada").sign_in(...)``.

        Args:
            ask_to_sign_in: Shows the link to the person; by default the terminal and browser.

        Returns:
            True when someone signed in now, False when they already were.

        Raises:
            NexalwareError: Nobody signed in in time, or the server cannot be signed in to.
        """
        if not self.url:
            raise ToolDefinitionError(
                f"{self.name} is a program on this computer; programs get keys with secrets"
            )
        request = pb.SignInMcpRequest(target=self._target())
        call = self._engine_or_default().stream(
            "SignInMcp", request, pb.SignInMcpEvent, _SIGN_IN_TIMEOUT
        )
        for event in events(call):
            if event.HasField("ask"):
                outcome = ask_to_sign_in(_sign_in_request(event.ask))
                if inspect.isawaitable(outcome):
                    asyncio.run(_wait(outcome))
            elif event.HasField("done"):
                return not event.done.already
        return False

    def sign_out(self, *, all_users: bool = False) -> int:
        """Remove a sign-in to this server: yours, a :meth:`for_user` user's, or everyone's.

        Args:
            all_users: Remove every user's sign-in to this server.

        Returns:
            How many sign-ins were removed.
        """
        request = pb.SignOutRequest(
            server=self.url or self.name, user=self._user, all_users=all_users
        )
        got = self._engine_or_default().call("SignOut", request, pb.SignOutResponse, 30)
        return got.removed

    def _inspect(self) -> pb.InspectMcpServerResponse:
        """Ask the engine about the server."""
        request = pb.InspectMcpServerRequest(target=self._target())
        return self._engine_or_default().call(
            "InspectMcpServer", request, pb.InspectMcpServerResponse, _INSPECT_TIMEOUT
        )

    def _engine_or_default(self) -> Engine:
        """The engine to ask."""
        return self._engine or default_engine()

    def _target(self) -> pb.McpTarget:
        """The server as this program uses it, for the engine."""
        return pb.McpTarget(
            name=self.name,
            server=self._spec(),
            folder=os.getcwd(),
            user=self._user,
            user_secrets=self._user_secrets,
        )

    def _spec(self) -> pb.McpServer:
        """The server's settings, for the engine."""
        spec = pb.McpServer(
            start_command=list(self.start_command),
            url=self.url,
            secrets=self.secrets,
            headers=self.headers,
            use_only_these_tools=list(self.use_only_these_tools),
            never_use_these_tools=list(self.never_use_these_tools),
            always_show_these_tools=list(self.always_show_these_tools),
            about=self.about,
            run_without_asking=list(self.run_without_asking),
            one_account_for_everyone=not self.each_user_has_own_account,
            download_if_missing=self.download_if_missing,
            sign_in_app_id=self.sign_in_app_id,
            sign_in_app_secret=self.sign_in_app_secret,
            sign_in_permissions=list(self.sign_in_permissions),
        )
        if self.seconds_per_call is not None:
            spec.seconds_per_call = self.seconds_per_call
        return spec


def _header_template(server: str, header: str, value: str) -> str:
    """Turn a header from an mcp.json file into one read from .env, never using a typed value."""
    if _PLACEHOLDER.search(value):
        return _PLACEHOLDER.sub(r"{\1}", value)
    if value.lower().startswith("bearer "):
        return "Bearer {" + re.sub(r"[^A-Za-z0-9_]", "_", server).upper() + "_TOKEN}"
    return "{" + re.sub(r"[^A-Za-z0-9_]", "_", header).upper() + "}"


def _sign_in_request(event: pb.SignInRequired) -> SignInRequest:
    """A sign-in event as the SDK shows it."""
    return SignInRequest(
        server=event.server,
        link=event.link,
        site=event.site,
        user=event.user,
        message=event.message,
    )


async def _wait(awaitable: Awaitable[None]) -> None:
    """Wait for an awaitable from a plain function."""
    await awaitable
