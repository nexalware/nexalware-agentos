# ADR 0008: Built-in tools, MCP and permissions

**Status:** Accepted; T1 and T4 built. T2 is replaced by [ADR 0009](0009-agents-that-use-the-computer.md), T3 by [ADR 0010](0010-mcp-servers.md)
**Date:** 2026-12-03

## In plain words

An agent is only as useful as what it can do. AgentOS gives agents abilities in four ways:
- **Your own functions.** Any function in your code becomes a tool ([ADR 0004](0004-agents-and-tools.md)).
- **A built-in toolbox.** Ready-made tools that most agents need: search the web, read web pages, read and write files, run commands, take screenshots. You add the ones you want with one line.
- **MCP servers.** Thousands of existing tool servers (GitHub, Slack, databases and more) plug in from `nexalware.toml`, with no code.
- **Tool drivers.** Tools written in any language, as separate programs ([ADR 0005](0005-kernel-and-extensibility.md)).

Every tool says what it can touch: files, the network, the screen, or commands. Nothing is on unless you add it. File tools only see the folders you name. Anything that changes something, runs a command or looks at the screen asks for permission first, unless you, the owner, decide otherwise.

## Context

ADR 0004 runs the developer's own tools in the developer's process. That is right for business logic, but every developer would otherwise write the same common tools again, often without the safety checks: a file tool that can read the whole disk, a fetch tool that can reach the local network, a command tool with no limit.

## Decision

### 1. The built-in tools run in the engine

They are written once, in Go, so every SDK gets the same tools with the same checks. The SDK only names them:

```python
from nexalware_agentos import Agent, toolbox

agent = Agent(
    model="nexalware/standard",
    tools=[
        toolbox.web_search,
        toolbox.web_fetch,
        toolbox.files("~/notes", write=True),
        toolbox.screenshot,
        check_order,
    ],
)
```

A built-in tool appears in the agent spec as `{"builtin": "files", "settings": {...}}`. The engine runs it inside the same `RunAgent` stream; the SDK never sees its calls, except for approvals.

### 2. The first toolbox

| Tool | What it does | Touches | Asks first by default |
|---|---|---|---|
| `web_search` | Searches the web and returns titles, links and snippets | network | no |
| `web_fetch` | Reads a web page as plain text | network | no |
| `files` | `read_file`, `list_folder`, `find_files`, `search_text`; with `write=True` also `write_file`, `edit_file`, `make_folder` | files | writes only |
| `run_command` | Runs a command in a chosen folder, with a timeout and an output limit | commands | yes, always |
| `screenshot` | Takes a picture of the screen and gives it to the model | screen | yes |
| `clock` | The current date, time and time zone | nothing | no |

**Rules for each:**
- **web_search** uses a search provider the owner chooses, with the owner's key in `.env`, e.g. `[tools.web_search] provider = "brave"`, `api_key_env = "BRAVE_API_KEY"`. With no provider set, the tool says so plainly to the owner. The choice of providers is made when it is built, after comparing free tiers and terms.
- **web_fetch** allows only `http` and `https`, refuses addresses inside private networks (no SSRF), follows at most 5 redirects, checks every redirect the same way, and returns at most 100,000 characters.
- **files** works only inside the listed folders. Paths are resolved before use, so `..` and links cannot escape. Hidden secrets files (`.env`, keys) are refused unless named explicitly. Reads and writes have size limits. Deleting is not offered in v1.
- **run_command** runs without a shell by default (the program and its arguments, not a command line), in a listed folder, with a clean environment that holds no keys. It is not sandboxed in v1, and the docs say so where it is added.
- **screenshot** works on macOS, Windows and Linux (X11 and Wayland where a capture tool is present). It is resized before sending. The owner is reminded that the picture goes to the model provider.

More tools come later in the same way: an HTTP request tool for APIs, a browser tool, email and calendar. Until then they are available through MCP.

### 3. MCP servers

The engine is an MCP client. Servers are declared by the owner:

```toml
[tools.mcp.github]
command = ["github-mcp-server", "stdio"]
secrets = ["GITHUB_TOKEN"]

[tools.mcp.docs]
url = "https://mcp.example.com/mcp"
token_env = "DOCS_MCP_TOKEN"
```

```python
agent = Agent(tools=[tools.mcp("github", only=["list_issues", "create_issue"])])
```

