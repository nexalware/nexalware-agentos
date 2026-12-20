# Nexalware AgentOS for Python

**Nexalware AgentOS: the safe way to run AI agents.** Agents ask permission before risky actions, run in a sandbox, and switch to another provider when one fails.

Nexalware AgentOS is an open-source agent OS. A small engine runs on your own machine or server, and your code talks to it through this SDK. Your keys, prompts and data never pass through Nexalware.

**Website:** [nexalware.com/agentos](https://www.nexalware.com/agentos) · **Documentation:** [docs.nexalware.com](https://docs.nexalware.com/docs/agentos)

What this SDK gives you:

- **Models:** one API for OpenAI, Anthropic, Groq, Ollama and any OpenAI-compatible endpoint; quality tiers (`nexalware/frontier`, `nexalware/standard`, `nexalware/small`, plus `nexalware/agent`); automatic fallback so the conversation continues; circuit breakers; streaming that stops billing when you stop reading; images
- **Voice:** speech to text and text to speech, with your own order of fallback voices
- **Agents:** your functions as tools, streaming, messages during a run, limits on steps, time and cost, crew agents and teams
- **Memory:** conversations kept per thread, deleted on request
- **Approvals and the action log:** tools that ask a person first, amount limits, a record of every sensitive call
- **The toolbox:** `toolbox.computer` lets an agent use the terminal, files, screen, clipboard and web, in a sandbox
- **MCP servers:** any MCP server in one line, with signing in to accounts

Workflows, agent-to-agent (A2A) and the TypeScript and Go SDKs are coming next.

## Install

```bash
pip install nexalware-agentos
nexalware agentos init
```

The engine comes inside this package: one small, light program with nothing else to install, so it runs on a laptop, a server or a small board like a Raspberry Pi. `nexalware agentos init` sets up your project:
- creates `.env` for your keys, with every supported provider listed (fill in one; the rest are optional)
- creates `nexalware.toml` with every engine setting (timeouts, fallback models, providers, drivers) at its default, ready to change
- adds `.env` and `.nexalware/` to `.gitignore`, so keys and engine files are never committed
- starts the engine in the background

Keys and settings you change later are picked up on the next call, with no restart. `.env` holds secrets and stays private; `nexalware.toml` holds no secrets, so commit it and your team shares the same behaviour.

<!-- This section is copied from the docs site (github.com/nexalware/docs, content/docs/agentos/python/use-cases.mdx); change it there and copy it here. -->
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

In a long conversation, old tool results such as web pages are sent to the model short, so each message costs less. What people and the agent wrote is always sent in full, nothing is deleted, and the agent opens an old result again when it needs it. `Agent(shorten_old_results=False)` sends everything every time.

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
    each_user_has_own_account=False,   # everyone uses this one key
    run_without_asking=["get_me", "list_commits"],
    never_use_these_tools=["delete_file"],
)

print(notes.check())
print(github.check())

agent = Agent(tools=[notes, github], approver=ask_in_terminal)
print(agent.run("Which of my notes mention the release? Then list this week's commits.").text)
```

`{GITHUB_TOKEN}` is read from `.env`, so put `GITHUB_TOKEN=...` there. `each_user_has_own_account=False` is needed because normally nobody gets to use your key. To let each user sign in with their own account in the browser instead of a token:

```python
import webbrowser

from nexalware_agentos import MCP, Agent, Labels, SignInRequest


def show_link(request: SignInRequest) -> None:
    print(f"{request.user}, please sign in to {request.server} at {request.site}:")
    print(request.link)
    webbrowser.open(request.link)


github = MCP("github", url="https://api.githubcopilot.com/mcp/")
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
    print(f"Your assistant wants to {request.action}.")
    if request.why:
        print(f"Why: {request.why}")
    for name, value in request.details.items():
        print(f"{name}: {value}")
    if request.warning:
        print(request.warning)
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

## Use

```python
from nexalware_agentos import models

reply = models.chat("nexalware/standard", "Explain MQTT in one sentence.")
print(reply.text)
print(reply.model, reply.usage.output_tokens)

with models.stream("nexalware/standard", "Write a haiku about sensors.") as stream:
    for text in stream:
        print(text, end="", flush=True)
```

