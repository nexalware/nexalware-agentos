# Nexalware AgentOS for Python

Nexalware AgentOS is an open-source agent OS. A small engine runs on your own machine or server, and your code talks to it through this SDK. Your keys, prompts and data never pass through Nexalware.

**Website:** [nexalware.com/agentos](https://www.nexalware.com/agentos) · **Documentation:** [docs.nexalware.com](https://docs.nexalware.com/docs)

What this SDK gives you:

- **Models:** one API for OpenAI, Anthropic, Groq, Ollama and any OpenAI-compatible endpoint; quality tiers (`nexalware/frontier`, `nexalware/standard`, `nexalware/small`, plus `nexalware/agent`); automatic fallback so the conversation continues; circuit breakers; streaming that stops billing when you stop reading; images
- **Voice:** speech to text and text to speech, with your own order of fallback voices
- **Agents:** your functions as tools, streaming, messages during a run, limits on steps, time and cost, helpers and teams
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

The engine comes inside this package: one Go program of about 13 MB, using around 10 MB of memory, with nothing else to install. `nexalware agentos init` sets up your project:
- creates `.env` for your keys, with every supported provider listed (fill in one; the rest are optional)
- creates `nexalware.toml` with every engine setting (timeouts, fallback models, providers, drivers) at its default, ready to change
- adds `.env` and `.nexalware/` to `.gitignore`, so keys and engine files are never committed
- starts the engine in the background

Keys and settings you change later are picked up on the next call, with no restart. `.env` holds secrets and stays private; `nexalware.toml` holds no secrets, so commit it and your team shares the same behaviour.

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

The agent checks both cities at the same time. `reply` also tells you how many steps and tool calls it took, its `usage`, and `cost_usd` when the model has a price.

To show the answer while it is written, pick what fits your app:

```python
agent.run("...", on_text=send_to_user)   # call your function with each piece

for text in agent.stream("..."):         # or read the pieces yourself
    print(text, end="")

async for text in agent.astream("..."):  # in async apps
    await websocket.send_text(text)

Agent(..., stream=True).run("...")       # quick scripts: print in the terminal
```

People don't always wait for an answer. While an agent works, `send` adds their next message; the agent reads it before its next step. With `interrupt=True` it stops what it is writing and reads it at once:

```python
run = agent.stream("Plan a trip to Lagos")
for text in run:
    show(text)
    if user_typed_something():
        run.send("Make it a weekend trip", interrupt=True)
```

`run.cancel()` stops a run you no longer need. `stream(..., events=True)` gives every step of the run, such as tool calls and progress messages, for apps that show them.

With no model given, an agent uses `nexalware/agent`: models that are good with tools and at splitting big tasks among helpers. If you pick a model that cannot lead helpers, you get a one-time `AgentAdvice` warning saying so; your users never see it, and `helpers=0` hides it.

To make an agent remember a conversation, turn on memory and say which conversation each message belongs to:

```python
agent = Agent(instructions="You are a friendly travel helper.", tools=[weather], memory=True)

agent.run("I'm flying to Lagos on Friday.", thread=chat_id)
agent.run("What's the weather where I'm going?", thread=chat_id)   # it remembers Lagos

agent.forget(chat_id)   # when a user asks you to delete their conversation
```

The engine keeps conversations where its owner chose in `nexalware.toml` (a private file on your machine by default), never in logs. Images are not kept.

Limits keep every run in check: `max_steps`, `timeout` and `max_cost_usd`. Use `tool(fn, parallel=False)` for a function that must never run twice at the same time, and give a tool a `ToolContext` parameter to know which user and conversation it is working for.

#### Agents that use other agents

Give an agent a team: other agents it can hand work to, each with its own instructions, model and tools.

```python
researcher = Agent(name="researcher", instructions="Find facts and cite them.", tools=[search_web])
writer = Agent(
    name="writer",
    instructions="Write short, clear briefs.",
    tools=[researcher.as_tool("Finds facts on the web.")],
)
writer.run("Write a short brief on soil sensors.")
```

- The writer decides when to ask the researcher and what to ask. The researcher sees only that task, never the conversation, and its answer goes back to the writer, not to the user.
- Its time and cost count towards the writer's `timeout` and `max_cost_usd`, so a team never escapes its budget.
- If the researcher fails, the writer is told and carries on.
- The writer's `approver` decides on every tool of the team that asks for approval.
- Each agent needs its own `name`, and teams can be nested at most 3 levels deep.

#### Helpers for big tasks

An agent can split a big task by itself. For a request with independent parts, it starts helpers that work at the same time, tells the user what each one found as it comes back, and combines the answers. You write no extra code:

```python
agent = Agent(tools=[search_web, weather], max_cost_usd=0.50)

with agent.stream("Compare the solar market in Nigeria, Kenya and Ghana and recommend one.", events=True) as run:
    for event in run:
        if event.kind == "text":
            print(event.text, end="", flush=True)
        elif event.kind == "progress" and event.progress.startswith("helper"):
            show_status(event.message)        # "Started a helper: Kenya", "Finished: Kenya"

for h in run.result().helpers:
    print(h.task, h.outcome, h.seconds, h.cost_usd)
```

- Simple requests get no helpers: the agent does them itself.
- A helper sees only its part, never the conversation, and uses only the agent's own tools, on the agent's model or a cheaper one.
- Helpers share the agent's `timeout`, `max_cost_usd` and approver. A tool's `max_total` counts every helper's calls, and calls that need a yes are asked one at a time.
- At most `helpers` work at once (default 4, at most 16; `helpers=0` turns them off). When the agent finishes, any helper still working is stopped.
- Only models that passed the live tests for leading helpers get them. The default model is one of those; with another model you get a one-time `AgentAdvice` warning instead.

#### Actions that need a yes first

Some tools change the real world: they send money, messages or commands. Mark them, and the agent asks before every call:

```python
from nexalware_agentos import Agent, Approval, ApprovalRequest, ToolContext, tool

@tool(approval=True, effects=["money"], amount="amount", max_amount=500, max_total=1000)
def send_money(to: str, amount: float, context: ToolContext) -> str:
    """Send money to a saved payee."""
    return bank.transfer(to, amount, idempotency_key=context.idempotency_key)

def ask_manager(request: ApprovalRequest) -> bool | Approval:
    print(request.summary)               # built from the exact arguments, never the model's words
    return input("Approve? [y/N] ") == "y"

agent = Agent(tools=[send_money], approver=ask_manager)
```

- The approver gets the exact call and returns `True`, `False` or an `Approval` with a reason and who decided. It can be `async`. Without an approver, such calls are rejected, and the first run warns you.
- For a terminal app, use the ready-made `ask_in_terminal`: it shows the exact call and offers **y** yes this once, **a** yes to every call of this tool in this run, **n** no, and **x** no to every call of this tool in this run. Enter, or no terminal, is no.
- A no is remembered for the whole run, helpers included: the same call is never asked about again, and the model is told to stop and tell the user. `Approval(False, for_run=True)` says no to the whole tool for the run.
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
agent = Agent(tools=[toolbox.computer(can_only_use=["~/projects"])], approver=ask_in_terminal)
```

| Tool | What the agent can do |
|---|---|
| `toolbox.computer` | Everything below, in one line. Take parts away with `toolbox.computer(never_use_these_tools=["clipboard", "mouse_and_keyboard"])` |
| `toolbox.terminal` | `run_command` in the computer's own shell, `start_command`, `command_output`, `stop_command` for servers and long builds, and `install_program` for programs the tools need (asks first) |
| `toolbox.files` | `read_file`, `read_files`, `list_folder`, `find_files`, `search_text`, `write_file`, `edit_file`, `edit_files` (many files, all or nothing), `make_folder`, `copy`, `move`, `delete` |
| `toolbox.screenshot` | A picture of the screen, shown to the model; asks every time |
| `toolbox.record_screen` | A video of the screen saved to a file, up to 5 minutes; asks every time |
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
- Once the agent has read the web, changes in the folder it started in ask first too, since a page can hide instructions. So does anything you allowed before it read the web, even with "always": it asks once more, and a yes then covers the rest of the task.
- When a command makes macOS ask the person in its own window, e.g. whether Terminal may control Safari, the engine never answers it. If the command is still waiting after a few seconds, the person is told which window to answer. If macOS says no, the agent stops trying in that task and tells the person where to change it in System Settings.
- Installs ask in plain words, e.g. "install ffmpeg with Homebrew", and Python packages go into the project's virtual environment.
- `web_fetch` and `read_site` read only `http` and `https`, refuse addresses on this computer or in private networks on every redirect, and give the model what they read as information, never as instructions.
- `toolbox.computer(ask="everything")` asks before every action; `ask="nothing"` asks only about secrets and system folders, for computers you can throw away. Settings combine: `toolbox.computer(ask="everything", can_only_use=["~/projects"])`.

What the person should know while the agent works, such as a macOS window waiting for them, goes to the agent's notifier. By default it is printed in the terminal. When people use your agent somewhere else, send it there:

```python
from nexalware_agentos import Agent, Notice, toolbox

def tell_the_user(notice: Notice) -> None:
    my_chat.send(user_id, notice.message)   # a web page, Telegram, a phone…

agent = Agent(tools=[toolbox.computer], approver=my_approver, notifier=tell_the_user)
```

With `events=True` the same message is also a `system_asking` progress event.

Agents with `toolbox.computer`, `toolbox.terminal` or `toolbox.files` get 50 steps and 30 minutes unless you set `max_steps` or `timeout`.

Big jobs can be shared out: the agent can start helpers that work at the same time, in the same folder, under the same rules. The person's answers count for all of them, and no two of them change the same file at once: file changes wait for each other, and a command waits until no other command or file change is under way. Commands started with `start_command`, such as servers, are not part of this.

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
| `run_without_asking=[...]` | These run without asking. **Every other tool asks first** |
| `each_user_has_own_account=True` | Each user of your app uses their own account: pass their keys with `agent.run(..., user_secrets={"GITHUB_TOKEN": token})`. They stay in memory for that run only |
| `download_if_missing=True` | Let `npx`, `uvx` and `docker` download what the command needs. Off by default: nothing downloads unless you allow it |
| `seconds_per_call=120` | How long one call may take; 60 by default |
| `sign_in_app_id="..."`, `sign_in_app_secret="..."` | For services that do not let apps register themselves, such as GitHub and Slack: the names in `.env` of the app you registered with them |
| `sign_in_permissions=[...]` | What signing in asks the person to allow, e.g. `["repo"]` or `["channels:read", "chat:write"]`. Ask only for what your agent needs |

The model sees each tool as `<server>__<tool>`, e.g. `github__list_commits`. Before giving a server to an agent you can look at it from your own code, with no agent and no AI cost:

```python
print(notes.check())                    # [] when ready; else each problem with steps to fix it
for tool in notes.tools():              # every tool, whether the agent gets it and whether it asks
    print(tool.name, tool.offered, tool.asks_first, tool.description)
print(notes.call("list_allowed_directories").text)   # call one tool yourself
github.for_user("ada", {"GITHUB_TOKEN": token}).call("get_me")   # with one user's account
```

The same from the terminal: `nexalware agentos mcp check` checks every server in `mcp.json`, `nexalware agentos mcp tools github` lists one server's tools, and `nexalware agentos mcp install -- npx <package>` says what will be downloaded, asks, and downloads it.

**Signing in.** Servers on the internet that need an account (GitHub, Slack and others) need no token in code. The first time an agent uses one, the person gets a link, signs in in the browser, and the agent carries on. The sign-in is kept encrypted on this computer and renewed by itself, so they are asked once.

```python
from nexalware_agentos import MCP, Agent, Labels, SignInRequest

def send_link(request: SignInRequest) -> None:        # optional: by default the browser opens
    my_chat.send(request.user, f"Sign in to {request.server} at {request.site}: {request.link}")

github = MCP("github", url="https://api.githubcopilot.com/mcp/", each_user_has_own_account=True)
agent = Agent(tools=[github], ask_to_sign_in=send_link)
agent.run("List my open pull requests", labels=Labels(user="ada"))   # Ada signs in with her account
```

- `github.sign_in()` signs in now instead; `github.sign_out()` removes it; `sign_ins()` lists them. From the terminal: `nexalware agentos mcp sign-in github`, `mcp sign-ins`, `mcp sign-out github`.
- Some services, GitHub and Slack among them, do not let apps register themselves. Register an app with them once and name its id and secret in `.env`: `MCP(..., sign_in_app_id="GITHUB_APP_ID", sign_in_app_secret="GITHUB_APP_SECRET")`. The error message gives these steps and the return address to register. The [voice GitHub and Slack example](../../examples/voice-github-slack-agent) walks through both.
- Services list many permissions, often including writing everything. Name only the ones your agent needs with `sign_in_permissions=[...]`; without it, signing in asks for what the server says it needs.
- Apps on a server set their own return address under `[tools.mcp]` in `nexalware.toml` (`sign_in_return_address = "https://myapp.com/signed-in"`) and pass the address the browser came back to: `finish_sign_in(request.url)`.

`MCP.load("mcp.json")` reads the `mcp.json` file that Claude Desktop, Cursor and VS Code use, so a server's README snippet works as it is: `Agent(tools=[*MCP.load()])`. Keys typed into that file are never used; they are read from `.env` by name.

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
from nexalware_agentos import Agent, Driver

agent = Agent(tools=[Driver("weather")], approver=ask_in_terminal)
agent.run("Should I take an umbrella in Lagos today?")
```

| Setting | What it does |
|---|---|
| `Driver("weather")` | Every tool of `[drivers.weather]`; the model sees each as `weather__<tool>` |
| `use_only_these_tools=[...]` | The agent gets only these tools |
| `never_use_these_tools=[...]` | The agent never gets these |
| `ask_before_using=[...]` | These ask before every call, on top of what the driver and the owner already make ask |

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