- Local servers run as child processes in a clean environment with only their listed secrets, supervised like drivers. Remote servers use HTTP with TLS.
- Their tools are named `<server>.<tool>`, so two servers cannot clash.
- **MCP tools ask first by default.** A server's own "read-only" hints are not trusted; the owner can mark tools that may run without asking.
- Tool descriptions from a server are shown to the model as data, and a server that changes its tool list mid-run is ignored until the next run.

### 4. Permissions

Every tool, built-in, MCP, driver or the developer's own, declares what it touches: `files`, `network`, `screen`, `commands`, `money`, `messages` (sends to people), or nothing.

**Who decides:**
- **The developer** chooses which tools an agent has and can make a tool ask first (`requires_approval=True`).
- **The owner** has the last word in `nexalware.toml`, without changing code:

```toml
[tools.permissions]
ask_first = ["commands", "screen", "money", "messages"]
never = []
```

- A tool whose effects are listed in `never` is refused before the run starts, with a clear message.

**How asking works:** the engine sends `ApprovalRequired` with the tool, its arguments and why it needs permission. The developer's `approver` decides; with no approver, the answer is no. A person can approve once or for the rest of the run.

### 5. What it needs from ADR 0004

Nothing changes in the agent loop: built-in and MCP tools are tool calls like any other, with the same argument checks, deadlines, limits, logs and approvals. Their results are wrapped as data, never as instructions.

### Phases

| Phase | What |
|---|---|
| T1 | `files`, `web_fetch`, `clock` and the permission settings |
| T2 | `web_search`, `screenshot`, `run_command` |
| T3 | MCP client: local and remote servers |
| T4 | Tool drivers with the driver kit |

T1 comes right after Agent v0.

**As built (T1).** The `tools` module owns `[tools]` and builds built-ins in `internal/modules/tools`. Each folder of `files` is opened with `os.Root`, so the operating system refuses any path, `..` or link that leaves it, even if a file is swapped between check and use; writes go to a temporary file that is renamed over the target. `web_fetch` checks the address at connect time in the dialer, after the name is resolved, so a name that points at a private address, or a redirect to one, is refused; the environment's proxy is not used. The owner's `never` and `ask_first` apply to every tool by what it touches: a built-in's `touches`, or a developer tool's `effects`. A built-in tool that changes something is written to the action log like any sensitive tool. The SDK names built-ins as `{"builtin": {"name", "settings_json"}}`; relative folders are made absolute from where the program runs.

**As built (T4).** A tool driver is `kind = "tool"` under `[drivers.<name>]`, started and supervised like a model driver. The driver protocol gains `KIND_TOOL` and `ToolDriverService`: `ListTools` returns `DriverTool`s (name, description, parameters as JSON Schema, `touches`, `changes`, `asks_first`, `seconds_per_call`), and `CallTool` takes the arguments, the run's user and a call id that stays the same across tries, and returns text or a failure the model reads. The tools module serves tool drivers. An agent names one with `ToolSpec.driver` (`DriverTools`: `use_only_these_tools`, `never_use_these_tools`, `ask_before_using`); its tools are listed at the start of each run, checked (names, descriptions, what they touch, schemas), and reach the model as `<driver>__<tool>`. What a tool touches goes through the owner's `never` and `ask_first` like every other tool, and a tool that changes something is written to the action log. A run waits up to 20 seconds for a driver that is still starting. The Go driver kit has `driverkit.MainTools` with a `ToolDriver` (`Tools`, `Call`) and `driverkit.Failed` for reasons the model may see; any other error reaches the model only as "the tool failed". `nexalware agentos driver new <name> -kind tool` writes a working project, and `driver test -kind tool` checks the tool list, an unknown tool and one call of a tool that changes and touches nothing. Python: `Driver("weather", ...)` in `Agent(tools=[...])`. Tests run a real driver built with the kit, from Go and from Python.

## Consequences

- Agents are useful on day one, with safe tools that work the same from every SDK.
- The engine now reads files, fetches pages and runs commands for agents, so its tests must cover every escape: paths, links, redirects, private addresses, large outputs and timeouts.
- The engine gains settings sections `[tools.*]`, hot-reloaded and validated like `[models]`.
- `run_command` and drivers are not sandboxed in v1. That is stated wherever they are turned on.
