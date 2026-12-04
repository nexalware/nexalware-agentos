<p align="center">
  <a href="https://www.nexalware.com/agentos">
    <img src="docs/assets/agentos-banner.png" alt="Nexalware AgentOS: the open-source operating system for agents" width="100%">
  </a>
</p>

<h1 align="center">Nexalware AgentOS</h1>

<p align="center">
  <strong>The open-source operating system for AI agents.</strong><br>
  Build an agent in a few lines of code. Free, and runs on your machine.
</p>

<p align="center">
  <a href="https://pypi.org/project/nexalware-agentos/"><img src="https://img.shields.io/pypi/v/nexalware-agentos?label=pypi&color=7dc3f0" alt="PyPI"></a>
  <a href="https://pypi.org/project/nexalware-agentos/"><img src="https://img.shields.io/badge/python-3.11%2B-7dc3f0" alt="Python 3.11 or newer"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache%202.0-93c9bc" alt="License: Apache 2.0"></a>
  <img src="https://img.shields.io/badge/platforms-macOS%20%C2%B7%20Linux%20%C2%B7%20Windows-878c99" alt="Runs on macOS, Linux and Windows">
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#guides">Guides</a> ·
  <a href="#examples">Examples</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#command-line-reference">Command line</a> ·
  <a href="sdks/python">Python SDK</a> ·
  <a href="engine">Engine</a> ·
  <a href="CONTRIBUTING.md">Contributing</a>
</p>

<p align="center">
  <a href="https://www.nexalware.com/agentos"><img src="https://img.shields.io/badge/website-nexalware.com%2Fagentos-7dc3f0?style=for-the-badge" alt="Website: nexalware.com/agentos"></a>
  <a href="https://docs.nexalware.com/docs"><img src="https://img.shields.io/badge/docs-docs.nexalware.com-93c9bc?style=for-the-badge" alt="Documentation: docs.nexalware.com"></a>
</p>

AgentOS is a small engine that runs on your machine, server or board. You install the SDK for your language and use it to build agents: programs where an AI model reasons, uses tools, remembers past conversations, asks a person before risky actions, and works on your computer and with other services.

The engine is the core. It runs in the background, and the SDK talks to it. It connects to every major AI model (OpenAI, Anthropic, Groq, any OpenAI-compatible server, or free local models with Ollama), falls back to another model when a provider fails, and keeps a failing provider out of the way. It handles text, voice and images, runs the agent loop, keeps the safety rules, and connects agents to any MCP server.

Everything runs on your own machine. Your keys, prompts and data never pass through Nexalware.

```bash
pip install nexalware-agentos     # the engine comes inside the package
nexalware agentos init            # set up this folder and start the engine
```

**There is nothing else to install.** The engine is one Go program of about 13 MB, using around 10 MB of memory while it runs. There is no Docker, no database and no server to set up. It runs on macOS (Apple silicon and Intel), Linux (x86 and ARM, including a 64-bit Raspberry Pi) and Windows.

> **Meet Alisa,** our first example. Talk or type to her, show her pictures or your screen, and she answers out loud. Built on AgentOS in about 300 lines of Python. [See the code.](examples/voice-assistant) Then [Alisa, the agent](examples/voice-assistant-agent): the same Alisa rebuilt as an agent that searches the web, looks at your screen, sets reminders and remembers you.

> [!NOTE]
> **Early preview (0.x).** The Python SDK is ready today. Names and settings may still change between previews; the [CHANGELOG](CHANGELOG.md) lists every change. The TypeScript and Go SDKs come next.

## Contents

