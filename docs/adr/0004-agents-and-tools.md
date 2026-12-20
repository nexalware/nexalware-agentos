# ADR 0004: Agents and tools (Agent v0)

**Status:** Proposed
**Date:** 2026-12-02

## Context

The engine has a models module: tiers, fallback, circuit breakers and streaming. The next layer is agents: a model that calls the developer's tools in a loop until it can answer, within limits, remembering the conversation.

[ADR 0003](0003-go-engine-and-thin-sdks.md) already fixes the shape:
- the engine owns the logic
- the developer's tool code runs in the developer's own process
- the two talk over a bidirectional stream

This ADR fixes the details for the first version.

What other toolkits do poorly, and this design must do well:
- **Fallback in the middle of an agent run.** If a provider fails between tool calls, another model of the same tier continues with the full history, tool calls included.
- **Hard limits.** Steps, wall-clock time and money are enforced by the engine, not left to callbacks.
- **Safe tools by default.** The model can only call tools that were declared. Arguments are validated before the developer's code sees them. Risky tools need a human's approval.

## Decision

### 1. One streaming call runs an agent

```proto
rpc RunAgent(stream AgentClientMessage) returns (stream AgentEvent);
```

**The client** (SDK) sends:
- `StartRun` first. It carries the agent spec, the user's message, and labels with the `thread` and `user` ids.
- Then `ToolResult` and `ApprovalDecision` messages as the engine asks for them, and `CancelRun` if it wants to stop.

**The engine** sends:
- `RunStarted`: the run id, the leading model and how many helpers it may use
- `TextDelta`: the agent's words as they are written, both its updates along the way and its final answer
- `Progress`: what is happening, in plain words: a helper started, finished or failed; a tool is running
- `ToolCallRequested`: a call id, the run that asked, the tool name, checked JSON arguments and an idempotency key
- `ApprovalRequired`: the tool, its arguments, what it can touch, and how long the engine waits
- `RunCompleted`: the final text, the updates, steps, tool calls, usage, cost and each helper's summary

A run that fails ends the stream with an error status carrying a stable code, e.g. `limit_exceeded`, the same way as every other call.

The agent spec is sent with every run, not registered in advance:
- name, model or tier, instructions, memory on or off, limits
- one entry per tool: name, description, JSON Schema of the arguments, `requires_approval`, `side_effects`

This keeps the engine stateless about code. It also means any language's SDK only needs to produce this spec.

**Messages while the agent works.** The user may send more while a run is going, e.g. "also check Kano" or "stop, use Celsius". The SDK sends `AddMessage`:
- The agent reads it before its next step. Tools already running finish first, so nothing is left half done.
- If the agent was about to give its final answer, it continues and answers the new message too.
- With `interrupt`, the model's current reply stops at once and the agent reads the message straight away; running tools still finish.
- Each new message gets a fresh `max_steps`; `timeout_seconds` and `max_cost_usd` stay for the whole run.
- At most 16 messages may wait; more are refused with a `Progress` event, never silently dropped.
- `Progress` confirms each message as it joins the conversation.

### 2. Tools run in the SDK's process

**The engine:**
- validates the model's arguments against the tool's JSON Schema. Invalid arguments go back to the model as an error result and never reach the developer's code.
- gives each tool call a deadline (default 30 s)
- generates the idempotency key, so a retried call can be recognised
- wraps tool results as data in the prompt, never as instructions, to limit prompt injection through tool output

**The SDK:**
- turns a function's type hints into the JSON Schema
- calls the function with a `ToolContext` (user, thread, run id, idempotency key)
- sends back the JSON result. If the function raises, the SDK sends the exception's message as an error result, so the model can recover.

### 3. Native tool calling, normalised

Each provider adapter maps its own tool-calling format to one internal form:
- OpenAI-compatible providers: `tools` and `tool_calls`
- Anthropic: `tool_use` and `tool_result` blocks

Messages gain two kinds of part:
- **tool calls**, in assistant messages
- **tool results**, in a new `tool` role

Because the history is provider-neutral, **any tool-capable model can take over mid-run**. Each model call in the loop routes and falls back independently.

The catalog gets a `features` list, each tested before it is set, like `min_image_side` was:
- `tools`: the model calls tools reliably. A run with tools only routes to these models.
- `helpers`: the model also splits work and leads helpers well (section 9).

