# ADR 0010: MCP servers

**Status:** Accepted; steps 1 to 5 built
**Date:** 2026-12-04
**Replaces:** section 3 and phase T3 of [ADR 0008](0008-built-in-tools-and-permissions.md)

## In plain words

An MCP server is a small program that offers tools, such as "list GitHub issues" or "post in Slack". Thousands exist. With this change, a developer connects **any** of them to an agent in one line, and the engine does the rest:

```python
from nexalware_agentos import Agent, MCP

files  = MCP("files", start_command="npx @modelcontextprotocol/server-filesystem ~/notes")
github = MCP("github", url="https://api.githubcopilot.com/mcp/")

agent = Agent(tools=[files, github])
```

```
 your code          engine                          MCP server
 ─────────          ──────                          ──────────
 MCP("github") ──▶  1. starts it or connects ──────▶
                    2. "what tools do you have?" ─▶ "list_issues, add_labels, …"
                    3. gives those tools to the model
 agent.run(...) ─▶  4. model: "call list_issues"
                    5. asks the person, if needed
                    6. sends the call ────────────▶ (does the work)
                    7. result back to the model ◀──
```

Safe by default: the agent gets every tool of the server, and every tool asks before it runs. People sign in with their own accounts in the browser; nobody copies tokens. Nothing is downloaded unless someone asks.

The example [`examples/voice-github-slack-agent`](../../examples/voice-github-slack-agent) is written against this design.

## Context

ADR 0008 put MCP servers in `nexalware.toml`. Since then the user set three rules: settings live in code first and the TOML file is only the owner's backstop; names must read plainly to beginners; and nothing is downloaded or installed unless someone asks. Talking it through also showed that most people never handle tokens, so signing in with an account has to be built in, and that one developer's app may serve thousands of people, each with their own GitHub or Slack account.

## Decision

### 1. One class for any server

`MCP(name, ...)`, imported from `nexalware_agentos`, works with every MCP server. There is no list of known servers: a server is either a program on this computer or an address on the internet.

| Setting | Meaning |
|---|---|
| `start_command="npx pkg ~/notes"` | A program on this computer. The engine starts it (no shell; `~` is the home folder) in the agent's starting folder and talks to it over stdin and stdout. |
| `url="https://…"` | A server on the internet (Streamable HTTP). Only `https`, except `http` on this computer. |
| `MCP.load("mcp.json")` | The standard `{"mcpServers": {...}}` file that Claude Desktop, Cursor and VS Code use, so a README's snippet works as it is. Values typed into its `env` or `headers` are never used: their names are read from `.env` instead, with steps when one is missing. |

### 2. Keys

| Setting | For |
|---|---|
| `secrets={"SERVER_NAME": "NAME_IN_ENV"}` | A program: each is passed to it as an environment variable, read from `.env`. |
| `headers={"Authorization": "Bearer {NAME_IN_ENV}"}` | A server on the internet: `{NAME}` is filled in from `.env`. |

Any number of keys. Values never appear in code, logs, errors, the model's messages or the action log. A program gets a clean environment: the variables the computer needs to run programs (such as `PATH`, `HOME`, and on Windows `SystemRoot`), and only its own secrets; never the engine's other keys.

### 3. Signing in with an account (OAuth)

When a server on the internet answers that it needs a sign-in, the engine follows the MCP authorization standard: it finds the server's sign-in service, registers itself when the service allows it, and builds a sign-in link with PKCE.

- The run's first event about it is `sign_in_required` with the server's name and the link. `Agent(ask_to_sign_in=...)` shows it to the person wherever they are; by default the SDK prints it and opens the browser. The run waits up to 10 minutes and then carries on by itself.
- The sign-in comes back to a page the engine serves on this computer (`http://127.0.0.1:<port>/…`). An app on a server can use its own address instead and pass what comes back to `finish_sign_in(...)`.
- Sign-ins are kept **encrypted** (AES-256-GCM, with `NEXALWARE_SECRETS_KEY` from `.env`, which `init` creates), renewed before they expire, and used only for the account they belong to. `nexalware agentos mcp sign-ins` lists them and `mcp sign-out` removes one.
- Some services do not let apps register themselves. Then the developer registers an app once with the service and names its id and secret in `.env`: `sign_in_app_id="NAME_IN_ENV"`, `sign_in_app_secret="NAME_IN_ENV"`.