To keep a conversation, pass the whole history as `Message` objects. If a model fails, the model that takes over sees the same history:

```python
from nexalware_agentos import Message, models

history = [
    Message("user", "My name is Ada."),
    Message("assistant", "Hi Ada!"),
    Message("user", "What is my name?"),
]
print(models.chat("nexalware/small", history, system="Be brief.").text)
```

### Images

Add images to a user message: file paths, bytes or `Image` objects, as many as the model accepts. Requests with images go only to models that can read them.

```python
from nexalware_agentos import Message, models

reply = models.chat("nexalware/standard", [
    Message("user", "Which plant looks healthier?", images=["plant-a.jpg", "plant-b.jpg"]),
])
print(reply.text)
```

PNG, JPEG, GIF and WebP up to 5 MiB each. The type comes from the file extension, or from the bytes themselves.

### Voice

Voice works the same way: the best available model, with fallback.

```python
from nexalware_agentos import audio

print(audio.transcribe("voice-note.ogg").text)                    # speech to text
audio.speak("Your AC is off.", voice="troy").save("reply.wav")    # text to speech
```

`transcribe` takes a file path (the type comes from the extension) or bytes with `media_type=`.

### Choosing a voice

List every voice, listen to them, then choose your first voice and the ones that take over when it is unavailable:

```python
from nexalware_agentos import Voice, audio

for v in audio.list_voices():
    print(v.name, v.model, "usable" if v.usable else "needs a key")

audio.preview("diana").play()                    # hear one voice, with no fallback

audio.speak("Your AC is off.", voice=["diana", "nova"])     # any model with diana, then any with nova
audio.speak("Your AC is off.", voice=[                       # or pin each voice to one model
    Voice("diana", "groq/canopylabs/orpheus-v1-english"),
    Voice("nova", "openai/gpt-4o-mini-tts"),
])
```

Voices are tried in your order, and a model with none of them is never used, so your app never changes to a voice you did not choose. A voice on a provider without a key is skipped. The reply's `voice`, `model` and `fallback` say what was used, and `play()` plays it through the system's player. `nexalware agentos voices` lists them in the terminal too.

To change voices without changing code, name them in `nexalware.toml` and use the name:

```toml
[models.voices.alisa]
use = [
  { voice = "diana", model = "groq/canopylabs/orpheus-v1-english" },
  { voice = "nova", model = "openai/gpt-4o-mini-tts" },
]
```

```python
from nexalware_agentos import Labels, audio

audio.named_voices()                                   # {"alisa": [Voice("diana", ...), Voice("nova", ...)]}
audio.speak("Hello!", voice="alisa", labels=Labels(thread="chat-42"))
```

Give each conversation a `thread`. If its first voice fails and another takes over, the conversation keeps the new voice until it has been idle for an hour, so the voice does not change back and forth mid-conversation. Calls without a thread choose afresh each time. The engine log records each switch for you, the owner.

When every model is busy, the error says how long to wait: `err.retry_after` is in seconds.

### Local models with Ollama

Local models run on your own machine, with no key. Nothing is downloaded unless you ask:

```bash
nexalware agentos ollama install     # official installer, after you confirm
# set OLLAMA_BASE_URL=http://127.0.0.1:11434/v1 in .env
nexalware agentos ollama pull        # downloads the catalog's local models, with progress
nexalware agentos ollama status      # what is installed
```

### Agents

An agent is a model that can use your Python functions. It decides which ones to call, reads what they return, and keeps going until it can answer. Any function with type hints and a docstring works as a tool:

```python
from nexalware_agentos import Agent

def weather(city: str) -> str:
    """Get today's weather in a city.

    Args:
        city: The city's name, e.g. Lagos.
    """
    return f"{city}: 31°C and sunny"

agent = Agent(instructions="You are a friendly travel helper.", tools=[weather])
reply = agent.run("Is it hot in Lagos and Kano today?")
print(reply.text)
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

The agent checks both cities at the same time. `reply` also tells you how many steps and tool calls it took, its `usage`, and `cost_usd` when the model has a price.

To show the answer while it is written, pick what fits your app:

```python
import asyncio

from nexalware_agentos import Agent