A new alias, `nexalware/agent`, picks a usable model with both features, with fallback among them: standard tier first, because these models are proven to lead well at a lower cost, then frontier, then small. After them come models with only `tools`, so the alias works on any setup with a tool-capable model; such a run simply does its work without helpers. It is the default model of `Agent`, so an agent can lead helpers without the developer choosing a model.

### 4. Limits, enforced by the engine

| Limit | Default | Enforced |
|---|---|---|
| `max_steps` | 8 | model calls per run |
| `timeout_seconds` | 120 | one deadline for the whole run, tools included, time waiting for approval excluded |
| `max_cost_usd` | none | before every step, from usage × catalog prices |
| tool calls per step | 8 | extra calls are refused with an error result |

**Prices:**
- The catalog gets prices per model: input, output and cache read, in USD per million tokens. They are copied from each provider's pricing page with the date.
- Local models (Ollama) cost 0.
- When `max_cost_usd` is set, models without a price are skipped, because their cost cannot be bounded.
- A run that hits any limit ends with `RunFailed` and the code `limit_exceeded`, naming the limit.

### 5. Memory per thread, stored where the owner chooses

With `memory=True`, the engine stores each thread's history for each agent: user messages, assistant messages, tool calls and tool results.
- **Where:** by default in `.nexalware/agentos.db`, a SQLite file on the developer's machine, using the pure-Go driver `modernc.org/sqlite`, so the build stays free of C dependencies. The owner can choose another place in `nexalware.toml`:

```toml
[memory]
store = "sqlite"                 # sqlite (default), postgres, or none
path = "/secure/disk/agents.db"  # sqlite only; default .nexalware/agentos.db
# url_env = "MEMORY_DATABASE_URL"  # postgres only; the address stays in .env
```

  `none` keeps history only for the length of a run. Other stores come later as memory drivers.
  The store opens the first time an agent with memory runs, so an engine without such agents creates no file and no connection. The SQLite file and its folder are readable only by the engine's user. A Postgres store creates its one table, `agentos_memory`, if it is missing; runs saving to the same thread at once are serialised with a transaction lock.
- **What is kept:** a finished run's user messages, the agent's steps (tool calls and results) and its answer. The engine's own notes are not kept, and images are replaced by a short note, so memory never holds image bytes. A run that fails or is cancelled saves nothing, so a thread never holds half a turn. Each thread keeps its newest `max_messages_per_thread` messages (default 1000); older ones are deleted as new ones are saved.
- **A missing thread is an error.** An agent with memory needs `labels.thread`. If the owner set `store = "none"`, the run still works and the developer is told, in `RunStarted.advice`, that nothing will be remembered.
- **Fitting the context window:** history may take half the context window of the smallest model that may answer; beyond that, the oldest whole turns are dropped. A turn's tool call is never separated from its result.
- **Long conversations cost less (0.3.0):** tool results are most of a long history. When it passes about 20,000 tokens, results older than the person's last three messages and longer than 1,500 bytes are sent as their first 600 bytes and an id. Nothing is deleted from the store, and `read_old_result`, offered only then, reads one in full from this thread. How far results are short is kept per thread (`agentos_memory_shortened`) and moves only when it pays, because every change makes the provider read what is left at full price again (normally about 90% cheaper): after 10 minutes of quiet, when that discount is gone anyway; when it removes at least twice what is left; or when whole old turns would otherwise be dropped. Moving it whenever 5,000 tokens could be saved halved the tokens of a chat but cost 50% more than sending everything. With this rule a 24-message chat without breaks used half the tokens, cost 10% less, and by the end cost about an eighth per message, with the same answers. What people and the agent wrote is never shortened. `shorten_old_results` turns it off.
- **Forgetting:** `agent.forget(thread)` deletes one thread's history, for users who ask to be forgotten. The `ForgetThread` call deletes it for one agent, or for every agent when no agent is named.
- **Privacy:** thread content stays in the owner's store, and it is never written to logs.

### 6. Sensitive actions: approvals, limits and the action log

A tool that declares an effect (`files`, `network`, `screen`, `commands`, `money`, `messages`) or requires approval is **sensitive**. Every call to a sensitive tool is an **action**. Actions must never happen twice by accident, never differ from what was approved, never exceed their limits, and never be lost.

**The action log.** Every action is written to the engine's action log *before* anything happens, and updated at each step:

| Status | Meaning |
|---|---|
| `refused` | Stopped by the engine: over a limit, too many approvals in the run, or the log could not be written |
| `awaiting_approval` | Waiting for the approver |
| `rejected` / `expired` | The approver said no, or nobody answered in time |
| `running` | Sent to the program that runs the tool |
| `done` / `failed` | The tool returned a result, or reported an error |
| `unknown` | Sent, but no result came back: the connection dropped, the tool timed out, or the engine stopped. **It may or may not have happened.** |

- Each record holds the tool, the exact arguments and their SHA-256, effects, amount, run, agent, user, thread, the idempotency key, who approved and when, timings, and the tool's output (up to 16 KiB) or error.
- If the log cannot be written, the action is **refused**: nothing sensitive runs without a record.
- The log lives in the owner's database (`[actions]` in `nexalware.toml`: SQLite by default, in the same private file as memory, or Postgres). It cannot be turned off. `ForgetThread` does not delete actions, because they may be needed as financial or audit records.
- **Review and recovery.** `nexalware agentos actions` lists actions, `unknown` ones first; `actions show <id>` shows one with its idempotency key, so the owner can look the action up with the bank or service it went to; `actions resolve <id> --done|--failed --note "..."` closes an unknown action once checked. The SDK offers the same (`actions.list()`, `actions.get()`, `actions.resolve()`). Only `unknown` (or a stale `running`) action can be resolved, and a resolution is written once, with who resolved it and why.
- **When the connection drops after a tool ran,** the SDK reports the result straight to the action log through `ResolveAction`, so the record shows the real outcome even though the run could not hear it.
- **After a crash,** actions left `running` for longer than any tool may take become `unknown`, and approvals older than the longest wait become `expired`.
- The owner's log line for each step holds ids, statuses and the argument hash, never the arguments.