**Many users.** With `each_user_has_own_account`, each user (`Labels.user`) signs in with their own account, their connection is never shared, and the developer's own key is never used for them. A user's token can also be passed for one run, for apps that already have it: `agent.run(..., user_secrets={"GITHUB_TOKEN": token})`. It is kept only in memory for that run.

**Changed (0.3.0): each user has their own account by default.** `each_user_has_own_account` is `True` unless the developer sets it to `False`. An app built for many people is then safe from the first line: one person can never end up using another person's account, or the developer's key, by accident. Two cases that worked before now need one step, and each explains it:
- **One shared key from `.env`** for everyone (`headers={"Authorization": "Bearer {GITHUB_TOKEN}"}` or `secrets=...`). The `.env` key is not used for users, so the server has no key for them, and the error says what to do: "github uses each person's own account, but no key was found for this user. If GITHUB_TOKEN in .env should be shared by everyone, set each_user_has_own_account=False."
- **A run with no user.** A server people sign in to needs to know whose account to use. The `nexalware` command fills the user in by itself, since one person is at the keyboard. In code, the error shows the fix: `labels=Labels(user="me")`. The engine never picks a user by itself, because in an app with many people a forgotten label would then put everyone on one account.

Servers that need no key or sign-in, such as a files server, work as before.

As built (2026-12-19):
- In the protocol, `one_account_for_everyone` replaces `each_user_has_own_account`, which is read no more. An unset field then means the safe choice in every SDK, and older apps still connect.
- The owner's sign-in is never tried when a run has no user. A server that asks nobody to sign in still works without one.
- The person using the app never sees these two errors. They are told the app has not set up their account; the steps go to the developer.
- The `nexalware` command signs in as `me`, the same user as `Labels(user="me")` in code. It uses keys from `.env` when the server names them, because their owner is at the keyboard. `--user ada` is for another user and `--shared` for one account for everyone.
- `MCP.load("mcp.json", each_user_has_own_account=False)` shares the keys in `.env` for every server in the file.
- A program that runs on this computer starts once per user, also without keys, so one person's open files or pages never reach another. `False` starts it once for everyone.
- A sign-in made before this change belonged to no user, so people sign in once more.

### 4. Which tools, and which ask

| Setting | Meaning |
|---|---|
| *(nothing)* | Every tool of the server, and every tool asks first |
| `use_only_these_tools=[...]` | Only these |
| `never_use_these_tools=[...]` | Never these; they are not even shown to the model |
| `run_without_asking=[...]` | These run without asking |

A server's own hints (such as "read-only") are not trusted. Names are the server's own; a name that the server does not offer is an error, so a typo cannot silently allow or hide a tool. `toolbox.computer(leave_out=...)` is renamed `never_use_these_tools` to match.

The model sees each tool as `<server>__<tool>` (for example `github__list_issues`), made safe for every provider: letters, digits, `_` and `-`, at most 64 characters, so two servers never clash.

The owner's rules in `nexalware.toml` still have the last word: MCP tools touch `mcp`, so `never = ["mcp"]` blocks every MCP server and `ask_first = ["mcp"]` makes every MCP tool ask.

### 5. Seeing, checking and installing

| Python | Command line | What it does |
|---|---|---|
| `.tools()` | `nexalware agentos mcp tools` | Lists the server's tools with their descriptions and whether each asks |
| `.check()` | `nexalware agentos mcp check` | Checks the program, its download, the keys and the connection; returns problems as numbered steps |
| `.call("tool", **arguments)` | | Calls one tool from the developer's own code, with no agent and no AI cost |
| | `nexalware agentos mcp install` | Shows what will be downloaded, asks, then downloads it |

The command line takes the server as `--url <address>`, as `-- <start command>`, or by name from `mcp.json`.

### 6. Nothing downloads by itself