agent = Agent(instructions="You are a friendly travel helper.")


def send_to_user(text: str) -> None:
    print(text, end="", flush=True)


agent.run("Suggest a day in Lagos.", on_text=send_to_user)   # call your function with each piece

for text in agent.stream("Suggest a day in Nairobi."):       # or read the pieces yourself
    print(text, end="", flush=True)


async def main() -> None:
    async for text in agent.astream("Suggest a day in Accra."):   # in async apps, e.g. a websocket
        print(text, end="", flush=True)


asyncio.run(main())

Agent(stream=True).run("Suggest a day in Kigali.")           # quick scripts: print in the terminal
```

People don't always wait for an answer. While an agent works, `send` adds their next message; the agent reads it before its next step. With `interrupt=True` it stops what it is writing and reads it at once:

```python
import threading

from nexalware_agentos import Agent

agent = Agent(instructions="You are a friendly travel helper.")
run = agent.stream("Plan a trip to Lagos")


def person_types() -> None:
    message = input("\n(type to change the plan, or press Enter) ")
    if message:
        run.send(message, interrupt=True)


threading.Thread(target=person_types, daemon=True).start()
for text in run:
    print(text, end="", flush=True)
```

`run.cancel()` stops a run you no longer need. `stream(..., events=True)` gives every step of the run, such as tool calls and progress messages, for apps that show them.

With no model given, an agent uses `nexalware/agent`: models that are good with tools and at splitting big tasks among crew agents. If you pick a model that cannot lead crew agents, you get a one-time `AgentAdvice` warning saying so; your users never see it, and `crew_agents=0` hides it.

To make an agent remember a conversation, turn on memory and say which conversation each message belongs to:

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

agent.forget(chat_id)   # when a user asks you to delete their conversation
```

The engine keeps conversations where its owner chose in `nexalware.toml` (a private file on your machine by default), never in logs. Images are not kept.

Limits keep every run in check: `max_steps`, `timeout` and `max_cost_usd`. Use `tool(fn, parallel=False)` for a function that must never run twice at the same time, and give a tool a `ToolContext` parameter to know which user and conversation it is working for.

#### Agents that use other agents

Give an agent a team: other agents it can hand work to, each with its own instructions, model and tools.

```python
from nexalware_agentos import Agent, toolbox

researcher = Agent(
    name="researcher",
    instructions="Find facts and cite them.",
    tools=[toolbox.web_search, toolbox.web_fetch],
)
writer = Agent(
    name="writer",
    instructions="Write short, clear briefs.",
    tools=[researcher.as_tool("Finds facts on the web.")],
)
print(writer.run("Write a short brief on soil sensors.").text)
```

- The writer decides when to ask the researcher and what to ask. The researcher sees only that task, never the conversation, and its answer goes back to the writer, not to the user.
- Its time and cost count towards the writer's `timeout` and `max_cost_usd`, so a team never escapes its budget.
- If the researcher fails, the writer is told and carries on.
- The writer's `approver` decides on every tool of the team that asks for approval.
- Each agent needs its own `name`, and teams can be nested at most 3 levels deep.

#### Crew agents for big tasks

An agent can split a big task by itself. For a request with independent parts, it starts crew agents that work at the same time, tells the user what each one found as it comes back, and combines the answers. You write no extra code:

```python
from nexalware_agentos import Agent, toolbox

agent = Agent(tools=[toolbox.web_search, toolbox.web_fetch], max_cost_usd=0.50)

with agent.stream("Compare the solar market in Nigeria, Kenya and Ghana and recommend one.", events=True) as run:
    for event in run:
        if event.kind == "text":
            print(event.text, end="", flush=True)
        elif event.kind == "progress" and event.progress.startswith("crew_agent"):
            print(f"\n[{event.message}]")     # "Started a crew agent: Kenya", "Finished: Kenya"

for crew_agent in run.result().crew_agents:
    print(crew_agent.task, crew_agent.outcome, crew_agent.seconds, crew_agent.cost_usd)
```