**Approvals.** For a tool that requires approval:
1. The engine checks the limits, writes the action, and sends `ApprovalRequired` with the exact arguments, a plain summary built from them (never from the model's words), the effects, the amount, and whether it repeats an earlier action of this run.
2. The SDK calls the agent's `approver`, which approves or rejects with a reason. **With no approver, the call is rejected.** The model can never approve: approvals come only from the approver.
3. The approval is **locked to the exact arguments** and **used once**. A second answer to the same approval, an answer after the timeout, or an answer for an ended run is ignored and logged.
4. The model is told the outcome, so it can tell the user what it did not do and why.

**When nobody answers:**
- The run waits up to `approval_timeout_seconds` (default 300, at most 3600). Time spent waiting for a person does not count against the run's `timeout_seconds`.
- With no answer by then, the call is **rejected** with the reason "no answer in time". The run continues, and the model tells the user it did not do it.

**Rules that keep sensitive actions safe:**
- **Never twice by accident.** The SDK runs a call id at most once. The tool gets a stable `idempotency_key` to pass to payment providers and APIs, so even a retry after a crash is charged once. If the model asks for exactly the same action again in one run, the approval request says it is a repeat, and it is rejected unless the approver confirms the repeat.
- **One at a time.** Sensitive calls in a step run one after another, in order, never in parallel, so each is counted before the next is allowed.
- **Money limits, enforced by the engine.** A tool can name its amount argument and set `max_amount` (per call) and `max_total` (per run). The engine refuses a call over either before asking anyone. Every action not refused, rejected or expired counts toward the total, including failed and unknown ones, because they may have happened. A `money` tool must require approval.
- **No blanket approval for money.** "Approve for the rest of the run" is allowed for other tools, never for `money` tools, and never covers repeats.
- **A cap on approvals:** at most 10 approval requests per run, so a confused model cannot flood the approver.
- **No automatic retry.** An action is never retried by the engine. When a sensitive tool fails or its outcome is unknown, the model is told it may or may not have happened and to check before trying again.

Per-user daily limits set by the owner come later, with workflows. Approvals that wait longer, for hours or days and through restarts (approved later from a phone, a channel or a dashboard), need durable runs. They come with workflows ([ADR 0006](0006-workflows.md)): the run is saved, nothing stays open, and it continues when the person answers.

### 7. Observability

One usage log line per model call, as today, now with `run_id`, `agent` and `step`. Then one line per run, with:
- its outcome
- the number of steps and tool calls
- the total tokens and cost
- the duration

Message content and tool arguments are never logged.

**As built (A10).** Every run, whether started by the SDK, used as a tool or working as a helper, ends with one `agent run ended` line: `kind` (`agent`, `agent_tool`, `helper`), `outcome`, `reason` (a stable code such as `upstream_unavailable` or `timeout`, never error text), `steps`, `tool_calls`, `tools` (calls per tool name), `model`, `duration_ms`, tokens and `cost_usd`. Children carry `parent_run`. The line of the run the SDK started counts every run in it and adds `runs_started` and `team`: the tree of agents used as tools and helpers, each with its kind, model, outcome, steps, tool calls, duration and own cost. `nexalware agentos run "task"` tries an agent from the terminal.

### 8. Agents as tools

One agent can use another as a tool. A writer agent can call a researcher agent, which has its own instructions, model and tools:

```python
researcher = Agent(name="researcher", model="nexalware/standard", tools=[search_web])
writer = Agent(model="nexalware/frontier", tools=[researcher.as_tool("Finds facts on the web.")])
writer.run("Write a short brief on soil sensors.")
```

**How it runs:**
- `as_tool()` adds a tool entry whose kind is `agent` and which carries the child's whole agent spec. The tool's arguments are `{"task": string}`.
- When the parent's model calls it, the **engine** runs the child's loop inside the same `RunAgent` stream. It does not go through the SDK.
- The child's own tool calls reach the SDK as ordinary `ToolCallRequested` messages. Each carries the `run_id` and the name (`agent`) of the agent that asked, so the SDK runs the right function. Every agent in one run therefore needs its own name.
- The child's final text goes back to the parent's model as the tool result, wrapped as data like any tool result.

**Rules:**
- **A fresh context.** The child sees only the task it was given, never the parent's conversation or memory. Nothing leaks between agents unless the parent passes it on.
- **Shared limits.** The child has its own `max_steps` and `max_cost_usd`. Its time and cost count against the parent's `timeout_seconds` and `max_cost_usd`, so nesting can never escape the budget. Its words go to the parent's model only, never to the user; the user sees progress such as "Asked researcher for help".
- **Failures stay contained.** A child that fails or hits a limit returns an error result to the parent's model, which can recover. It does not end the parent's run.
- **Bounded depth.** Specs are sent inline as a tree, so an agent cannot call itself. Nesting is limited to 3 levels.
- **Approvals pass up.** A child's `requires_approval` tool raises `ApprovalRequired` on the same stream, with the child's name in `agent`, and the parent's approver decides, within the parent's approval timeout. The cap of 10 approvals covers the whole run. The agent tool itself cannot require approval or have effects or limits: those belong on the child's own tools, where the action is.
- **Observability.** Each child run has its own `run_id` and the parent's as `parent_run_id` in logs.

**When to use which:**

| Use | When |
|---|---|
| One agent with tools | One job that takes minutes and whose steps the model can choose |
| Agents as tools | Several specialists, each with its own tools and instructions, and the model decides who works when |
| Helpers (section 9) | A big job the agent splits by itself into parts that run at the same time |
| A remote agent ([ADR 0007](0007-agent-to-agent.md)) | The specialist is an agent that runs somewhere else, built with AgentOS or anything that speaks A2A |
| A workflow ([ADR 0006](0006-workflows.md)) | You decide the order of steps, the work may take hours or days, or it must survive restarts and wait for people |

### 9. Agents that bring in helpers by themselves

> **Renamed.** Helpers are called **crew agents** since 0.2.0a3: `crew_agents=4`, `start_crew_agent`, `list_crew_agents`, `cancel_crew_agent`, `CrewAgentSummary`. This section keeps the words used when it was decided.

The developer creates one agent, as usual. **The agent decides** whether a request needs helpers:
- a simple request: it does the work itself
- a request with one separate part: it starts one helper
- a big request with independent parts: it starts several helpers **at the same time**, gives each its part and the tools it needs, handles each answer as soon as it arrives, and combines them

```python
agent = Agent(
    model="nexalware/frontier",
    tools=[tools.web_search, tools.web_fetch, tools.files(folders=["~/data"])],
    max_cost_usd=1.00,
)

for event in agent.stream("Compare the solar market in Nigeria, Kenya and Ghana and recommend one."):
    print(event)          # "helper#1 started: Nigeria", "helper#2 finished", ...
```

The developer writes no workers and no team. Helpers are on by default (`helpers=4`, the most that run at once, at most 16); `helpers=0` turns them off.

**How it runs:** the engine gives the agent four built-in tools, and adds short instructions on when to use them (parts that are independent, need different tools, or are too large for one context):

| Tool | What it does |
|---|---|
| `start_helper(task, tools, tier)` | Starts a helper with its own instructions for one part, and returns a task id at once. `tools` is chosen from the agent's own tools; `tier` is the agent's tier or a cheaper one. |
| `next_result(wait_seconds)` | Waits for whichever helper finishes first and returns its answer. Called again, it returns the next one. |
| `list_helpers()` | Shows each helper: running, done, failed or cancelled. |
| `cancel_helper(id)` | Stops a helper that is no longer needed. |

**Rules:**
- **A helper never has more than its agent.** Only the agent's own tools, the same or a cheaper tier, and a share of the same limits. The agent cannot give a helper anything the developer did not give the agent.
- **Helpers do not start helpers.** One level only, so the number of agents is always bounded by `helpers`.
- **Shared budget.** Every helper's cost counts against the agent's `max_cost_usd`, and all share its `timeout_seconds`. Starting a helper is refused once the budget left is too small.
- **Only capable models lead.** The helper tools are offered only to models with the `helpers` feature. Helpers themselves may use a cheaper tier, which keeps cost down: a strong model plans, cheaper ones do the parts.
- **A clear warning for small models.** An agent whose model cannot lead helpers still works, doing everything itself. The engine sends this advice in the run's first event (`RunStarted.advice`), and the SDK shows it to the developer, never the end user, once per agent as a warning, e.g.: "llama-3.1-8b is fast and cheap but not reliable at splitting big tasks, so this agent will do all the work itself. For better results on big tasks, use the default model (nexalware/agent)." `helpers=0` silences it. If a run falls back mid-way to a model without the feature, it stops starting helpers and finishes with what it has.
- **The owner decides too.** `[agents] helpers = 0` in `nexalware.toml` turns helpers off for every agent, or caps the number.
- **Fresh context.** Each helper sees only its task, never the conversation or memory.
- **Failures stay contained.** A failed helper returns an error answer; the agent can retry, try another way, or continue without it.
- **Approvals pass up.** A helper's risky tool asks the agent's approver, one request at a time.
- **Nothing is left running.** When the agent finishes, fails or is cancelled, every helper is cancelled.
- **Providers are protected.** Helpers share the engine's rate-limit pauses, circuit breakers and fallback.
- **Tools run in parallel in the SDK too.** The SDK runs tool calls from different helpers at the same time (threads, or `async` functions). A tool that must not run twice at once is marked `parallel=False`.
- **Seeing what happened.** Each helper has its own `run_id` and its agent's as `parent_run_id`, so the owner sees a tree with a timeline and the cost of each helper.

**Keeping the user informed.** While helpers work, the agent talks to the user the way a person leading a team would:

```
I've split this into three parts and started a helper for each: Nigeria, Kenya and Ghana.
Kenya is done: the market grew about 30% last year, mostly home systems. Still waiting for Nigeria and Ghana.
Nigeria is done: the biggest market, but import costs are high. Still waiting for Ghana.
All three are back. My recommendation is Kenya, because...
```

- **Updates as answers arrive.** After each `next_result`, the agent tells the user what that helper found and who it is still waiting for, then waits for the next. Its words stream as `TextDelta`; the engine's instructions ask for this and keep each update short.
- **Status beside the words.** `Progress` events say which helpers started, finished or failed, so an app can show a list or progress bar, and Alisa can say "one moment" or read updates aloud.
- **Plain words only.** A failed helper shows as "I couldn't finish the Ghana part"; the technical reason goes to the owner's log, never to the user.
- **The final answer streams too,** word by word, after the last update.

```python
for event in agent.stream("Compare the solar market in Nigeria, Kenya and Ghana and recommend one."):
    if event.kind == "text":
        print(event.text, end="", flush=True)
    elif event.kind == "progress":
        show_status(event.helpers)        # e.g. "2 of 3 done"
```

**Streaming, simple wherever the words go.** Most agents run in web apps, APIs, phone apps, chat channels and voice apps, not in a terminal. So the engine always streams, and the SDK lets the developer send the words wherever their app needs them:

```python
reply = agent.run(question)                          # waits; returns the complete answer
for text in agent.stream(question):                  # plain text as it is written, updates included
    print(text, end="")

return StreamingResponse(agent.stream(question))     # e.g. straight to a browser with FastAPI
agent.run(question, on_text=send_to_websocket)       # or to any function: a socket, a channel, a speaker

async for text in agent.astream(question):           # the same in async apps
    await websocket.send_text(text)

for event in agent.stream(question, events=True):    # detailed events: progress, helpers, tool calls
    ...
```

- `run()` returns an answer written to stand on its own, so a developer who shows only that loses nothing. `reply.updates` keeps the updates given along the way, and `reply.helpers` each helper's task, outcome, time and cost.
- **Nothing is printed by default.** Printing to the terminal would put users' private conversations in server logs and show answers twice. For scripts and demos, `Agent(..., stream=True)` makes `run()` show the answer live in the terminal as well as return it.

**Staying reliable with many helpers.** A team must not break because one part did:
- **Each helper is isolated.** It has its own deadline, its own fallback across providers, and retries for passing errors. A failure becomes an answer the agent can use, never a crash of the run.
- **Time and money are kept for the end.** The last part of the run's time and budget is reserved for the agent to combine the answers. When time runs short, unfinished helpers are cancelled and the agent answers with what it has, saying which parts are missing, instead of failing.
- **Bursts are smoothed.** Helpers queue for `helpers` slots and for each provider's limits, and share rate-limit pauses and circuit breakers, so many helpers do not get a key blocked or all fail together.
- **Clean stops.** Cancelling the agent, or the developer's program closing the stream, stops every helper and every waiting tool call.
- **Every event is labelled** with its helper's run id, so updates, tool calls and approvals from helpers running at once never mix up.
- **Tested for it.** Conformance scenarios with fake providers cover: a slow helper, a failing helper, every helper failing, a rate-limit burst, a fallback mid-helper, the budget running out, cancel mid-team, and many helpers at once. The engine's tests run with Go's race detector, and live tests run a real team on each provider.

**Named specialists stay possible.** A developer who wants fixed specialists, each with its own instructions and model, passes them as tools (section 8): `tools=[researcher.as_tool("Finds facts.")]`. The agent can start several of them at once in the same way.

**Workflows or helpers:** helpers are decided at run time and last minutes. A fixed split that must survive restarts is a workflow with `ctx.parallel` ([ADR 0006](0006-workflows.md)), whose steps can be agents with helpers.

**As built.** Choices made while building helpers:
- `start_helper` also takes `label`, a few words naming the part for the user (e.g. "Nigeria"); progress events and `HelperSummary.task` carry it.
- The helper tools are offered only when the agent's model, tier or `nexalware/agent` has a usable model with the `helpers` feature. If the run falls back to a model without it, `start_helper` is refused and the agent finishes the work itself.
- Only the run's own agent leads helpers. Helpers and agents used as tools never get the helper tools.
- A helper's tool calls reach the SDK with the agent's name in `agent` and the helper's own `run_id`, so the SDK runs the agent's functions.
- Helpers share the agent's memory of sensitive actions, so repeats and `max_total` count across all of them, and every sensitive call of the team runs and asks one at a time.
- A helper can be started only while at least 30% of the run's time and budget is left; `next_result` waits at most until the last 15% of the time, which is kept for the final answer.
- `next_result` returns at once when the user sends a message, so the agent can read it.
- The tool names `start_helper`, `next_result`, `list_helpers` and `cancel_helper` are reserved.
- The live tests (`make live`) check, for each tool-calling model: told to use one helper per part, it starts them, collects every answer, tells the user about each and combines them correctly; and a simple request gets no helpers. Whether it brings in helpers on its own is logged, not judged. On 2026-12-03, Claude Opus 5.5, Fable 5.2, Sonnet 5.5, Haiku 5.5 and gpt-oss-120b passed twice; Qwen 3.8 led its helpers but told the user nothing while they worked, so it is not marked.

### Out of v0

- `knowledge=` (RAG)
- `handover=`
- structured output (`output=`)
- durable runs and approvals
- workflows ([ADR 0006](0006-workflows.md))
- tools as out-of-process drivers (the extensibility ADR)
- the built-in toolbox, MCP servers and owner permission settings ([ADR 0008](0008-built-in-tools-and-permissions.md))

The SDK refuses these arguments with a clear "not yet available" message instead of ignoring them.

## Consequences

- One new RPC. The existing models RPCs are unchanged.
- Every provider adapter gains tool calling. Each needs live tests for: a tool call, a parallel tool call, a tool error, and a mid-run fallback to another provider.
- The catalog gains `features` and prices, which must be kept current. `nexalware agentos models check` will flag missing prices.
- SQLite adds one pure-Go dependency and one file in `.nexalware/`.
- The conformance suite gains its first agent scenarios: a tool call, invalid arguments, a tool exception, each limit, approve and reject, cancellation, mid-run fallback, and an agent used as a tool with its limits shared.