- `npx` runs with `--no` (it refuses to download), `uvx` with `--offline`, and `docker run` with `--pull=never`.
- A missing starter program is explained with steps: `npx` needs Node.js, `uvx` needs uv, `docker` needs Docker, `python` needs Python.
- A missing package stops the run **before any model is paid for**, with `nexalware agentos mcp install -- <start command>` to fix it.
- `download_if_missing=True` lets the engine download by itself, and the person is told what is downloading.

### 7. Running servers

- A server is started or connected when a run needs it, at the start of the run, so problems surface before the model is paid. Its tool list is read then and kept for the whole run; a server that changes its list mid-run is ignored until the next run.
- Connections are shared by every run with the same server, settings, starting folder and account. A connection stops after 10 minutes unused. At most 64 programs run at once; past that, the oldest unused one stops.
- Each call has a time limit (60 seconds by default, `seconds_per_call=` up to 15 minutes), and a cancelled run cancels its calls (`notifications/cancelled`).
- A program that ends is restarted on its next use. Its error output is kept (the last 64 KB) for `check` and for the engine's log, never shown to the model.

### 8. Results are information, not instructions

Text and structured results are returned to the model as the tool's result, marked as coming from that server, at most 100,000 characters. Images become pictures the model can see, as with screenshots. A result the server marks as an error is told to the model as a failed call. Other kinds (audio, links to resources) are described in one line.

### 9. Also in this step

- `Agent(start_in_folder=...)`: the agent starts in another folder than the program's, e.g. the project a voice agent pushes.
- `nexalware.toml` written by `init` is reorganised: one plain sentence per section, the sections people change most first (what agents may do, models, memory, MCP servers), an "Advanced" section last, and plain names for the unclear ones (`skip_provider_after_failures`, `skip_provider_for_seconds`, `longest_reply_seconds`, `most_agents_at_once`, `download_missing_ollama_models`, `database_address_in_env`). The old names keep working, with one line in the log naming the new one.
- The owner's backstop: `[tools.mcp]` in `nexalware.toml` can turn MCP servers off for this computer (`allowed = false`) and set the sign-in return address for apps on a server.

### 10. Protocol

- `ToolSpec.mcp` (`McpServer`): the server's settings above. `StartRun.user_secrets` for one run's secrets.
- `AgentEvent.sign_in_required` (`SignInRequired`: server, link, user).
- `InspectMcpServer` (tools and problems), `CallMcpTool`, `FinishSignIn`, `ListSignIns`, `SignOut`.
- Protocol versions `2025-06-18` and `2025-03-26` are spoken; tools only.

## Not in this step

- MCP's other parts: resources, prompts, and servers that ask the model questions (sampling).
- An agent that starts by itself on a message or a schedule, such as watching a Slack channel: the later channels and workflows work.

## Steps

| Step | What |
|---|---|
| 1 | Engine: the MCP client (stdio and Streamable HTTP), connections, tools in runs, keys, approvals, results |
| 2 | Python `MCP`, `MCP.load`, `.check()`, `.tools()`, `.call()`, `start_in_folder`, `user_secrets` |
| 3 | No silent downloads, `mcp check`, `mcp tools`, `mcp install` |
| 4 | Signing in: OAuth, encrypted sign-ins, renewal, one account per user, `finish_sign_in` |
| 5 | The `nexalware.toml` reorganisation and the renames |
| 6 | Live tests with GitHub and Slack, then the voice example for real |

Each step is tested, written up here under "As built" and committed on its own.

**As built (step 1).** `internal/mcp` is a client with no engine dependencies. It speaks JSON-RPC 2.0 over two transports: a program's standard input and output (one JSON message per line, lines up to 32 MB), and Streamable HTTP (JSON or server-sent-event replies, `Mcp-Session-Id`, `MCP-Protocol-Version`, a `DELETE` on close). It asks for protocol version 2025-06-18 and accepts 2025-11-25, 2025-03-26 or 2024-11-05 back. `tools/list` is read page by page, at most 1000 tools; a call whose context ends sends `notifications/cancelled`; the server's `ping` is answered; `tools/list_changed` marks the list for reading again. Programs start in their own process group with only the variables they need (`PATH`, `HOME` and the like, plus their secrets), never the engine's own `.env`; closing them shuts standard input, then sends SIGTERM, then kills the group (`taskkill /T` on Windows). The last 64 KB of a program's error output is kept for messages. URLs must be `https`, or `http` only on the loopback address; redirects may not leave `https`. A 401 becomes `NeedsSignIn` with the server's `WWW-Authenticate` challenge, which step 4 uses; until then it explains that signing in is not built yet.