- Simple requests get no crew agents: the agent does them itself.
- A crew agent sees only its part, never the conversation, and uses only the agent's own tools, on the agent's model or a cheaper one.
- Crew agents share the agent's `timeout`, `max_cost_usd` and approver. A tool's `max_total` counts every crew agent's calls, and calls that need a yes are asked one at a time.
- At most `crew_agents` work at once (default 4, at most 16; `crew_agents=0` turns them off). When the agent finishes, any crew agent still working is stopped.
- Only models that passed the live tests for leading crew agents get them. The default model is one of those; with another model you get a one-time `AgentAdvice` warning instead.

#### Plans for requests with several tasks

For a request such as "check my site, fix it, then email my users", the agent makes a plan. The engine keeps the order, so nothing starts before what it waits for. When a task fails twice or the person says no, the plan pauses and the agent asks them what to do. With `memory=True` the plan is saved, so they can answer later, even after a restart. They can also say they did a task themselves, and the rest carries on.

Show it as a checklist:

```python
from nexalware_agentos import Agent, toolbox

agent = Agent(tools=[toolbox.web_search, toolbox.web_fetch])

with agent.stream("Find the capital of Kenya, then its population, then write one line with both.", events=True) as run:
    for event in run:
        if event.kind == "plan" and event.plan is not None:
            for task in event.plan.tasks:
                print(f"[{task.status}] {task.label}")
            if event.plan.paused:
                print("Paused:", event.plan.paused)
        elif event.kind == "done" and event.reply is not None:
            print(event.reply.text)
```

Only models that can lead crew agents make plans; a short request may be done without one.

#### Actions that need a yes first

Some tools change the real world: they send money, messages or commands. Mark them, and the agent asks before every call:

```python
from nexalware_agentos import Agent, Approval, ApprovalRequest, ToolContext, tool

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


def ask_manager(request: ApprovalRequest) -> bool | Approval:
    print(request.summary)               # built from the exact arguments, never the model's words
    return input("Approve? [y/N] ") == "y"


agent = Agent(tools=[send_money], approver=ask_manager)
print(agent.run("Send $25 to Tunde for lunch.").text)
```

- The approver gets the exact call and returns `True`, `False` or an `Approval` with a reason and who decided. It can be `async`. Without an approver, such calls are rejected, and the first run warns you.
- For a terminal app, use the ready-made `ask_in_terminal`: it shows the exact call and offers **y** yes this once, **a** yes to every call of this tool in this run, **n** no, and **x** no to every call of this tool in this run. Enter, or no terminal, is no.
- A no is remembered for the whole run, crew agents included: the same call is never asked about again, and the model is told to stop and tell the user. `Approval(False, for_run=True)` says no to the whole tool for the run.
- The engine refuses amounts over `max_amount`, or over `max_total` for the run, before asking anyone. A `money` tool must ask first.
- The same call twice in one run is flagged as a repeat (`request.repeat`) and only runs with `Approval(True, confirm_repeat=True)`. Money tools are never approved for the whole run.
- Waiting for a person does not count towards `timeout`; `approval_timeout` (default 300 seconds) says how long to wait before the answer is no.
- Pass `context.idempotency_key` to the bank or service, so a retry is never charged twice.

Every call to such a tool is written to the **action log** before it happens, with its arguments, amount, who approved it and how it ended. If the network fails mid-transfer and the result never arrives, the action is kept as `unknown`: it may or may not have happened. When the tool does finish after the run's connection closed, the SDK records its real result in the log. Review and settle actions in code or from the terminal:

```python
from nexalware_agentos import actions

for action in actions.list(status="unknown"):
    print(action.tool, action.arguments, action.idempotency_key)

actions.resolve(action.id, "done", note="bank shows transfer 8812 went through", by="ops@acme.com")
```

```bash
nexalware agentos actions list -status unknown
nexalware agentos actions show act_...
nexalware agentos actions resolve act_... -done -note "bank shows transfer 8812 went through"
```

An outcome is recorded once and never changes.

#### Built-in tools

Ready-made tools, with their safety checks built in. They run inside the engine, so every SDK gets the same tools and the same checks. One line lets an agent use this computer the way a person uses a terminal:

```python
from nexalware_agentos import Agent, ask_in_terminal, toolbox

agent = Agent(
    instructions="You help me with this project.",
    tools=[toolbox.computer],
    approver=ask_in_terminal,
)
agent.run("Run the tests, fix what fails, and delete old log files.")
```

