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

**Small, light, and nothing else to install.** The engine is one small program that uses very little memory, so it runs almost anywhere: a laptop, a cloud server, or a small board like a Raspberry Pi. There is no Docker, no database and no server to set up. It works on macOS (Apple silicon and Intel), Linux (x86 and ARM) and Windows.

> **Meet Alisa,** our first example. Talk or type to her, show her pictures or your screen, and she answers out loud. Built on AgentOS in about 300 lines of Python. [See the code.](examples/voice-assistant) Then [Alisa, the agent](examples/voice-assistant-agent): the same Alisa rebuilt as an agent that searches the web, looks at your screen, sets reminders and remembers you.

> [!NOTE]
> **Early preview (0.x).** The Python SDK is ready today. Names and settings may still change between previews; the [CHANGELOG](CHANGELOG.md) lists every change. The TypeScript and Go SDKs come next.

## Contents

- [Use cases](#use-cases)
- [What is ready](#what-is-ready)
- [Quick start](#quick-start)
- [Use cases, with complete code](#use-cases-with-complete-code): terminal, scripts, web, mobile, desktop, Telegram, Slack, Discord, WhatsApp, scheduled jobs, voice, MCP and more
- [Guides](#guides): [models](#talk-to-models) · [voice](#voice) · [agents](#agents) · [teams and crew agents](#teams-and-crew-agents) · [approvals](#actions-that-need-a-yes-first) · [built-in tools](#built-in-tools) · [MCP servers](#mcp-servers) · [tool drivers](#tool-drivers) · [local models](#local-models-with-ollama) · [choosing models](#choosing-models)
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
- **Apps for many users:** customer support, internal assistants and chat bots where each user has their own memory, accounts and limits.
- **Agents that handle money or messages safely:** payments and messages that a person approves first, with a log that records every call and how it ended.
- **Teams of agents:** a writer that asks a researcher, or an agent that splits a big task among crew agents working at the same time.
- **Products on your own hardware:** the engine runs on a laptop, a server or a Raspberry Pi, with local models when there is no internet.

## What is ready

| Area | What you get | Status |
|---|---|---|
| **Models** | One API for OpenAI, Anthropic, Groq, Ollama and any OpenAI-compatible server; quality levels; fallback; circuit breakers; streaming; images | Ready |
| **Voice** | Speech to text, text to speech, every voice listed and previewed, your own order of fallback voices | Ready |
| **Agents** | Your Python functions as tools, streaming, messages during a run, limits on steps, time and cost | Ready |
| **Memory** | Conversations remembered per thread in SQLite, Postgres or not at all; delete one on request | Ready |
| **Approvals and action log** | Tools that ask a person first, amount limits, a log of every sensitive call and its outcome | Ready |
| **Teams and crew agents** | Agents used as tools by other agents; crew agents that split big tasks | Ready |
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

**One task, or a conversation.** `run()` works two ways, and the rule is simple: *give it a message for one task, leave it empty to talk.*

| You write | What happens | Use it for |
|---|---|---|
| `agent.run("Summarise today's sales")` | Does the task, returns the answer, ends. Prints nothing unless you ask. | Programs: web and mobile backends, bots (Telegram, Slack, WhatsApp), scheduled jobs, scripts |
| `agent.run()` | Opens a conversation in the terminal. You type, it answers, it remembers, until you type `/exit`. | A person at the terminal: trying your agent, a personal assistant, coding help |
| `agent.run("Cut my videos", keep_talking=True)` | Does the task, then keeps the conversation open. | Starting a conversation with a first task |

```python
from nexalware_agentos import Agent, toolbox

agent = Agent(tools=[toolbox.computer], title="Alisa")   # title: the name on the conversation screen
agent.run()
```

In a conversation:
- Answers are drawn with headings, lists, tables and coloured code.
- The agent's steps show as they happen, and each answer ends with its model, steps and cost.
- Questions use the approval box. With no `approver`, it asks in the terminal.
- **Enter** sends. **Shift+Enter** starts a new line; in VS Code, Cursor or Windsurf, type `/terminal-setup` once to turn it on (until then use **Option+Enter** on a Mac, **Alt+Enter** elsewhere, or end the line with `\`). Pasted text arrives as one message, and the up arrow brings back earlier messages.
- **Ctrl+C** stops an answer; `/new`, `/cost`, `/help` and `/exit` do what they say.
- The conversation is forgotten when you leave, unless the agent has `memory=True`. Pass `thread="..."` to come back to it later.
- With no person at a terminal (a server, a bot, a scheduled job), `run()` with no message stops at once with an error instead of waiting for typing that never comes.

The engine keeps running until you stop it with `nexalware agentos engine stop`. `nexalware agentos engine status` shows what it is doing. Settings you change later apply on the next call, with no restart.

<!-- This section is copied from docs/use-cases.md; change it there and copy it to README.md and sdks/python/README.md. -->
## Use cases, with complete code

Every example below is complete: every import, every function and every value is in the code, so you can copy it into a file and run it. Pick the one closest to what you are building.

| # | What you are building | Where it runs |
|---|---|---|
| 1 | [Ask a model one question](#1-ask-a-model-one-question) | Anywhere |
| 2 | [Talk with your agent in the terminal](#2-talk-with-your-agent-in-the-terminal) | Terminal |
| 3 | [Do one task from a script](#3-do-one-task-from-a-script) | Scripts |
| 4 | [Give the agent your own tools](#4-give-the-agent-your-own-tools) | Anywhere |
| 5 | [Tools that need a yes first, including money](#5-tools-that-need-a-yes-first-including-money) | Anywhere |
| 6 | [An assistant that works on your computer](#6-an-assistant-that-works-on-your-computer) | Terminal |
| 7 | [Research on the web with crew agents](#7-research-on-the-web-with-crew-agents) | Anywhere |
| 8 | [Remember each conversation](#8-remember-each-conversation) | Anywhere |
| 9 | [A team of agents](#9-a-team-of-agents) | Anywhere |
| 10 | [Connect GitHub, Slack and other services (MCP)](#10-connect-github-slack-and-other-services-mcp) | Anywhere |
| 11 | [Tools written in another language (drivers)](#11-tools-written-in-another-language-drivers) | Anywhere |
| 12 | [Pictures: let the agent look](#12-pictures-let-the-agent-look) | Anywhere |
| 13 | [A voice assistant](#13-a-voice-assistant) | Computer with speakers |
| 14 | [A web app backend (FastAPI)](#14-a-web-app-backend-fastapi) | Server |
| 15 | [A mobile app](#15-a-mobile-app) | Phone + server |
| 16 | [A desktop app](#16-a-desktop-app) | Desktop |
| 17 | [A Telegram bot](#17-a-telegram-bot) | Server |
| 18 | [A Slack bot](#18-a-slack-bot) | Server |
| 19 | [A Discord bot](#19-a-discord-bot) | Server |
| 20 | [A WhatsApp bot](#20-a-whatsapp-bot) | Server |
| 21 | [A scheduled job](#21-a-scheduled-job) | Server or computer |
| 22 | [Work through many files](#22-work-through-many-files) | Scripts |
| 23 | [Show progress in your own app](#23-show-progress-in-your-own-app) | Any app |
| 24 | [Approvals and notices in your own app](#24-approvals-and-notices-in-your-own-app) | Any app |
| 25 | [Limits and cost per customer](#25-limits-and-cost-per-customer) | Apps for many users |
| 26 | [See everything the agent did](#26-see-everything-the-agent-did) | Anywhere |
| 27 | [Handle errors](#27-handle-errors) | Anywhere |
| 28 | [Free models on your own computer, even offline](#28-free-models-on-your-own-computer-even-offline) | Computer, Raspberry Pi |
| 29 | [The engine on another computer](#29-the-engine-on-another-computer) | Server, Raspberry Pi |

**Before any example, once per project:**

```bash
pip install nexalware-agentos
nexalware agentos init                 # creates .env, nexalware.toml and AGENTOS.md, starts the engine
# put a key in .env, e.g. GROQ_API_KEY=your-key
nexalware agentos models check         # finds and tests the models your key can use
```

Examples that need another library say so at the top, with the line to install it.

### 1. Ask a model one question

No agent, no tools: one question, one answer. `nexalware/small`, `nexalware/standard` and `nexalware/frontier` pick the best model you have at that level and fall back to another if it fails.

```python
from nexalware_agentos import models

reply = models.chat("nexalware/small", "Write a one-line welcome for a bakery website.")
print(reply.text)
print(reply.model, reply.usage.input_tokens, reply.usage.output_tokens)

for piece in models.stream("nexalware/small", "Count from 1 to 5, slowly."):
    print(piece, end="", flush=True)
print()
```

### 2. Talk with your agent in the terminal

`run()` with no message opens a conversation: you type, it answers and remembers, until you type `/exit`. Use `title` to put your own name on the screen.

```python
from nexalware_agentos import Agent, toolbox

agent = Agent(
    instructions="You are a helpful assistant. Keep answers short.",
    tools=[toolbox.computer],
    title="Alisa",
)
agent.run()
```

Start with a task and keep talking afterwards:

```python
from nexalware_agentos import Agent, toolbox

agent = Agent(tools=[toolbox.computer])
agent.run("List the five biggest files in this folder.", keep_talking=True)
```

### 3. Do one task from a script

Give `run()` a message: it does the task, returns the answer and ends. Nothing is printed unless you print it.

```python
from nexalware_agentos import Agent

agent = Agent(instructions="You write clear, friendly emails.")
reply = agent.run("Write a short email inviting the team to Friday's lunch at 1pm.")

print(reply.text)
print(f"{reply.steps} steps, {reply.tool_calls} tool calls")
if reply.cost_usd is not None:
    print(f"cost: ${reply.cost_usd:.4f}")
```

### 4. Give the agent your own tools

Any Python function with type hints and a docstring becomes a tool. The docstring tells the model what it does and what each argument means.

```python
from nexalware_agentos import Agent

ORDERS = {
    "A-1042": "shipped on Monday, arriving Thursday",
    "A-1043": "being packed",
}


def order_status(order_id: str) -> str:
    """Look up where an order is.

    Args:
        order_id: The order number, e.g. A-1042.
    """
    return ORDERS.get(order_id, "no order with that number")


def store_hours(day: str) -> str:
    """Say when the store is open on a day.

    Args:
        day: A day of the week, e.g. Saturday.
    """
    return "10am to 4pm" if day.lower() in ("saturday", "sunday") else "9am to 6pm"


agent = Agent(
    instructions="You answer customers of Ada's Shop. Be brief and kind.",
    tools=[order_status, store_hours],
)
print(agent.run("Where is order A-1042, and are you open on Saturday?").text)
```

A tool can also know who it works for. Add a `ToolContext` parameter; the model never sees it:

```python
from nexalware_agentos import Agent, Labels, ToolContext

BALANCES = {"ada": 120.0, "tunde": 45.5}


def my_balance(context: ToolContext) -> str:
    """Tell the customer their account balance."""
    return f"${BALANCES.get(context.user, 0.0):.2f}"


agent = Agent(tools=[my_balance])
print(agent.run("What is my balance?", labels=Labels(user="ada")).text)
```

### 5. Tools that need a yes first, including money

`approval=True` makes a tool ask a person before it runs. Money tools also say which argument is the amount, so the engine can cap it and log every call.

```python
from nexalware_agentos import Agent, ask_in_terminal, tool


@tool(approval=True, effects=["messages"])
def send_email(to: str, subject: str, body: str) -> str:
    """Send an email.

    Args:
        to: The address to send to.
        subject: The subject line.
        body: The message.
    """
    print(f"(pretend) email to {to}: {subject}")
    return "sent"


@tool(approval=True, effects=["money"], amount="amount", max_amount=100, max_total=300)
def refund(order_id: str, amount: float) -> str:
    """Refund part or all of an order.

    Args:
        order_id: The order number.
        amount: How much to refund, in US dollars.
    """
    return f"refunded ${amount:.2f} for {order_id}"


agent = Agent(
    instructions="You handle refunds for damaged items only, then email the customer.",
    tools=[send_email, refund],
    approver=ask_in_terminal,
)
print(agent.run("Order A-1042 arrived broken. Refund $40 and email ada@example.com.").text)
```

- `ask_in_terminal` shows each call in a box and waits for `y` (yes once), `a` (yes for this task), `n` (no) or `x` (no for this task).
- `max_amount=100`: no single refund over $100 is ever made. `max_total=300`: no more than $300 in one task.
- Every call that needed a yes is kept in the action log: see [26](#26-see-everything-the-agent-did).

### 6. An assistant that works on your computer

`toolbox.computer` lets the agent run commands, read and change files, read web pages and more. It works freely in the folder your program runs in and asks you before anything risky: deleting, other folders, the internet from a command, or installing software.

```python
from nexalware_agentos import Agent, ask_in_terminal, toolbox

agent = Agent(
    instructions="You help me keep my projects tidy. Explain what you did at the end.",
    tools=[toolbox.computer(can_only_use=["~/projects", "~/Documents"])],
    approver=ask_in_terminal,
    stream=True,
)
agent.run("Find the alisa videos in ~/Documents and cut each one to 30 seconds.")
```

| Option | What it does |
|---|---|
| `can_only_use=[...]` | The only folders it may read or change |
| `never_use_these_tools=["clipboard"]` | Parts it never gets |
| `ask="everything"` | Ask before every action, even reading |
| `start_in_folder="~/projects/site"` (on `Agent`) | Work somewhere other than your program's folder |

Only some parts? Use `toolbox.files`, `toolbox.terminal`, `toolbox.web_fetch`, `toolbox.web_search`, `toolbox.screenshot`, `toolbox.clipboard`, `toolbox.open`, `toolbox.notify` or `toolbox.clock` on their own.

### 7. Research on the web with crew agents

For a big request with separate parts, the agent starts **crew agents** that work at the same time, then combines what they found. You write nothing extra.

```python
from nexalware_agentos import Agent, toolbox

agent = Agent(
    instructions="You research prices carefully and give sources.",
    tools=[toolbox.web_search, toolbox.web_fetch],
    crew_agents=4,
    max_cost_usd=0.50,
)
reply = agent.run("Compare the price of a 50kg bag of rice in Lagos, Nairobi and Accra this month.")

print(reply.text)
for crew_agent in reply.crew_agents:
    print(f"- {crew_agent.task}: {crew_agent.outcome}, {crew_agent.seconds:.0f}s")
```

`crew_agents=0` turns them off. They share the agent's tools, time, budget and approver.

### 8. Remember each conversation

With `memory=True`, the agent remembers everything said in a `thread`. Use one thread per user or per chat.

```python
from nexalware_agentos import Agent

agent = Agent(instructions="You are a friendly travel helper.", memory=True)

agent.run("Hi, I'm Ada. I'm flying to Lagos on Friday.", thread="chat-ada")
print(agent.run("Where am I going, and when?", thread="chat-ada").text)

deleted = agent.forget("chat-ada")
print(f"forgot {deleted} messages")
```

Messages are kept in `.nexalware/agentos.db` by default. Use Postgres or no memory at all with `[memory]` in `nexalware.toml`.

### 9. A team of agents

One agent can use others as tools. Each gets a name and a description of when to use it.

```python
from nexalware_agentos import Agent, toolbox

researcher = Agent(
    name="researcher",
    instructions="Find facts with sources. Answer in short notes.",
    tools=[toolbox.web_search, toolbox.web_fetch],
)
writer = Agent(
    name="writer",
    instructions="Write clear, warm blog posts from notes.",
)
editor = Agent(
    name="editor",
    instructions="Plan the post, ask the researcher for facts, then ask the writer to draft it.",
    tools=[
        researcher.as_tool("Finds facts on a topic, with sources."),
        writer.as_tool("Writes a blog post from notes."),
    ],
)
print(editor.run("Write a 300-word post about solar power in Nigeria.").text)
```

### 10. Connect GitHub, Slack and other services (MCP)

MCP servers offer ready-made tools from other services. Any MCP server works, on your computer or on the internet. Every tool asks first unless you list it in `run_without_asking`.

```python
from nexalware_agentos import MCP, Agent, ask_in_terminal

notes = MCP("notes", start_command="npx @modelcontextprotocol/server-filesystem ~/notes")
github = MCP(
    "github",
    url="https://api.githubcopilot.com/mcp/",
    headers={"Authorization": "Bearer {GITHUB_TOKEN}"},
    run_without_asking=["get_me", "list_commits"],
    never_use_these_tools=["delete_file"],
)

print(notes.check())
print(github.check())

agent = Agent(tools=[notes, github], approver=ask_in_terminal)
print(agent.run("Which of my notes mention the release? Then list this week's commits.").text)
```

`{GITHUB_TOKEN}` is read from `.env`, so put `GITHUB_TOKEN=...` there. To let each user sign in with their own account in the browser instead of a token:

```python
import webbrowser

from nexalware_agentos import MCP, Agent, Labels, SignInRequest


def show_link(request: SignInRequest) -> None:
    print(f"{request.user}, please sign in to {request.server} at {request.site}:")
    print(request.link)
    webbrowser.open(request.link)


github = MCP("github", url="https://api.githubcopilot.com/mcp/", each_user_has_own_account=True)
agent = Agent(tools=[github], ask_to_sign_in=show_link)
print(agent.run("List my open pull requests.", labels=Labels(user="ada")).text)
```

### 11. Tools written in another language (drivers)

A tool driver is a program in any language that gives tools to agents. Make one, add it to `nexalware.toml`, and use it from Python:

```bash
nexalware agentos driver new weather -kind tool       # writes a starter driver in Go
nexalware agentos driver test -kind tool -- ./weather  # checks it follows the rules
```

```toml
# nexalware.toml
[drivers.weather]
kind = "tool"
command = ["./weather"]
secrets = ["WEATHER_API_KEY"]
```

```python
from nexalware_agentos import Agent, Driver, ask_in_terminal

agent = Agent(tools=[Driver("weather")], approver=ask_in_terminal)
print(agent.run("Should I take an umbrella in Lagos today?").text)
```

### 12. Pictures: let the agent look

Send images with any message. The engine picks a model that can see.

```python
from nexalware_agentos import Agent, Image

agent = Agent(instructions="You check receipts for mistakes.")
reply = agent.run(
    "Is the total on this receipt right?",
    images=[Image.open("receipt.jpg")],
)
print(reply.text)
```

`Image.from_bytes(data)` works for pictures that arrive from an upload or an API instead of a file.

### 13. A voice assistant

Turn speech into text, let the agent answer, and speak the answer.

```python
from nexalware_agentos import Agent, audio

agent = Agent(instructions="You answer in two short sentences.", memory=True)

heard = audio.transcribe("question.wav")
print("You said:", heard.text)

reply = agent.run(heard.text, thread="kitchen-speaker")
print("Agent:", reply.text)

speech = audio.speak(reply.text)
speech.save("answer.wav")
speech.play()
```

`audio.list_voices()` lists the voices you can use; pass one with `audio.speak(text, voice="nova")`. To record from the microphone, install `pip install sounddevice soundfile` and save the recording as `question.wav` first:

```python
import sounddevice
import soundfile

SECONDS = 5
RATE = 16_000

recording = sounddevice.rec(SECONDS * RATE, samplerate=RATE, channels=1)
sounddevice.wait()
soundfile.write("question.wav", recording, RATE)
```

### 14. A web app backend (FastAPI)

Install: `pip install fastapi uvicorn`. Each user gets their own conversation, the answer streams to the browser as it is written, and every cost is recorded under that user.

```python
from collections.abc import AsyncIterator

from fastapi import FastAPI
from fastapi.responses import StreamingResponse
from pydantic import BaseModel

from nexalware_agentos import Agent, Labels

app = FastAPI()
agent = Agent(
    name="shopbot",
    instructions="You are ShopBot, the friendly assistant of Ada's Shop.",
    memory=True,
    max_cost_usd=0.20,
)


class ChatIn(BaseModel):
    message: str


@app.post("/chat/{user_id}")
async def chat(user_id: str, body: ChatIn) -> StreamingResponse:
    async def words() -> AsyncIterator[str]:
        labels = Labels(user=user_id, thread=f"web-{user_id}")
        async for piece in agent.astream(body.message, labels=labels):
            yield piece

    return StreamingResponse(words(), media_type="text/plain")


@app.post("/chat/{user_id}/reply")
async def chat_whole(user_id: str, body: ChatIn) -> dict[str, object]:
    reply = await agent.arun(body.message, labels=Labels(user=user_id, thread=f"web-{user_id}"))
    return {"text": reply.text, "cost_usd": reply.cost_usd}
```

Run it with `uvicorn main:app --reload`, then try `curl -X POST localhost:8000/chat/ada/reply -H "Content-Type: application/json" -d '{"message": "Hi!"}'`.

### 15. A mobile app

A phone app never talks to the agent engine directly. It calls your backend, as it calls any API. Use the FastAPI backend from [14](#14-a-web-app-backend-fastapi) and add approvals: the agent waits while the person taps Yes or No on their phone.

```python
import asyncio

from fastapi import FastAPI
from pydantic import BaseModel

from nexalware_agentos import Agent, Approval, ApprovalRequest, Labels, tool

app = FastAPI()
waiting: dict[str, asyncio.Future[bool]] = {}
questions: dict[str, list[dict[str, str]]] = {}


@tool(approval=True, effects=["money"], amount="amount", max_amount=50)
def top_up(amount: float) -> str:
    """Top up the customer's phone credit.

    Args:
        amount: How much, in US dollars.
    """
    return f"topped up ${amount:.2f}"


async def ask_on_phone(request: ApprovalRequest) -> Approval:
    future: asyncio.Future[bool] = asyncio.get_running_loop().create_future()
    waiting[request.id] = future
    questions.setdefault(request.user, []).append({"id": request.id, "question": request.summary})
    approved = await future
    return Approval(approved, approver="phone")


agent = Agent(tools=[top_up], approver=ask_on_phone, memory=True)


class ChatIn(BaseModel):
    message: str


class Answer(BaseModel):
    yes: bool


@app.post("/chat/{user_id}")
async def chat(user_id: str, body: ChatIn) -> dict[str, object]:
    reply = await agent.arun(body.message, labels=Labels(user=user_id, thread=f"phone-{user_id}"))
    return {"text": reply.text}


@app.get("/questions/{user_id}")
async def pending(user_id: str) -> list[dict[str, str]]:
    return questions.pop(user_id, [])


@app.post("/approve/{approval_id}")
async def approve(approval_id: str, answer: Answer) -> dict[str, bool]:
    future = waiting.pop(approval_id, None)
    if future is not None and not future.done():
        future.set_result(answer.yes)
    return {"ok": future is not None}
```

The phone app, in any language, does three things. In JavaScript (React Native or a web page) it looks like this:

```javascript
const server = "https://your-server.example.com";

async function send(userId, message) {
  const response = await fetch(`${server}/chat/${userId}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ message }),
  });
  return (await response.json()).text;
}

async function checkQuestions(userId) {
  const response = await fetch(`${server}/questions/${userId}`);
  return await response.json();          // [{ id, question }], show each with Yes / No buttons
}

async function answer(approvalId, yes) {
  await fetch(`${server}/approve/${approvalId}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ yes }),
  });
}
```

### 16. A desktop app

A window with a chat box, using `tkinter`, which comes with Python. The agent works in the background so the window never freezes, and approvals appear as Yes / No dialogs.

```python
import queue
import threading
import tkinter as tk
from tkinter import messagebox, scrolledtext

from nexalware_agentos import Agent, ApprovalRequest, toolbox

root = tk.Tk()
root.title("My Assistant")
chat_view = scrolledtext.ScrolledText(root, width=80, height=24, wrap=tk.WORD)
chat_view.pack(padx=8, pady=8)
entry = tk.Entry(root, width=80)
entry.pack(padx=8, pady=(0, 8))
updates: queue.Queue[str] = queue.Queue()


def ask_in_window(request: ApprovalRequest) -> bool:
    answer: queue.Queue[bool] = queue.Queue()
    root.after(0, lambda: answer.put(messagebox.askyesno("Allow this?", request.summary)))
    return answer.get()


agent = Agent(tools=[toolbox.files], approver=ask_in_window, memory=True)


def work(message: str) -> None:
    agent.run(message, thread="desktop", on_text=updates.put)
    updates.put("\n\n")


def send(event: object = None) -> None:
    message = entry.get().strip()
    if message:
        entry.delete(0, tk.END)
        chat_view.insert(tk.END, f"You: {message}\nAgent: ")
        threading.Thread(target=work, args=(message,), daemon=True).start()


def show_updates() -> None:
    while not updates.empty():
        chat_view.insert(tk.END, updates.get())
        chat_view.see(tk.END)
    root.after(50, show_updates)


entry.bind("<Return>", send)
show_updates()
root.mainloop()
```

### 17. A Telegram bot

Install: `pip install python-telegram-bot`. Get a bot token from [@BotFather](https://t.me/BotFather) and put `TELEGRAM_BOT_TOKEN=...` in your environment.

```python
import os

from telegram import Update
from telegram.ext import Application, ContextTypes, MessageHandler, filters

from nexalware_agentos import Agent, Labels

agent = Agent(
    name="telegram_helper",
    instructions="You are a helpful assistant in a Telegram chat. Keep answers short.",
    memory=True,
    max_cost_usd=0.10,
)


async def on_message(update: Update, context: ContextTypes.DEFAULT_TYPE) -> None:
    if update.message is None or update.message.text is None or update.effective_chat is None:
        return
    chat_id = str(update.effective_chat.id)
    reply = await agent.arun(update.message.text, labels=Labels(user=chat_id, thread=f"tg-{chat_id}"))
    await update.message.reply_text(reply.text)


app = Application.builder().token(os.environ["TELEGRAM_BOT_TOKEN"]).build()
app.add_handler(MessageHandler(filters.TEXT & ~filters.COMMAND, on_message))
app.run_polling()
```

### 18. A Slack bot

Install: `pip install slack_bolt`. Create a Slack app with Socket Mode on, and put `SLACK_BOT_TOKEN=xoxb-...` and `SLACK_APP_TOKEN=xapp-...` in your environment.

```python
import os
from typing import Any

from slack_bolt import App, Say
from slack_bolt.adapter.socket_mode import SocketModeHandler

from nexalware_agentos import Agent, Labels

agent = Agent(
    name="slack_helper",
    instructions="You help our team in Slack. Use short paragraphs and bullet points.",
    memory=True,
)
app = App(token=os.environ["SLACK_BOT_TOKEN"])


@app.event("app_mention")
def on_mention(event: dict[str, Any], say: Say) -> None:
    thread = event.get("thread_ts", event["ts"])
    reply = agent.run(event["text"], labels=Labels(user=event["user"], thread=f"slack-{thread}"))
    say(text=reply.text, thread_ts=thread)


SocketModeHandler(app, os.environ["SLACK_APP_TOKEN"]).start()
```

### 19. A Discord bot

Install: `pip install discord.py`. Create a bot in the Discord developer portal, turn on the Message Content intent, and put `DISCORD_BOT_TOKEN=...` in your environment.

```python
import os

import discord

from nexalware_agentos import Agent, Labels

agent = Agent(
    name="discord_helper",
    instructions="You are a friendly helper in a Discord server.",
    memory=True,
)
intents = discord.Intents.default()
intents.message_content = True
client = discord.Client(intents=intents)


@client.event
async def on_message(message: discord.Message) -> None:
    if message.author.bot or client.user not in message.mentions:
        return
    async with message.channel.typing():
        reply = await agent.arun(
            message.content,
            labels=Labels(user=str(message.author.id), thread=f"discord-{message.channel.id}"),
        )
    await message.reply(reply.text[:2000])


client.run(os.environ["DISCORD_BOT_TOKEN"])
```

### 20. A WhatsApp bot

Install: `pip install flask twilio`. Set up a Twilio WhatsApp sender, point its incoming-message webhook at `https://your-server/whatsapp`, and put `TWILIO_ACCOUNT_SID`, `TWILIO_AUTH_TOKEN` and `TWILIO_WHATSAPP_FROM` (e.g. `whatsapp:+14155238886`) in your environment. The webhook answers at once and the agent replies when it is done, since agents can take longer than a webhook may wait.

```python
import os
import threading

from flask import Flask, request
from twilio.rest import Client

from nexalware_agentos import Agent, Labels

agent = Agent(
    name="whatsapp_helper",
    instructions="You are a helpful assistant on WhatsApp. Keep answers under 100 words.",
    memory=True,
)
twilio = Client(os.environ["TWILIO_ACCOUNT_SID"], os.environ["TWILIO_AUTH_TOKEN"])
app = Flask(__name__)


def answer(sender: str, text: str) -> None:
    reply = agent.run(text, labels=Labels(user=sender, thread=f"wa-{sender}"))
    twilio.messages.create(from_=os.environ["TWILIO_WHATSAPP_FROM"], to=sender, body=reply.text)


@app.post("/whatsapp")
def incoming() -> tuple[str, int]:
    sender = request.form["From"]
    text = request.form.get("Body", "")
    threading.Thread(target=answer, args=(sender, text), daemon=True).start()
    return "", 204


if __name__ == "__main__":
    app.run(port=5000)
```

### 21. A scheduled job

A script that runs on a timer, here every morning at 7, and emails the result. Put `SMTP_HOST`, `SMTP_USER`, `SMTP_PASSWORD` and `REPORT_TO` in your environment.

```python
import os
import smtplib
from email.message import EmailMessage

from nexalware_agentos import Agent, toolbox

agent = Agent(
    instructions="You write a short morning news summary for a busy founder.",
    tools=[toolbox.web_search, toolbox.web_fetch],
    max_cost_usd=0.50,
)
reply = agent.run("Summarise today's top 5 African tech news stories in 5 short bullets, with links.")

email = EmailMessage()
email["Subject"] = "Your morning news"
email["From"] = os.environ["SMTP_USER"]
email["To"] = os.environ["REPORT_TO"]
email.set_content(reply.text)

with smtplib.SMTP_SSL(os.environ["SMTP_HOST"], 465) as smtp:
    smtp.login(os.environ["SMTP_USER"], os.environ["SMTP_PASSWORD"])
    smtp.send_message(email)
```

Run it every day at 7am:

```bash
# macOS and Linux: run `crontab -e` and add this line
0 7 * * * cd /path/to/project && /path/to/python morning_news.py

# Windows: run once in a terminal
schtasks /Create /SC DAILY /ST 07:00 /TN "Morning news" /TR "C:\path\to\python.exe C:\path\to\project\morning_news.py"
```

### 22. Work through many files

The same task on every file in a folder, with a cost limit for each file. `toolbox.files` with `can_only_use` keeps the agent inside that folder.

```python
from pathlib import Path

from nexalware_agentos import Agent, toolbox

folder = Path("~/invoices").expanduser()
agent = Agent(
    instructions="You read invoices and add a line to totals.csv: file name, company, total.",
    tools=[toolbox.files(can_only_use=[str(folder)])],
    start_in_folder=folder,
    max_cost_usd=0.05,
)

spent = 0.0
for pdf in sorted(folder.glob("*.pdf")):
    reply = agent.run(f"Read {pdf.name} and add its line to totals.csv.")
    spent += reply.cost_usd or 0.0
    print(f"{pdf.name}: {reply.text}")
print(f"Total cost: ${spent:.4f}")
```

With no approver, anything that would need a yes is refused, so an unattended script cannot do anything risky.

### 23. Show progress in your own app

`stream(..., events=True)` gives each step as it happens: text, progress in plain words, tool calls, approvals, and the final reply. A web page, phone app or terminal can draw them however it likes.

```python
from nexalware_agentos import Agent, toolbox

agent = Agent(tools=[toolbox.web_search, toolbox.web_fetch])

with agent.stream("Find three cheap flights from Lagos to Nairobi next month.", events=True) as run:
    for event in run:
        if event.kind == "started":
            print("[working]")
        elif event.kind == "text":
            print(event.text, end="", flush=True)
        elif event.kind == "progress":
            print(f"\n[{event.progress}] {event.message}")
        elif event.kind == "tool_call":
            print(f"\n[tool] {event.tool} {event.arguments}")
        elif event.kind == "done" and event.reply is not None:
            print(f"\n[done] {event.reply.steps} steps, ${event.reply.cost_usd or 0:.4f}")
```

Add a message while it works, or stop it:

```python
import threading

from nexalware_agentos import Agent

agent = Agent()
run = agent.stream("Plan a 5-day trip to Kenya.")
threading.Timer(3.0, lambda: run.send("Make it 3 days instead.", interrupt=True)).start()
for piece in run:
    print(piece, end="", flush=True)
print()
```

`run.cancel()` stops a run at once.

### 24. Approvals and notices in your own app

An approver is any function that gets an `ApprovalRequest` and returns `True`, `False` or an `Approval`. A notifier is any function that gets a `Notice`, such as a file the agent changed. Send them wherever your person is.

```python
from nexalware_agentos import Agent, Approval, ApprovalRequest, Notice, toolbox

ALWAYS_FINE = {"read_file", "list_folder"}


def my_approver(request: ApprovalRequest) -> Approval:
    if request.tool in ALWAYS_FINE:
        return Approval(True, approver="rules")
    print(f"The agent wants to {request.asks or 'use ' + request.tool}: {request.summary}")
    if request.amount is not None and request.amount > 20:
        return Approval(False, reason="over my $20 limit", approver="rules")
    yes = input("Allow? [y/N] ").strip().lower() == "y"
    return Approval(yes, for_run=yes and request.can_approve_for_run, approver="me")


def my_notifier(notice: Notice) -> None:
    print(f"[{notice.kind}] {notice.message}")
    if notice.diff:
        print(notice.diff)


agent = Agent(tools=[toolbox.computer], approver=my_approver, notifier=my_notifier)
print(agent.run("Tidy up the notes folder: merge duplicate files.").text)
```

### 25. Limits and cost per customer

Limits are enforced by the engine. `Labels` put every call's cost under a customer, a conversation and a run in the engine's usage records.

```python
from nexalware_agentos import Agent, Labels

agent = Agent(
    instructions="You answer customer questions.",
    max_steps=10,
    timeout=60,
    max_cost_usd=0.05,
)
reply = agent.run(
    "What is your refund policy?",
    labels=Labels(user="customer-42", thread="ticket-981"),
)

print(reply.text)
print("incomplete:", reply.incomplete)
print("tokens in/out:", reply.usage.input_tokens, reply.usage.output_tokens)
print("cost:", reply.cost_usd)
```

`nexalware agentos engine logs` shows one usage line per model call and per run, with the user, thread and cost, and never the messages.

### 26. See everything the agent did

Every call that needed a yes, such as a payment or a message, is kept in a permanent action log.

```python
from nexalware_agentos import actions

for action in actions.list(limit=20):
    print(action.created, action.tool, action.status, action.approver, action.amount)

refunds = actions.list(status="done", user="customer-42")
print(f"{len(refunds)} finished actions for customer-42")
```

From the terminal: `nexalware agentos actions list` and `nexalware agentos actions show <id>`.

### 27. Handle errors

Every failure is a `NexalwareError` with a stable `code` you can check.

```python
import time

from nexalware_agentos import Agent, EngineUnavailableError, NexalwareError

agent = Agent(max_cost_usd=0.10)

try:
    reply = agent.run("Summarise the history of Lagos in 3 sentences.")
    print(reply.text)
except EngineUnavailableError:
    print("The engine is not running. Start it with: nexalware agentos engine start")
except NexalwareError as error:
    if error.code == "upstream_rate_limited" and error.retry_after:
        time.sleep(error.retry_after)
        print(agent.run("Summarise the history of Lagos in 3 sentences.").text)
    elif error.code == "limit_exceeded":
        print("It hit a limit (steps, time or cost):", error)
    else:
        print(f"Failed ({error.code}): {error}")
```

### 28. Free models on your own computer, even offline

Ollama runs models on your own computer, free and private. Nothing downloads unless you run these commands:

```bash
nexalware agentos ollama install
nexalware agentos ollama pull qwen3:8b
# add OLLAMA_BASE_URL=http://127.0.0.1:11434/v1 to .env
nexalware agentos models check
```

```python
from nexalware_agentos import Agent, toolbox

agent = Agent(
    model="ollama/qwen3:8b",
    instructions="You help me with files on this computer.",
    tools=[toolbox.files],
)
print(agent.run("How many text files are in this folder?").text)
```

Leave `model` out to let the engine use your local model when it is the best you have, and a provider's model when one is set up.

### 29. The engine on another computer

The engine can run on a server or a small board such as a Raspberry Pi, with your program on another computer. Only do this on a private network or a VPN.

On the computer that runs the engine, in `nexalware.toml` and `.env`:

```toml
[engine]
listen = "tcp:0.0.0.0:7701"
```

```bash
# .env: a long random secret, the same on both computers
NEXALWARE_ENGINE_TOKEN=change-me-to-a-long-random-secret
```

Then run `nexalware agentos engine restart`. On the computer with your program:

```python
import os

from nexalware_agentos import Agent, Engine

engine = Engine(address="tcp:192.168.1.50:7701", token=os.environ["NEXALWARE_ENGINE_TOKEN"])
agent = Agent(instructions="You are a home assistant.", engine=engine)
print(agent.run("Good morning! What can you do?").text)
```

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
from nexalware_agentos import Agent


def weather(city: str) -> str:
    """Get today's weather in a city.

    Args:
        city: The city's name, e.g. Lagos.
    """
    return f"{city}: 31°C and sunny"


agent = Agent(instructions="You are a friendly travel helper.", tools=[weather], memory=True)
chat_id = "chat-ada"

agent.run("I'm flying to Lagos on Friday.", thread=chat_id)
print(agent.run("What's the weather where I'm going?", thread=chat_id).text)   # it remembers Lagos

for text in agent.stream("Plan my trip", thread=chat_id):          # words as they are written
    print(text, end="", flush=True)
print()

run = agent.stream("Plan a trip to Lagos")
run.send("Make it a weekend trip", interrupt=True)                  # the person adds a message mid-run
for text in run:
    print(text, end="", flush=True)
```

- **Limits:** `max_steps`, `timeout` and `max_cost_usd`, enforced by the engine. Each reply says how many steps and tool calls the run took, its `usage` and its `cost_usd`.
- **Async apps:** `await agent.arun(...)` and `async for text in agent.astream(...)`.
- **Every step:** `agent.stream(..., events=True)` gives tool calls, progress, approvals and sign-ins as `AgentEvent`s.
- **Memory:** `memory=True` keeps each conversation (`thread`) in the store the owner chose: a private SQLite file by default, Postgres, or none. `agent.forget(thread)` deletes one. Images are never kept.
- **Tools:** use `@tool(parallel=False)` for a function that must never run twice at once. A `ToolContext` parameter tells a tool which user and conversation it works for.
- **From the terminal:** `nexalware agentos run "task"` tries an agent and shows its steps and cost.

### Teams and crew agents

```python
from nexalware_agentos import Agent, toolbox

researcher = Agent(
    name="researcher",
    instructions="Find facts and cite them.",
    tools=[toolbox.web_search, toolbox.web_fetch],
)
writer = Agent(name="writer", tools=[researcher.as_tool("Finds facts on the web.")])
print(writer.run("Write a short brief on soil sensors.").text)
```

- An agent used as a tool sees only the task it was given. Its time and cost count towards the caller's limits, and teams nest at most 3 levels deep.
- **Crew agents:** for a request with independent parts, an agent can start crew agents that work at the same time and combine their answers, with no extra code. They share the agent's limits and approver. `crew_agents=0` turns them off.

### Actions that need a yes first

```python
from nexalware_agentos import Agent, ToolContext, actions, ask_in_terminal, tool

SENT: dict[str, str] = {}


@tool(approval=True, effects=["money"], amount="amount", max_amount=500, max_total=1000)
def send_money(to: str, amount: float, context: ToolContext) -> str:
    """Send money to a saved payee.

    Args:
        to: The payee's saved name.
        amount: How much to send, in US dollars.
    """
    if context.idempotency_key in SENT:                   # the same call never pays twice
        return SENT[context.idempotency_key]
    SENT[context.idempotency_key] = f"sent ${amount:.2f} to {to}"
    return SENT[context.idempotency_key]


agent = Agent(tools=[send_money], approver=ask_in_terminal)   # or your own function, e.g. a button in your app
print(agent.run("Send $25 to Tunde for lunch.").text)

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
| `toolbox.record_screen` | Record a video of the screen in the background, up to an hour, while you carry on; it stops by itself or when you say stop; asks every time |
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
from nexalware_agentos import Agent, Driver, ask_in_terminal

agent = Agent(tools=[Driver("weather", ask_before_using=["send_alert"])], approver=ask_in_terminal)
print(agent.run("Warn the team if it will rain in Lagos.").text)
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
                         ├─ agents: the tool loop, crew agents, teams, limits, memory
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

Questions, bugs and ideas go in [GitHub issues](https://github.com/nexalware/nexalware-agentos/issues). See [SUPPORT.md](SUPPORT.md).

## Security

Please report security problems privately, never in a public issue. See [SECURITY.md](SECURITY.md).

## License

Licensed under the [Apache License 2.0](LICENSE). Copyright 2026 Nexalware.
