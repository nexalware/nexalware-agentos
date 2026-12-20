from __future__ import annotations

import json
import sys
import urllib.request
from collections.abc import Iterator
from pathlib import Path

import fake_sign_in_server
import pytest

from nexalware_agentos import (
    MCP,
    Agent,
    ApprovalRequest,
    Engine,
    Labels,
    McpProblem,
    McpToolFailed,
    NexalwareError,
    SignInRequest,
    ToolDefinitionError,
    sign_ins,
)

MODEL = "fake/echo-2026"
SERVER = str(Path(__file__).with_name("fake_mcp_server.py"))
pytestmark = pytest.mark.filterwarnings("ignore::nexalware_agentos.AgentAdvice")


def notes(engine: Engine, **settings: object) -> MCP:
    """The test server, started with this Python."""
    return MCP("notes", start_command=[sys.executable, SERVER], engine=engine, **settings)  # type: ignore[arg-type]


def calls(*pairs: tuple[str, dict[str, object]]) -> str:
    """Script the fake model to ask for these tool calls."""
    return "call:" + json.dumps([list(p) for p in pairs])


def test_tools_lists_what_the_server_offers_and_what_asks(engine: Engine) -> None:
    server = notes(engine, never_use_these_tools=["delete"], run_without_asking=["search"])
    tools = {t.name: t for t in server.tools()}
    assert list(tools) == ["search", "delete", "where", "token", "broken"]
    search, delete = tools["search"], tools["delete"]
    assert (search.model_name, search.offered, search.asks_first) == ("notes__search", True, False)
    assert search.description == "The search tool."
    assert search.parameters["properties"] == {"q": {"type": "string"}}
    assert (delete.model_name, delete.offered) == ("", False)


def test_check_explains_problems_with_steps(engine: Engine) -> None:
    assert notes(engine).check() == []
    (typo,) = notes(engine, run_without_asking=["serch"]).check()
    assert 'has no tool "serch"' in typo
    missing = MCP("gone", start_command="no-such-mcp-program --flag", engine=engine)
    (problem,) = missing.check()
    assert "  1. " in problem
    with pytest.raises(McpProblem) as raised:
        missing.tools()
    assert raised.value.problems == [problem]


def test_call_runs_a_tool_from_code(engine: Engine) -> None:
    server = notes(
        engine,
        never_use_these_tools=["delete"],
        secrets={"TOKEN": "FAKE_KEY"},
        each_user_has_own_account=False,
    )
    found = server.call("search", q="rice")
    assert (found.text, found.data) == ("found rice", {"hits": 1})
    assert server.call("token").text == "test"
    with pytest.raises(McpToolFailed, match="the note is locked"):
        server.call("broken")
    with pytest.raises(NexalwareError) as refused:
        server.call("delete", q="rice")
    assert refused.value.code == "mcp_tool_not_offered"


def test_each_user_brings_their_own_keys(engine: Engine) -> None:
    server = notes(engine, secrets={"TOKEN": "GITHUB_TOKEN"})
    ada = server.for_user("ada", {"GITHUB_TOKEN": "ada-token"})
    assert ada.call("token").text == "ada-token"
    (problem,) = server.check()
    assert "user_secrets" in problem
    assert "ada" in repr(ada) and "ada" not in repr(server)


def test_an_agent_uses_the_server_in_its_starting_folder(engine: Engine, tmp_path: Path) -> None:
    folder = tmp_path / "project"
    folder.mkdir()
    asked: list[ApprovalRequest] = []

    def person(request: ApprovalRequest) -> bool:
        asked.append(request)
        return True

    server = notes(
        engine,
        run_without_asking=["search", "where", "token"],
        secrets={"TOKEN": "TEAM_TOKEN"},
    )
    agent = Agent(MODEL, tools=[server], start_in_folder=folder, approver=person, engine=engine)
    reply = agent.run(
        calls(
            ("notes__search", {"q": "rice"}),
            ("notes__where", {}),
            ("notes__token", {}),
            ("notes__delete", {"q": "rice"}),
        ),
        user_secrets={"TEAM_TOKEN": "bo-token"},
    )
    assert "found rice" in reply.text and "deleted rice" in reply.text
    assert str(folder.resolve()) in reply.text.replace("\\\\", "\\")
    assert "bo-token" in reply.text
    assert [a.tool for a in asked] == ["notes__delete"]