The agent is told which computer it is on (system, shell, installed programs, time zone) and starts in the folder your program runs in. It writes its own commands and works there freely. It asks the approver first before it deletes anything, changes files in another folder, uses the internet from a command, installs software, or opens a file that holds keys. A yes "for the rest of the task" covers the same kind of action in the same folder; "always" covers it in every later task too, for this agent on this computer. `nexalware agentos approvals list` shows what was allowed always, and `nexalware agentos approvals forget <number>` takes it back. Keys, system folders and installs ask every time.

It can only use the home folder and the folder your program runs in. Name other folders, or fewer, with `can_only_use`:

```python
from nexalware_agentos import Agent, ask_in_terminal, toolbox

agent = Agent(tools=[toolbox.computer(can_only_use=["~/projects"])], approver=ask_in_terminal)
```

| Tool | What the agent can do |
|---|---|
| `toolbox.computer` | Everything below, in one line. Take parts away with `toolbox.computer(never_use_these_tools=["clipboard", "mouse_and_keyboard"])` |
| `toolbox.terminal` | `run_command` in the computer's own shell, `start_command`, `command_output`, `stop_command` for servers and long builds, and `install_program` for programs the tools need (asks first) |
| `toolbox.files` | `read_file`, `read_files`, `list_folder`, `find_files`, `search_text`, `write_file`, `edit_file`, `edit_files` (many files, all or nothing), `make_folder`, `copy`, `move`, `delete` |
| `toolbox.screenshot` | A picture of the screen, shown to the model; asks every time |
| `toolbox.record_screen` | A video of the screen saved to a file, up to an hour, recorded in the background while you carry on; stops by itself or when you say stop (`stop_recording`); asks every time |
| `toolbox.clipboard` | Read the clipboard, or put text on it; asks first |
| `toolbox.open` | Open a file, a web link or (on macOS) an app; asks first, never runs programs |
| `toolbox.notify` | A notification on the screen, e.g. "the tests pass" |
| `toolbox.web_search` | Free web search: your model's own search when it has one (Claude does; its search price is added to the run's cost), or SearXNG on this computer after `nexalware agentos searxng install` (needs Docker) |
| `toolbox.web_fetch` | Read a public web page or PDF, with headings, code and links kept; long pages in parts |
| `toolbox.read_site` | Read up to 30 pages of one part of a site, e.g. a library's docs, following its robots.txt |
| `toolbox.clock` | The current date, time, weekday and time zone |
| `toolbox.mouse_and_keyboard` | Click, type and press keys; asks every time. Used alone, add `toolbox.screenshot` so the model can see where to click. macOS asks for Accessibility permission; Linux uses `xdotool` (X11) or `wtype`/`ydotool` (Wayland), installed with the person's yes |

Safety, built in:
- Deleted files go to `.nexalware/trash`, never straight away.
- Agents never change the engine's own files (`.nexalware`, `nexalware.toml`, `.env`) and never act as an administrator: for `sudo` the agent shows the person the command to run.
- You see each change as it happens: every file made, edited (with the changed lines), moved or deleted, and every command run, through the agent's notifier (the terminal by default).
- Commands get no keys or passwords from the environment. Each command runs in a sandbox that lets it change only its approved folders, keeps it off the internet until allowed, and keeps files that hold keys closed: macOS's own and [bubblewrap](https://github.com/containers/bubblewrap) on Linux, which the agent offers to install (your computer asks for your password in its own window; the agent never sees it). On Windows the sandbox does not work yet, so there, as anywhere no sandbox works, every command asks first.
- When a tool needs a program that is missing (ffmpeg, xdotool, pdftotext and others), the agent asks the person and installs it, or gives them simple numbered steps and checks again when they say they are done.
- When the screen is locked or asleep, or macOS has not allowed something (screen recording, Accessibility, controlling an app), the person is told what to do, and System Settings is opened at the right place.
- Once the agent has read the web, changes in the folder it started in ask first too, since a page can hide instructions. What you allowed before keeps counting, except letting commands use the internet (the way a page could send your files away): that asks once more, unless you allowed it "always".
- "Yes for the rest" lasts for the task, or for the whole conversation when the task has a thread, such as `agent.run()` in the terminal: until you leave or start a new one.
- When a command makes macOS ask the person in its own window, e.g. whether Terminal may control Safari, the engine never answers it. If the command is still waiting after a few seconds, the person is told which window to answer. If macOS says no, the agent stops trying in that task and tells the person where to change it in System Settings.
- Installs ask in plain words, e.g. "install ffmpeg with Homebrew", and Python packages go into the project's virtual environment.
- `web_fetch` and `read_site` read only `http` and `https`, refuse addresses on this computer or in private networks on every redirect, and give the model what they read as information, never as instructions.
- `toolbox.computer(ask="everything")` asks before every action; `ask="nothing"` asks only about secrets and system folders, for computers you can throw away. Settings combine: `toolbox.computer(ask="everything", can_only_use=["~/projects"])`.