- [Use cases](#use-cases)
- [What is ready](#what-is-ready)
- [Quick start](#quick-start)
- [Guides](#guides): [models](#talk-to-models) · [voice](#voice) · [agents](#agents) · [teams and helpers](#teams-and-helpers) · [approvals](#actions-that-need-a-yes-first) · [built-in tools](#built-in-tools) · [MCP servers](#mcp-servers) · [tool drivers](#tool-drivers) · [local models](#local-models-with-ollama) · [choosing models](#choosing-models)
- [Configuration](#configuration)
- [Safety and privacy](#safety-and-privacy)
- [Command-line reference](#command-line-reference)
- [Extending AgentOS](#extending-agentos)
- [Examples](#examples) · [How it works](#how-it-works) · [Repository layout](#repository-layout) · [Documentation](#documentation)
- [Troubleshooting](#troubleshooting)
- [Contributing](#contributing) · [Support](#support) · [Security](#security) · [License](#license)

## Use cases

- **Assistants that talk and see:** an assistant people speak or type to, that looks at pictures or the screen and answers out loud.
- **Agents that work on your computer:** run commands, fix failing tests, edit files, rename photos, convert videos, with a person's yes before anything risky.
- **Agents connected to your tools:** GitHub, Slack, Notion, databases and thousands of other services through MCP servers, each person signing in with their own account.
- **Apps for many users:** customer support, internal helpers and chat bots where each user has their own memory, accounts and limits.
- **Agents that handle money or messages safely:** payments and messages that a person approves first, with a log that records every call and how it ended.
- **Teams of agents:** a writer that asks a researcher, or an agent that splits a big task among helpers working at the same time.
- **Products on your own hardware:** the engine runs on a laptop, a server or a Raspberry Pi, with local models when there is no internet.

## What is ready

| Area | What you get | Status |
|---|---|---|
| **Models** | One API for OpenAI, Anthropic, Groq, Ollama and any OpenAI-compatible server; quality levels; fallback; circuit breakers; streaming; images | Ready |
| **Voice** | Speech to text, text to speech, every voice listed and previewed, your own order of fallback voices | Ready |
| **Agents** | Your Python functions as tools, streaming, messages during a run, limits on steps, time and cost | Ready |
| **Memory** | Conversations remembered per thread in SQLite, Postgres or not at all; delete one on request | Ready |
| **Approvals and action log** | Tools that ask a person first, amount limits, a log of every sensitive call and its outcome | Ready |
| **Teams and helpers** | Agents used as tools by other agents; helpers that split big tasks | Ready |
| **Built-in tools** | `toolbox.computer`: terminal, files, screen, clipboard, web search and reading, mouse and keyboard, with sandboxes on every system | Ready (0.2.0a2) |
| **MCP servers** | Any MCP server in one line, tools chosen by name, every tool asking first, signing in with an account (OAuth), nothing downloaded by itself | Ready (0.2.0a2) |
| **Model drivers** | Add any model with a small program in any language; driver kit and checker | Ready |
| **Tool drivers** | Tools written in any language, used from every SDK, following the owner's rules | Ready (0.2.0a2) |
| **Embedding** | Run the whole engine inside a Go program | Ready |
| **TypeScript and Go SDKs** | The same API in more languages | Planned |
| **Workflows, agent-to-agent (A2A)** | Long-running steps that survive restarts; agents on other machines | Planned ([ADR 0006](docs/adr/0006-workflows.md), [ADR 0007](docs/adr/0007-agent-to-agent.md)) |


## Quick start

**Step 1. Install the SDK.** The engine comes inside it.

```bash
pip install nexalware-agentos
```

**Step 2. Set up your project.** In your project's folder, run:

```bash
nexalware agentos init
```

This creates three files and starts the engine in the background. It never overwrites a file you already have.
- `.env` for your keys. It is private to you and added to `.gitignore`.
- `nexalware.toml` with every engine setting at its default, each one explained. It is safe to share.
- `AGENTOS.md`, a step-by-step guide to these files and the commands.

**Step 3. Add a key.** Put at least one provider's key in `.env`, for example:

```bash
GROQ_API_KEY=your-key
```

**Step 4. Choose your models.** This asks your providers, and Ollama on your computer, which models they offer now. It checks new ones with a short practice task and saves your choices in `nexalware.toml`, one question at a time.

```bash
nexalware agentos models check
```

**Step 5. Build an agent.**

```python
from nexalware_agentos import Agent

def weather(city: str) -> str:
    """Get today's weather in a city.

    Args:
        city: The city's name, e.g. Lagos.
    """
    return f"{city}: 31°C and sunny"

agent = Agent(instructions="You are a friendly travel helper.", tools=[weather])
print(agent.run("Is it hot in Lagos and Kano today?").text)
```

The engine keeps running until you stop it with `nexalware agentos engine stop`. `nexalware agentos engine status` shows what it is doing. Settings you change later apply on the next call, with no restart.

## Guides

Each guide shows the main use. The [Python SDK README](sdks/python) has every option, and the [documentation](https://docs.nexalware.com/docs) goes further.

### Talk to models

```python
from nexalware_agentos import Message, models

reply = models.chat("nexalware/standard", "Explain MQTT in one sentence.")
print(reply.text, reply.model, reply.usage.output_tokens)

with models.stream("nexalware/standard", "Write a haiku about sensors.") as stream:
    for text in stream:
        print(text, end="", flush=True)

history = [Message("user", "My name is Ada."), Message("assistant", "Hi Ada!"), Message("user", "What is my name?")]
print(models.chat("nexalware/small", history, system="Be brief.").text)

models.chat("nexalware/standard", [Message("user", "Which plant looks healthier?", images=["a.jpg", "b.jpg"])])
```

- **Quality levels:** `nexalware/frontier`, `nexalware/standard` and `nexalware/small`, plus `nexalware/agent` for agents. Or name a model, e.g. `anthropic/claude-sonnet-5-5`.
- **Fallback:** if a provider is down or rate-limited, another model of the same level answers with the same history. A stream falls back only before its first word.
- **Images:** PNG, JPEG, GIF and WebP up to 5 MiB each. Requests with images go only to models that can read them.
- **Errors** raise `NexalwareError`. Its `code` never changes between versions (e.g. `upstream_rate_limited`), and `retry_after` gives seconds to wait when the engine knows.

### Voice

```python
from nexalware_agentos import audio

print(audio.transcribe("voice-note.ogg").text)                           # speech to text
audio.speak("Your AC is off.", voice=["diana", "nova"]).play()           # diana first, nova if diana is unavailable

for voice in audio.list_voices(usable_only=True):
    print(voice.name, voice.model)
audio.preview("diana").play()
```

Voices are tried in your order, and a model with none of them is never used, so your app never changes to a voice you did not choose. Name a list of voices in `nexalware.toml` (`[models.voices.alisa]`) to change them without changing code. With a `thread`, a conversation that had to switch voice keeps the new one until it has been quiet for an hour.

### Agents

An agent is a model that uses your functions as tools. It decides which to call, reads what they return, and keeps going until it can answer. Any function with type hints and a docstring works.

```python
agent = Agent(instructions="You are a friendly travel helper.", tools=[weather], memory=True)

agent.run("I'm flying to Lagos on Friday.", thread=chat_id)
agent.run("What's the weather where I'm going?", thread=chat_id)   # it remembers Lagos

for text in agent.stream("Plan my trip"):                           # words as they are written
    print(text, end="")

run = agent.stream("Plan a trip to Lagos")
run.send("Make it a weekend trip", interrupt=True)                  # the person adds a message mid-run
```

- **Limits:** `max_steps`, `timeout` and `max_cost_usd`, enforced by the engine. Each reply says how many steps and tool calls the run took, its `usage` and its `cost_usd`.
- **Async apps:** `await agent.arun(...)` and `async for text in agent.astream(...)`.
- **Every step:** `agent.stream(..., events=True)` gives tool calls, progress, approvals and sign-ins as `AgentEvent`s.
- **Memory:** `memory=True` keeps each conversation (`thread`) in the store the owner chose: a private SQLite file by default, Postgres, or none. `agent.forget(thread)` deletes one. Images are never kept.
- **Tools:** use `@tool(parallel=False)` for a function that must never run twice at once. A `ToolContext` parameter tells a tool which user and conversation it works for.
- **From the terminal:** `nexalware agentos run "task"` tries an agent and shows its steps and cost.

### Teams and helpers

```python
researcher = Agent(name="researcher", instructions="Find facts and cite them.", tools=[search_web])
writer = Agent(name="writer", tools=[researcher.as_tool("Finds facts on the web.")])
writer.run("Write a short brief on soil sensors.")
```

- An agent used as a tool sees only the task it was given. Its time and cost count towards the caller's limits, and teams nest at most 3 levels deep.
- **Helpers:** for a request with independent parts, an agent can start helpers that work at the same time and combine their answers, with no extra code. They share the agent's limits and approver. `helpers=0` turns them off.

### Actions that need a yes first

```python
from nexalware_agentos import Agent, ToolContext, actions, ask_in_terminal, tool

@tool(approval=True, effects=["money"], amount="amount", max_amount=500, max_total=1000)
def send_money(to: str, amount: float, context: ToolContext) -> str:
    """Send money to a saved payee."""
    return bank.transfer(to, amount, idempotency_key=context.idempotency_key)

agent = Agent(tools=[send_money], approver=ask_in_terminal)   # or your own function, e.g. a button in your app

for action in actions.list(status="unknown"):                # calls whose outcome never arrived
    print(action.tool, action.arguments)
```

- The approver sees the exact call, built from the arguments and never from the model's words. They answer yes, no, yes for the rest of the run, or (for built-in tools) always.
- The engine refuses amounts over `max_amount` or `max_total` before asking anyone, flags repeated calls, and remembers a no for the whole run.
- Every sensitive call is written to the **action log** before it runs. If its result never arrives, it stays `unknown` until someone records what happened with `nexalware agentos actions resolve`.

### Built-in tools

One line lets an agent use the computer the way a person uses a terminal. It starts in your program's folder and works there freely. It asks first before deleting anything, changing other folders, using the internet from a command, installing software or opening files that hold keys.

```python
from nexalware_agentos import Agent, ask_in_terminal, toolbox

agent = Agent(tools=[toolbox.computer], approver=ask_in_terminal)
agent.run("Run the tests, fix what fails, and delete old log files.")
```

<details>
<summary><b>Every built-in tool</b></summary>

| Tool | What the agent can do |
|---|---|
| `toolbox.computer` | Everything below, in one line. Take parts away with `toolbox.computer(never_use_these_tools=["clipboard"])`. Limit folders with `can_only_use=["~/projects"]` |
| `toolbox.terminal` | Run commands in the computer's own shell, start and stop servers and long builds, install programs the tools need (asks first) |
| `toolbox.files` | Read, list, find, search, write and edit files (many files at once, all or nothing), make folders, copy, move, delete to the trash |
| `toolbox.screenshot` | Take a picture of the screen and show it to the model; asks every time |
| `toolbox.record_screen` | Record a video of the screen, up to 5 minutes; asks every time |
| `toolbox.clipboard` | Read the clipboard or put text on it; asks first |
| `toolbox.open` | Open a file, a web link or (on macOS) an app; never runs programs |
| `toolbox.notify` | Show a notification on the screen |
| `toolbox.web_search` | Free web search: the model's own search (Claude's), or SearXNG on this computer (`nexalware agentos searxng install`) |
| `toolbox.web_fetch` | Read a web page or PDF, keeping headings, code and links |
| `toolbox.read_site` | Read up to 30 pages of one part of a site, following its robots.txt |
| `toolbox.clock` | Get the date, time and time zone |
| `toolbox.mouse_and_keyboard` | Click, type and press keys; asks every time |

</details>

Commands run in a sandbox: macOS's own, and bubblewrap on Linux. The sandbox lets them change only approved folders and keeps them off the internet until allowed. On Windows the sandbox (an AppContainer) does not work yet, so every command asks you first. Deleted files go to `.nexalware/trash`. The person sees every file change and command as it happens, through the agent's `notifier`. `nexalware agentos approvals list` shows what was allowed always, and `approvals forget` takes it back.

### MCP servers

An MCP server offers tools someone else made, such as GitHub's, Slack's or a database's. Any of them works with one line, whether it is a program on this computer or a server on the internet.

```python
from nexalware_agentos import MCP, Agent, ask_in_terminal

notes = MCP("notes", start_command="npx @modelcontextprotocol/server-filesystem ~/notes")
github = MCP(
    "github",
    url="https://api.githubcopilot.com/mcp/",
    run_without_asking=["get_me", "list_commits"],
    never_use_these_tools=["delete_file"],
)

agent = Agent(tools=[notes, github], approver=ask_in_terminal)
agent.run("Which of my notes mention the release? Then list this week's commits.")
```

<details>
<summary><b>Every MCP setting</b></summary>

| Setting | What it does |
|---|---|
| `start_command="..."` | A program on this computer, as you would type it in a terminal. It starts in the agent's folder |
| `url="https://..."` | A server on the internet |
| `secrets={"SERVER_NAME": "NAME_IN_ENV"}` | Keys for a program, read from `.env` and given to it alone. Any number |
| `headers={"Authorization": "Bearer {NAME_IN_ENV}"}` | Keys for a server on the internet. `{NAME}` is filled in from `.env` |
| `use_only_these_tools=[...]` | The agent gets only these tools |
| `never_use_these_tools=[...]` | The agent never gets these. The model does not even see them |
| `run_without_asking=[...]` | These run without asking. **Every other tool asks first** |
| `each_user_has_own_account=True` | Each user of your app signs in with their own account, or brings their own key with `run(..., user_secrets={...})` |
| `download_if_missing=True` | Let `npx`, `uvx` and `docker` download what the command needs. Off by default |
| `seconds_per_call=120` | How long one call may take. 60 by default |
| `sign_in_app_id`, `sign_in_app_secret` | For services that do not let apps register themselves: the names in `.env` of the app you registered with the service |

</details>

- **Look before you use it:** `notes.check()` returns each problem with steps to fix it. `notes.tools()` lists every tool, whether the agent gets it and whether it asks first. `notes.call("tool", **arguments)` calls one tool from your code, with no AI cost. In the terminal, use `nexalware agentos mcp check` and `mcp tools`.
- **Signing in, with no tokens to copy:** the first time an agent uses a server that needs an account, the person gets a link, which opens in the browser by default (`Agent(ask_to_sign_in=...)` changes how). They sign in and the agent carries on. Sign-ins are kept encrypted on your machine and renewed automatically. `github.sign_in()` signs in now, and `nexalware agentos mcp sign-ins` lists sign-ins.
- **Nothing downloads by itself:** `npx`, `uvx` and `docker` are started so they never download. A missing program or package is explained with steps, and `nexalware agentos mcp install -- <command>` says what will be downloaded and asks first.
- **Existing setups work:** `MCP.load("mcp.json")` reads the file Claude Desktop, Cursor and VS Code use. Keys typed into that file are never used; they are read from `.env` by name.

### Tool drivers

A tool driver is a program, in any language, that gives agents tools. Write it once and agents from every SDK use it. The owner lists it in `nexalware.toml`, and the engine starts it and keeps it running:

```toml
[drivers.weather]
kind = "tool"
command = ["./drivers/weather"]
secrets = ["WEATHER_API_KEY"]                 # the only keys it receives
```

```python
from nexalware_agentos import Agent, Driver

agent = Agent(tools=[Driver("weather", ask_before_using=["send_alert"])], approver=ask_in_terminal)
agent.run("Warn the team if it will rain in Lagos.")
```

Each tool says what it touches and whether it changes something, so the owner's rules decide what asks first, and changes go to the action log. Start one with `nexalware agentos driver new weather -kind tool`, a working Go project made with the driver kit, and check it with `driver test -kind tool -- ./weather`.

### Local models with Ollama

Local models run on your own machine, with no key and no internet. Nothing is downloaded unless you ask:

```bash
nexalware agentos ollama install     # the official installer, after you confirm
# then set OLLAMA_BASE_URL=http://127.0.0.1:11434/v1 in .env
nexalware agentos ollama pull        # download the catalog's local models, with progress
nexalware agentos ollama status
```

### Choosing models

`nexalware agentos models check` lists what each provider offers now and walks you through choosing, one question at a time. New models first do two short practice tasks: one checks that they call tools reliably, the other that they recover when a command fails. Only models that pass are used for agents and commands. Run it again when you add a key, download a model, or a provider changes its list. `nexalware agentos models` shows the catalog.

## Configuration

| | `.env` | `nexalware.toml` |
|---|---|---|
| Holds | Secrets: API keys, `OLLAMA_BASE_URL`, the engine token, the key that encrypts sign-ins | How the engine behaves: models, fallback, memory, what agents may do, drivers |
| In git | Never; `init` adds it to `.gitignore` | Yes, so the whole team shares it |
| Needed | At least one provider key | No; every setting has a default |

Settings belong in your code first (`Agent(...)`, `MCP(...)`, `toolbox.computer(...)`). `nexalware.toml` is the owner's last word on the machine, for rules that every program on it must follow.

<details>
<summary><b>The main <code>nexalware.toml</code> sections</b></summary>

```toml
[engine]
listen = "unix:.nexalware/engine.sock"        # or "tcp:127.0.0.1:7233"; other hosts need NEXALWARE_ENGINE_TOKEN

[models]
fallback_models = []                          # empty: the catalog chooses
[models.providers.acme-vllm]                  # any OpenAI-compatible server
kind = "openai_compatible"
base_url = "https://llm.acme.internal/v1"
api_key_env = "ACME_VLLM_KEY"
[models.voices.alisa]                         # a named list of voices
use = [{ voice = "diana" }, { voice = "nova" }]

[agents]
most_agents_at_once = 256                     # more are refused as busy, never slowed down

[memory]
store = "sqlite"                              # sqlite, postgres or none

[tools.permissions]
ask_first = ["screen", "clipboard", "money", "messages"]   # what always asks first
never = []                                    # e.g. ["mcp"] or ["commands"]: refused on this machine
agents_can_only_use = ["~/projects"]          # agents never work outside these folders, even if someone says yes

[tools.mcp]
allowed = true                                # false turns MCP servers off on this machine
sign_in_return_address = ""                   # apps on a server: where the browser comes back after signing in

[drivers.acme-llm]                            # a driver: a program you install
kind = "model"                                # model or tool
command = ["./drivers/acme-llm"]
secrets = ["ACME_API_KEY"]
```

`nexalware agentos init` writes the full file with every setting explained. The [engine README](engine#configuration) describes each one.

</details>

## Safety and privacy

- **Your keys stay yours.** Keys are read only from your environment or `.env`, never from code or `nexalware.toml`, and never logged. Programs the engine starts (commands, MCP servers, drivers) get only the variables they need and their own keys.
- **Nothing leaves without you.** No telemetry. Nothing is downloaded or installed unless someone asks.
- **People decide.** Risky actions ask first, in plain words built from the exact call. The engine refuses what the owner forbids before any model is paid.
- **Sandboxes on every system.** Commands change only approved folders and stay off the internet until allowed. The engine's own files and `.env` are always off limits.
- **Encrypted sign-ins.** Sign-ins to MCP servers are kept with AES-256-GCM using `NEXALWARE_SECRETS_KEY`, which `init` creates. Each user's sign-ins are kept apart.
- **Records you can trust.** The action log records each sensitive call before it runs, and an outcome is recorded once and never changes. Usage records hold models, tokens and costs, never content.

See [SECURITY.md](SECURITY.md) to report a problem.

## Command-line reference

Every command is `nexalware agentos <command>`. Run `nexalware agentos help` for the list.

<details>
<summary><b>All commands</b></summary>

| Command | What it does |
|---|---|
| `init` | Create `.env`, `nexalware.toml` and `AGENTOS.md`, protect `.env`, start the engine |
| `engine start\|stop\|restart\|status\|logs` | Run and watch the engine |
| `chat [-model m] [-system s] [-stream] "prompt"` | Ask a model once |
| `run [-model m] [-thread id] [-max-cost usd] "task"` | Try an agent and see its steps and cost |
| `transcribe <file>` · `speak -voice v "text"` · `voices` | Voice from the terminal |
| `models` · `models check` | See the catalog; choose the models your app uses |
| `actions list\|show\|resolve` | Review sensitive tool calls and record what really happened |
| `approvals list\|forget` | See and remove what agents may always do without asking |
| `mcp tools\|check\|install` | See an MCP server's tools, check servers, download one after asking |
| `mcp sign-in\|sign-ins\|sign-out` | Sign in to MCP servers, list sign-ins and remove them |
| `searxng install\|start\|stop\|status\|remove` | Free, private web search for agents (needs Docker) |
| `ollama status\|install\|pull` | Local models; nothing downloads unless you ask |
| `driver new\|test [-kind model\|tool]` | Create a model or tool driver, or check that one follows the driver protocol |
| `conformance -- <runner>` | Check that an SDK behaves as every SDK must |

</details>

## Extending AgentOS

- **Model drivers:** add models the engine has no built-in provider for, such as your company's model server, with a small program in any language. `nexalware agentos driver new <name>` creates a working one and `driver test` checks it. See [Drivers](engine#drivers).
- **Tool drivers:** write tools once, in any language, and every SDK's agents can use them: `Agent(tools=[Driver("weather")])`. Each tool says what it touches, so the owner's rules apply. `nexalware agentos driver new weather -kind tool` creates one. See [Tool drivers](sdks/python#tool-drivers).
- **Embedding:** run the whole engine inside a Go program, with no separate process. See [Embedding the engine in Go](engine#embedding-the-engine-in-go).
- **New SDKs:** every SDK speaks the same [AgentOS protocol](proto), and the [conformance suite](engine/conformance) proves an SDK behaves like the others.

## Examples

Every example is a complete project you can run. New examples are added next to the old ones, so each one stays here to learn from. See [examples/](examples) for how to run them.

| Example | What it shows |
|---|---|
| [Voice assistant (Alisa)](examples/voice-assistant) | An assistant you talk or type to, that can see: speech to text, images, chat with fallback, text to speech |
| [Alisa, the agent](examples/voice-assistant-agent) | The same Alisa rebuilt as an agent: web search and pages, the clock, your screen, reminders as a Python tool, memory between visits, and approvals by voice or typing |
| [Voice GitHub and Slack agent](examples/voice-github-slack-agent) | Wakes when you say "agent", pushes your code to GitHub, tells your Slack community, and asks for approval by voice: `toolbox.computer`, MCP servers and signing in |
| [Embedded engine](engine/examples/embedded) | Running the engine inside a Go program |

## How it works

```
your code ──► SDK ──► AgentOS engine ──► OpenAI · Anthropic · Groq · Ollama · …
                         │
                         ├─ models: quality levels, fallback, circuit breakers, voice, images
                         ├─ agents: the tool loop, helpers, teams, limits, memory
                         ├─ tools: the computer, the web, sandboxes, approvals, action log
                         ├─ MCP servers ──► programs on this computer · servers on the internet
                         └─ drivers ──► your own models and tools, in any language
```

Your code imports a small SDK. The SDK talks to the engine, which runs in the background on the same machine and does the real work: choosing a model, falling back, running the agent's steps and tools, asking people, and keeping track of usage. Because the logic lives in the engine, every SDK behaves the same. The engine is a small kernel running modules ([ADR 0005](docs/adr/0005-kernel-and-extensibility.md)), and each module owns one section of `nexalware.toml`.

## Repository layout

| Path | What it is |
|---|---|
| [`engine/`](engine) | The Go engine and the `nexalware` command-line tool |
| [`proto/`](proto) | The AgentOS protocol every SDK speaks, and the driver protocol |
| [`sdks/python/`](sdks/python) | The Python SDK |
| [`engine/conformance/`](engine/conformance) | The SDK conformance suite |
| [`examples/`](examples) | Example applications |
| [`docs/adr/`](docs/adr) | Architecture decisions: why AgentOS works the way it does |

## Documentation

| Where | What |
|---|---|
| [docs.nexalware.com](https://docs.nexalware.com/docs) | The documentation |
| [nexalware.com/agentos](https://www.nexalware.com/agentos) | The AgentOS website |
| [Python SDK README](sdks/python) | Every Python API, with examples |
| [Engine README](engine) | The engine: commands, configuration, drivers, behaviour |
| [Architecture decisions](docs/adr) | The design, step by step, with what was built |
| [CHANGELOG](CHANGELOG.md) | Every change, by release |

## Troubleshooting

<details>
<summary><b>"The engine is not running"</b></summary>

Start it in your project's folder with `nexalware agentos engine start`, or let the SDK start it on its first call. `nexalware agentos engine status` shows its state, and `nexalware agentos engine logs -f` follows its log in `.nexalware/engine.log`.

</details>

<details>
<summary><b>"The running engine is older than this SDK"</b></summary>

You upgraded the package while an old engine was running. Run `nexalware agentos engine restart`.

</details>

<details>
<summary><b>No model can answer, or "model not found"</b></summary>

1. Check that `.env` has at least one provider key.
2. Run `nexalware agentos models` to see which models are usable.
3. Run `nexalware agentos models check` to update the models your providers offer now.

</details>

<details>
<summary><b>Calls to a tool are rejected</b></summary>

A tool that asks first needs an approver: `Agent(..., approver=ask_in_terminal)` or your own function. Without one, such calls are rejected and the first run warns you. Also check `never` and `agents_can_only_use` under `[tools.permissions]` in `nexalware.toml`.

</details>

<details>
<summary><b>An MCP server "isn't downloaded yet"</b></summary>

Nothing is downloaded by itself. Run the command the message gives, `nexalware agentos mcp install -- <start command>`, which says what it downloads and asks first. Or set `download_if_missing=True`.

</details>

<details>
<summary><b>Signing in needs <code>NEXALWARE_SECRETS_KEY</code></b></summary>

1. Run `nexalware agentos init` again. It adds the key to `.env` and changes nothing else.
2. Run `nexalware agentos engine restart`.

</details>

<details>
<summary><b>The sign-in page's port is in use</b></summary>

Another program is using port 47619.
1. Under `[tools.mcp]` in `nexalware.toml`, set `sign_in_return_address = "http://127.0.0.1:<another port>/nexalware/signed-in"`.
2. Restart the engine.

</details>

<details>
<summary><b>Screenshots are empty, or clicks do nothing, on macOS</b></summary>

macOS asks for Screen Recording and Accessibility permission for the app that runs your program (e.g. Terminal or VS Code). The agent tells the person and opens System Settings at the right place. Allow it there and run again. A locked or sleeping screen also gives empty screenshots.

</details>

Still stuck? See [SUPPORT.md](SUPPORT.md).

## Contributing

Contributions are welcome: bug reports, fixes, documentation, examples and new SDKs. Read [CONTRIBUTING.md](CONTRIBUTING.md) to set up the engine and the SDK, and follow the [Code of Conduct](CODE_OF_CONDUCT.md).

## Support

Questions, bugs and ideas go in [GitHub issues](https://github.com/nexalware/agentos/issues). See [SUPPORT.md](SUPPORT.md).

## Security

Please report security problems privately, never in a public issue. See [SECURITY.md](SECURITY.md).

## License

Licensed under the [Apache License 2.0](LICENSE). Copyright 2026 Nexalware.