def test_settings_are_checked_in_plain_words(engine: Engine, tmp_path: Path) -> None:
    with pytest.raises(ToolDefinitionError, match="either start_command"):
        MCP("x")
    with pytest.raises(ToolDefinitionError, match="either start_command"):
        MCP("x", start_command="a", url="https://example.com")
    with pytest.raises(ToolDefinitionError, match=r'run_without_asking=\["search"\]'):
        MCP("x", url="https://example.com", run_without_asking="search")
    with pytest.raises(ToolDefinitionError, match="names of variables"):
        MCP("x", start_command="a", secrets={"TOKEN": "ghp_abc-123"})
    with pytest.raises(ToolDefinitionError, match="headers"):
        MCP("x", url="https://example.com", secrets={"TOKEN": "TOKEN"})
    with pytest.raises(ToolDefinitionError, match="both"):
        MCP("x", url="https://e.com", use_only_these_tools=["a"], never_use_these_tools=["a"])
    with pytest.raises(ToolDefinitionError, match="must be a list"):
        MCP("x", url="https://e.com", sign_in_permissions="repo")
    with pytest.raises(ToolDefinitionError, match="not one permission"):
        MCP("x", url="https://e.com", sign_in_permissions=["repo read:org"])
    with pytest.raises(ToolDefinitionError, match="servers on the internet"):
        MCP("x", start_command="a", sign_in_permissions=["repo"])
    slack = MCP("x", url="https://e.com", sign_in_permissions=["chat:write", "chat:write"])
    assert list(slack._spec().sign_in_permissions) == ["chat:write"]
    with pytest.raises(ToolDefinitionError, match="named 'notes'"):
        Agent(MODEL, tools=[notes(engine), notes(engine)], engine=engine)
    with pytest.raises(ValueError, match="not a folder"):
        Agent(MODEL, start_in_folder=tmp_path / "missing", engine=engine)
    assert MCP("x", start_command='npx "my server" ~/notes').start_command == (
        "npx",
        "my server",
        "~/notes",
    )


def test_load_reads_mcp_json_without_using_typed_keys(tmp_path: Path) -> None:
    file = tmp_path / "mcp.json"
    file.write_text(
        json.dumps(
            {
                "mcpServers": {
                    "github": {
                        "command": "npx",
                        "args": ["-y", "@modelcontextprotocol/server-github"],
                        "env": {"GITHUB_PERSONAL_ACCESS_TOKEN": "ghp_typed_in_the_file"},
                    },
                    "remote": {
                        "type": "http",
                        "url": "https://example.com/mcp",
                        "headers": {
                            "Authorization": "Bearer ghp_typed",
                            "X-Api-Key": "abc",
                            "X-Team": "${TEAM_KEY}",
                        },
                    },
                    "off": {"command": "x", "disabled": True},
                }
            }
        )
    )
    github, remote = MCP.load(file)
    assert github.each_user_has_own_account and remote.each_user_has_own_account
    shared = MCP.load(file, each_user_has_own_account=False)
    assert [server.each_user_has_own_account for server in shared] == [False, False]
    assert github.start_command == ("npx", "-y", "@modelcontextprotocol/server-github")
    assert github.secrets == {"GITHUB_PERSONAL_ACCESS_TOKEN": "GITHUB_PERSONAL_ACCESS_TOKEN"}
    assert remote.headers == {
        "Authorization": "Bearer {REMOTE_TOKEN}",
        "X-Api-Key": "{X_API_KEY}",
        "X-Team": "{TEAM_KEY}",
    }
    file.write_text(
        json.dumps({"mcpServers": {"old": {"type": "sse", "url": "https://e.com/sse"}}})
    )
    with pytest.raises(ToolDefinitionError, match="Streamable HTTP"):
        MCP.load(file)


@pytest.fixture
def hub() -> Iterator[str]:
    """A fake MCP server on the internet that needs a sign-in."""
    address, server = fake_sign_in_server.start()
    yield address
    server.shutdown()


def click(request: SignInRequest) -> None:
    """Act as the person: open the link and sign in, following it back to the engine's page."""
    assert request.link.startswith("http://127.0.0.1:")
    browser = urllib.request.build_opener()
    with browser.open(request.link + "&login=ada", timeout=10) as page:
        assert "You are signed in to" in page.read().decode()


def test_an_agent_asks_the_person_to_sign_in_once(engine: Engine, hub: str) -> None:
    hub_server = MCP("hub", url=hub, run_without_asking=["whoami"], engine=engine)
    (problem,) = hub_server.check()
    assert 'hub.for_user("me")' in problem and "each_user_has_own_account=False" in problem
    server = hub_server.for_user("me")
    assert server.check() == []
    with pytest.raises(McpProblem, match="sign in"):
        server.tools()
    asked: list[SignInRequest] = []

    def person(request: SignInRequest) -> None:
        asked.append(request)
        click(request)

    agent = Agent(MODEL, tools=[hub_server], ask_to_sign_in=person, engine=engine)
    reply = agent.run(calls(("hub__whoami", {})), labels=Labels(user="me"))
    assert "signed in as ada" in reply.text
    assert [(a.server, a.site) for a in asked] == [("hub", hub.split("/")[2])]
    assert asked[0].message.startswith("To do this I need you to sign in to Hub.")
    assert server.call("whoami").text == "signed in as ada"
    assert server.sign_in(ask_to_sign_in=person) is False
    (kept,) = [s for s in sign_ins(engine) if s.url == hub]
    assert (kept.server, kept.user) == ("hub", "me")
    assert server.sign_out() == 1
    assert server.sign_in(ask_to_sign_in=person) is True
    assert len(asked) == 2