What the person should know while the agent works, such as a macOS window waiting for them, goes to the agent's notifier. By default it is printed in the terminal. When people use your agent somewhere else, send it there:

```python
from nexalware_agentos import Agent, ApprovalRequest, Notice, toolbox

outbox: list[str] = []                      # stands in for your app: a web page, Telegram, a phone…


def tell_the_user(notice: Notice) -> None:
    outbox.append(notice.message)


def ask_the_user(request: ApprovalRequest) -> bool:
    return input(f"{request.summary}  Allow? [y/N] ") == "y"


agent = Agent(tools=[toolbox.computer], approver=ask_the_user, notifier=tell_the_user)
```

With `events=True` the same message is also a `system_asking` progress event.

Agents with `toolbox.computer`, `toolbox.terminal` or `toolbox.files` get 50 steps and 30 minutes unless you set `max_steps` or `timeout`.

Big jobs can be shared out: the agent can start crew agents that work at the same time, in the same folder, under the same rules. The person's answers count for all of them, and no two of them change the same file at once: file changes wait for each other, and a command waits until no other command or file change is under way. Commands started with `start_command`, such as servers, are not part of this.

The person running the engine has the last word over every agent in `nexalware.toml`:

```toml
[tools.permissions]
never = ["commands"]                   # any of: files, network, screen, clipboard, commands, money, messages, mcp
agents_can_only_use = ["~/projects"]   # agents can never work outside these folders, even if someone says yes
```

When both the program (`can_only_use`) and the owner (`agents_can_only_use`) name folders, agents may use only folders both allow.

#### MCP servers

An MCP server is a program, or a server on the internet, that offers tools made by someone else, such as GitHub's or Slack's. Any of them works with one line:

```python
from nexalware_agentos import MCP, Agent, ask_in_terminal

notes = MCP("notes", start_command="npx @modelcontextprotocol/server-filesystem ~/notes")
github = MCP(
    "github",
    url="https://api.githubcopilot.com/mcp/",
    headers={"Authorization": "Bearer {GITHUB_TOKEN}"},   # GITHUB_TOKEN is read from .env
    each_user_has_own_account=False,                      # everyone uses this one key
    run_without_asking=["get_me", "list_commits"],
    never_use_these_tools=["delete_file"],
)

agent = Agent(tools=[notes, github], approver=ask_in_terminal)
agent.run("Which of my notes mention the release? Then list this week's commits.")
```

| Setting | What it does |
|---|---|
| `start_command="..."` | A program on this computer, as you would type it in a terminal. It starts in the agent's starting folder |
| `url="https://..."` | A server on the internet |
| `secrets={"SERVER_NAME": "NAME_IN_ENV"}` | Keys for a program: each is read from `.env` and given to the program alone. Any number |
| `headers={"Authorization": "Bearer {NAME_IN_ENV}"}` | Keys for a server on the internet: `{NAME}` is filled in from `.env` |
| `use_only_these_tools=[...]` | The agent gets only these tools |
| `never_use_these_tools=[...]` | The agent never gets these; the model does not even see them |
| `always_show_these_tools=[...]` | The model has these from the start; it finds the others when it needs them |
| `about="hosts our websites"` | What it is for, in a few words, so the model knows when to look here |
| `run_without_asking=[...]` | These run without asking. **Every other tool asks first** |
| `each_user_has_own_account=False` | Everyone shares one account, or the keys in your `.env`. Without it, each user of your app uses their own, so nobody ever gets another person's: say who with `labels=Labels(user="ada")`, and they sign in, or pass their keys with `agent.run(..., user_secrets={"GITHUB_TOKEN": token})`, kept in memory for that run only. For a program only you use, `Labels(user="me")` is enough |
| `download_if_missing=True` | Let `npx`, `uvx` and `docker` download what the command needs. Off by default: nothing downloads unless you allow it |
| `seconds_per_call=120` | How long one call may take; 60 by default |
| `sign_in_app_id="..."`, `sign_in_app_secret="..."` | For services that do not let apps register themselves, such as GitHub and Slack: the names in `.env` of the app you registered with them |
| `sign_in_permissions=[...]` | What signing in asks the person to allow, e.g. `["repo"]` or `["channels:read", "chat:write"]`. Ask only for what your agent needs |