In the tools module, `MCPServer` holds the settings as the proto `McpServer` (field 10 of `ToolSpec`) carries them, and `check()` explains every mistake in plain words. Keys come from `.env` through `secrets` (variable to `.env` name) or `headers` (`{NAME}` placeholders); with `each_user_has_own_account` they come only from the run's `user_secrets`, so one user's key never reaches another. A missing key gives numbered steps. Connections are pooled by a SHA-256 of the settings, folder, keys and user; a pool holds at most 64, closes the least recently used past that and any idle for 10 minutes, and starts a program again when it has died. A missing program (`npx`, `uvx`, `docker`, `python`) explains how to install it on this system; a missing package says to run `nexalware agentos mcp install` or set `download_if_missing`. The download guard of step 3 came early, since it decides how programs start: `npx --no` (or `--yes` when allowed), `uvx --offline`, `uv run --offline`, `docker run --pull=never`.

Each tool reaches the model as `<server>__<tool>`, made of letters, digits, `_` and `-`, at most 64 characters and unique. `use_only_these_tools` and `never_use_these_tools` choose what is offered; every tool asks first unless it is in `run_without_asking`, and the question reads *"use delete_note on the notes server"*. MCP tools touch the new owner category `mcp` and are logged with the new effect `EFFECT_MCP`. Results are text (at most 100,000 characters), structured content, and pictures, which go to the model as in ADR 0009 step 4; a result marked as an error is an error. `StartRun.user_secrets` (field 5) and the run's user label reach the tools session, which builds the server's tools before the run starts. Tests cover a fake program and a fake HTTP server in both packages, and an agent run that asks, runs, hides a tool and logs the effect.

**As built (step 2).** Python `MCP` (in `nexalware_agentos.mcp`, also exported at the top) checks every setting in plain words when it is made: exactly one of `start_command` and `url`; tool lists must be lists (a bare string says how to write it); `secrets` must name variables, not hold values; `secrets` only for programs and `headers` only for servers on the internet. `start_command` as one string is split as a terminal would (`shlex`; on Windows quotes are kept together and removed). `MCP.load()` reads `mcp.json` (`mcpServers`, or `servers` as VS Code writes it); `env` values in the file are dropped and each name is read from `.env`, `${NAME}` or `${env:NAME}` in a header becomes `{NAME}`, `Bearer <typed key>` becomes `Bearer {<SERVER>_TOKEN}`, any other typed header value is read from `.env` under the header's name, `"disabled": true` is skipped, and the old SSE transport is refused with what to ask for instead.

Two new engine calls serve the developer's own code: `InspectMcpServer` (every tool with `offered`, `asks_first` and the model's name, plus problems as plain text; the call itself never fails for a server problem) and `CallMcpTool` (no approver, since the developer's code chose the call; tools left out by the lists are refused; errors carry `mcp_settings`, `mcp_off`, `mcp_unavailable`, `mcp_tool_not_offered` or `mcp_arguments`). Both take `McpTarget`: name, settings, folder, user and user secrets, so they share the agents' connections. Python: `.check()` returns the problems, `.tools()` returns `McpTool`s or raises `McpProblem`, `.call(tool, **arguments)` returns `McpResult` (text, structured `data`, images, other parts) or raises `McpToolFailed` with the server's reason, and `.for_user(user, user_secrets)` is a copy for one user. `Agent(tools=[...])` takes `MCP` (names must differ from other tools), `Agent(start_in_folder=...)` must be an existing folder and is sent as the run's folder, and `run`, `stream`, `arun` and `astream` take `user_secrets=`. A fix came with it: programs start in the run's real folder; step 1 used the folder as shown to the model (`~/…`), so programs under the home folder could not start.

**As built (step 3).** `nexalware agentos mcp tools [name]` prints every tool of one server as a table (tool, whether agents get it, whether it asks first, the first line of what it does); `mcp check [name...]` checks every server of `mcp.json` when none is named and prints `✓ name is ready: agents get N of its M tools` or `✗ name:` with each problem's steps, exiting 1 when any has problems. Both ask the running engine (`InspectMcpServer`), so they see the engine's `.env` and the owner's rules, as agents do. A server is named from `mcp.json` (`--file` for another file, read by `tools.LoadMCPFile` with the same rules as `MCP.load`), or given with `--url` and `--header "Name: value"`, or after `--` as a start command with `--secret VAR=NAME_IN_ENV`; `--user` picks an account. `mcp install [--yes] -- <start command>` says what will be downloaded and from where (the npm package, Python package or Docker image, found in the command's arguments), that it runs with the person's rights, asks, and then starts the server once with downloads allowed and lists its tools, which proves the download worked; it does not need the engine. Without a terminal it refuses unless given `--yes`. A server that stops after downloading, e.g. because it needs a key, is reported with what it said. Steps 1 and 3 overlap: the download guard (`npx --no`, `uvx --offline`, `docker run --pull=never`) was built in step 1.

