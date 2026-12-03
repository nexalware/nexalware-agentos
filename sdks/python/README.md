# Nexalware AgentOS for Python

Nexalware AgentOS is an open-source agent OS. A small engine runs on your own machine or server, and your code talks to it through this SDK. Your keys, prompts and data never pass through Nexalware.

This preview (0.1) contains the **models** module:

- one API for OpenAI, Anthropic, Groq, Ollama and any OpenAI-compatible endpoint
- quality tiers: `nexalware/frontier`, `nexalware/standard` and `nexalware/small`, plus `nexalware/agent` for agents
- automatic fallback to another model of the same quality, so the conversation continues
- circuit breakers and rate-limit pauses for each provider
- streaming that stops billing when you stop reading

Agents, tools, workflows, memory and channels are coming next.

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