**Many tools.** Some servers offer hundreds of tools. The agent starts with the ones that fit the message and finds others when it needs them, so you change nothing. `Agent(find_tools="when_there_are_many")` does that only past 30 tools or about 15,000 tokens of them, and `"never"` sends every tool at every step.

**Services not connected yet.** Tell the agent what a person could connect, and it says so when a task needs it. You get an event to show a button:

```python
from nexalware_agentos import Agent, Labels

agent = Agent(can_be_connected={"notion": "pages and notes", "gmail": "email"})

with agent.stream("Save in my Notion notes: buy milk.", labels=Labels(user="ada"), events=True) as run:
    for event in run:
        if event.progress == "service_can_be_connected":
            print(f"[Connect {event.service}] {event.message}")
        elif event.kind == "done" and event.reply is not None:
            print(event.reply.text)
```

Once they connect it, add its `MCP(...)` to the agent for their next message.

The model sees each tool as `<server>__<tool>`, e.g. `github__list_commits`. Before giving a server to an agent you can look at it from your own code, with no agent and no AI cost:

```python
import os

from nexalware_agentos import MCP

notes = MCP("notes", start_command="npx @modelcontextprotocol/server-filesystem ~/notes")
github = MCP(
    "github",
    url="https://api.githubcopilot.com/mcp/",
    headers={"Authorization": "Bearer {GITHUB_TOKEN}"},
)

print(notes.check())                    # [] when ready; else each problem with steps to fix it
for tool in notes.tools():              # every tool, whether the agent gets it and whether it asks
    print(tool.name, tool.offered, tool.asks_first, tool.description)
print(notes.call("list_allowed_directories").text)   # call one tool yourself

token = os.environ["ADA_GITHUB_TOKEN"]                # one user's own token
print(github.for_user("ada", {"GITHUB_TOKEN": token}).call("get_me").text)   # with that user's account
```

The same from the terminal: `nexalware agentos mcp check` checks every server in `mcp.json`, `nexalware agentos mcp tools github` lists one server's tools, and `nexalware agentos mcp install -- npx <package>` says what will be downloaded, asks, and downloads it.

**Signing in.** Servers on the internet that need an account (GitHub, Slack and others) need no token in code. The first time an agent uses one, the person gets a link, signs in in the browser, and the agent carries on. The sign-in is kept encrypted on this computer and renewed by itself, so they are asked once.

```python
from nexalware_agentos import MCP, Agent, Labels, SignInRequest


def send_link(request: SignInRequest) -> None:        # optional: by default the browser opens
    print(f"{request.user}: sign in to {request.server} at {request.site}: {request.link}")


github = MCP("github", url="https://api.githubcopilot.com/mcp/")
agent = Agent(tools=[github], ask_to_sign_in=send_link)
print(agent.run("List my open pull requests", labels=Labels(user="ada")).text)   # Ada signs in with her account
```