**As built (step 4).** `internal/oauth` follows the MCP authorization standard: on a 401 it reads `resource_metadata` and `scope` from `WWW-Authenticate` (or tries `/.well-known/oauth-protected-resource` with the server's path, then at the root), reads the sign-in service's metadata (RFC 8414, then OpenID, then the default `/authorize`, `/token`, `/register` older servers use), refuses services that list PKCE methods without S256 and endpoints that are not https (http only on this computer), registers itself (RFC 7591, public client, `token_endpoint_auth_method: none`) unless the developer named an app with `sign_in_app_id`, and builds the link with S256 PKCE, a 32-byte random `state` and `resource` (RFC 8707). Token answers that say no with status 200, as GitHub's do, are read as refusals. `oauthtest` is a fake server and sign-in service whose links sign in at once, used by the engine's tests.

The tools module keeps each sign-in in `.nexalware/sign-ins/<id>.json`, where the id is a hash of the server's address and the account. Files are AES-256-GCM with `NEXALWARE_SECRETS_KEY` from `.env`, the id bound as associated data so files cannot be swapped, owner-only and written atomically. `init` adds the key, and fills it in when the line is there but empty. The key is needed only once there is a sign-in to read, so servers without sign-in work without it. A connection without an `Authorization` header gets its token from the sign-in, renewed 2 minutes before it expires (one renewal at a time per sign-in). A refused renewal removes the sign-in, so the server asks again. With a key in `headers`, a 401 means the key was refused, and no sign-in is attempted. With `each_user_has_own_account`, the run needs `Labels(user=...)`.

The browser comes back to a page the engine serves at `http://127.0.0.1:47619/nexalware/signed-in`, started when first needed. **Changed (0.3.0):** when another program, such as a second engine, has port 47619, the page moves to the next free port up to 47628, except for apps the developer registered, which keep the exact address they were registered with. `[tools.mcp] sign_in_return_address` changes it; an address that is not on this computer is not served, and the app passes what came back to `FinishSignIn`. The page answers only GET, never caches, sends no referrer and escapes everything it shows. States are single-use and expire after 10 minutes; at most 64 wait at once. `[tools.mcp] allowed = false` turns MCP servers off, as `never = ["mcp"]` does.

During a run, servers are connected while its tools are built, before the model is paid. A server that needs a sign-in sends `AgentEvent.sign_in_required` (server, link, the sign-in page's site, user), and the run waits up to 10 minutes. **Changed from the decision:** when nobody signs in, the run stops with a plain message instead of carrying on without the server, since an agent missing the tools its task needs only fails later and less clearly. `InspectMcpServer` reports a needed sign-in in `sign_in_needed`, not as a problem, so `.check()` stays empty for servers agents will ask about. **Changed (0.3.0):** it does report what would stop anyone signing in, as a problem with the steps to fix it: a sign-in service that does not let apps register themselves when no `sign_in_app_id` is named, or app keys missing from `.env`.

**Changed (0.3.0): one registered app per sign-in service.** The engine registered itself again for every sign-in, so a thousand users of one app made a thousand registrations at Notion, and some services limit or clean up registrations. Now the app it registers is kept in `.nexalware/sign-in-apps/<id>.json`, sealed like sign-ins, where the id is a hash of the registration endpoint and the return address, and every later sign-in, for any user and after restarts, uses it. Registrations wait for each other, so users signing in at the same moment share one app. A kept app is dropped, so the next sign-in registers again, when the service answers `invalid_client` or `unauthorized_client`, when a sign-in through it is not finished in time, or when its secret ends within the longest sign-in. Sign-ins keep their own copy of the app, so renewals do not depend on the kept file. `SignInMcp` streams the link and then done; `FinishSignIn`, `ListSignIns` (never tokens) and `SignOut` (which closes the connections using it) complete the protocol.

Python: `SignInRequest`, `Agent(ask_to_sign_in=...)` (default `open_in_browser`: prints the link and opens the browser; async functions work; a failing one is logged), `AgentEvent(kind="sign_in")`, `MCP.sign_in()`, `MCP.sign_out()`, `sign_ins()` and `finish_sign_in(address)`. Command line: `nexalware agentos mcp sign-in`, `sign-ins` and `sign-out`. Tests sign in end to end in Go and Python with fake services: discovery, registration, PKCE, a forged return refused, renewal, each user with their own account, signing out, a developer's own app with a secret, and a missing key explained. Real GitHub and Slack are step 6.

**As built (step 5).** `nexalware.toml` written by `init` now starts with how to change a setting in three steps, then the sections people change most: what agents may do (`[tools.permissions]` with `ask_first`, `never` and `agents_can_only_use`, and `[tools.mcp]`), models, memory and agents, with the engine, timeouts and the action log last. Six settings have plainer names: `longest_reply_seconds` (was `stream_max_seconds`), `skip_provider_after_failures` (`circuit_failure_threshold`), `skip_provider_for_seconds` (`circuit_open_seconds`), `download_missing_ollama_models` (`ollama_auto_pull`), `most_agents_at_once` (`max_runs`) and `database_address_in_env` (`url_env`, in `[memory]` and `[actions]`). A module lists its renames through the kernel's new `Renamer`; the kernel moves an old name to the new one before its strict reading, logs one line naming the new one, and refuses a file that sets both. `toolbox.computer(leave_out=...)`, never released, is now `never_use_these_tools`. Tests turn on every setting line of the file and check that the engine knows each one, and that old names still work.

**As built (step 6, first part).** Checked against the real services on 2026-12-04: GitHub's (`https://api.githubcopilot.com/mcp/`, sign-in at `https://github.com/login/oauth`) and Slack's (`https://mcp.slack.com/mcp`) servers answer 401 with `resource_metadata`, support S256 PKCE, and neither lets apps register themselves, so both need the developer's own app; the engine explains this with numbered steps. Both list many permissions and send no `scope` in their challenge, so asking for every listed one (as the standard suggests) would ask for write access to everything. New: `sign_in_permissions=[...]` (`McpServer.sign_in_permissions`, CLI `--permission`) asks only for what the agent needs. Slack names its whole site (`https://mcp.slack.com`) as the resource: `Found.Audience` sends that to the sign-in service when it covers the server's address on the same site, while sign-ins stay kept under the server's address. Slack's tokens have type "user", so only token types that need proof (DPoP, MAC) are refused. GitHub sends `iss` back (RFC 9207): the return is refused when `iss` is not the service's own address, or missing when the service says it sends one (`FinishSignInRequest.iss`). The CLI takes `--name`, `--app-id` and `--app-secret` for `--url`. Signing in with real accounts and the voice example need the developer's registered apps and are the second part of this step.

## Consequences

- Any tool that already has an MCP server works with AgentOS without new code.
- The engine starts other people's programs. They run with the person's rights, like any program they install; the engine limits their keys, asks before each call by default, and never downloads them by itself. The docs say so where MCP is introduced.
- Sign-ins are now secrets the engine keeps. Losing `NEXALWARE_SECRETS_KEY` means people sign in again; it is never stored next to them.