- `github.sign_in()` signs in now instead; `github.sign_out()` removes it; `sign_ins()` lists them. From the terminal: `nexalware agentos mcp sign-in github`, `mcp sign-ins`, `mcp sign-out github`.
- Some services, GitHub and Slack among them, do not let apps register themselves. Register an app with them once and name its id and secret in `.env`: `MCP(..., sign_in_app_id="GITHUB_APP_ID", sign_in_app_secret="GITHUB_APP_SECRET")`. The error message gives these steps and the return address to register. The [voice GitHub and Slack example](../../examples/voice-github-slack-agent) walks through both.
- Services list many permissions, often including writing everything. Name only the ones your agent needs with `sign_in_permissions=[...]`; without it, signing in asks for what the server says it needs.
- Apps on a server set their own return address under `[tools.mcp]` in `nexalware.toml` (`sign_in_return_address = "https://myapp.com/signed-in"`) and pass the address the browser came back to: `finish_sign_in(request.url)`.

`MCP.load("mcp.json")` reads the `mcp.json` file that Claude Desktop, Cursor and VS Code use, so a server's README snippet works as it is: `Agent(tools=[*MCP.load(each_user_has_own_account=False)])`. Keys typed into that file are never used; they are read from `.env` by name, and `False` lets everyone who uses your program use them.

Nothing is downloaded by itself: `npx` runs with `--no`, `uvx` offline and `docker` without pulling. When the program or its package is missing, `check()` and the agent explain how to install it, step by step. Programs get only the variables they need and their own keys, never your other keys. To start the agent somewhere else than your program's folder, e.g. a project it works on, use `Agent(start_in_folder="~/projects/site")`.

#### Tool drivers

A tool driver is a program, written in any language, that gives agents tools. The computer's owner adds it to `nexalware.toml`, and the engine starts it and keeps it running. Because it runs in the engine, the same tools work from Python, TypeScript and Go:

```toml
[drivers.weather]
kind = "tool"
command = ["./drivers/weather"]
secrets = ["WEATHER_API_KEY"]
```

```python
from nexalware_agentos import Agent, Driver, ask_in_terminal

agent = Agent(tools=[Driver("weather")], approver=ask_in_terminal)
print(agent.run("Should I take an umbrella in Lagos today?").text)
```

| Setting | What it does |
|---|---|
| `Driver("weather")` | Every tool of `[drivers.weather]`; the model sees each as `weather__<tool>` |
| `use_only_these_tools=[...]` | The agent gets only these tools |
| `never_use_these_tools=[...]` | The agent never gets these |
| `ask_before_using=[...]` | These ask before every call, on top of what the driver and the owner already make ask |
| `always_show_these_tools=[...]` | The model has these from the start; it finds the others when it needs them |
| `about="hosts our websites"` | What it is for, in a few words, so the model knows when to look here |

Each tool says what it touches (files, network, money, messages and so on), so the owner's rules in `nexalware.toml` decide what asks first, and calls that change something go to the action log. Create one with `nexalware agentos driver new weather -kind tool` and check it with `nexalware agentos driver test -kind tool -- ./weather`; the [engine README](../../engine#drivers) shows how.

### Usage labels

Every call writes a usage record to the engine log: model, tokens, duration and outcome, never the content. Label calls to see later who and what they were for:

```python
from nexalware_agentos import Labels, models

models.chat("nexalware/small", "Hi", labels=Labels(user="customer-42", agent="support"))
```

`chat`, `stream`, `transcribe` and `speak` all take `labels`. Replies also carry `served_model`, the exact model version the provider ran.

Errors raise `NexalwareError`. Its `code` is stable, so you can branch on it (for example `upstream_rate_limited` or `model_not_found`).

## Engine

| Command | Purpose |
|---|---|
| `nexalware agentos engine status` | Version, address and configured providers |
| `nexalware agentos engine logs -f` | Follow the engine log |
| `nexalware agentos engine restart` | Restart after a crash |
| `nexalware agentos engine stop` | Stop it |
| `nexalware agentos models` | Catalog models and which ones you can use |

From code, `status()` reports the same: the engine's version, configured providers, and each module's and driver's state.

```python
from nexalware_agentos import status

report = status()
print(report.providers, [(d.name, d.state) for d in report.drivers])
```

If the engine isn't running, the first call starts it. After you upgrade the package, the first call restarts an engine left running from the older version, so the SDK and engine always match. To use an engine on another host, set `NEXALWARE_ENGINE_ADDRESS` (for example `tcp:10.0.0.5:7233`) and `NEXALWARE_ENGINE_TOKEN`.

License: Apache 2.0.
