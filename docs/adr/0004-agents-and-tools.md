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
rpc RunAgent(stream AgentClientMessage) returns (stream AgentServerMessage);
```

**The client** (SDK) sends:
- `StartRun` first. It carries the agent spec, the user's message, and the `thread` and `user` ids.
- Then `ToolResult` messages and `ApprovalDecision` messages as the engine asks for them, and `Cancel` if it wants to stop.

**The engine** sends:
- `RunStarted`
- `ToolCallRequested`: a call id, the tool name, JSON arguments and an idempotency key
- `ApprovalRequired`
- `RunCompleted`: the text, steps, usage and cost
- `RunFailed`: a stable error code

The agent spec is sent with every run, not registered in advance:
- name, model or tier, instructions, memory on or off, limits
- one entry per tool: name, description, JSON Schema of the arguments, `requires_approval`, `side_effects`

This keeps the engine stateless about code. It also means any language's SDK only needs to produce this spec.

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

The catalog gets a `features` list. `features = ["tools"]` marks models that call tools reliably (tested, like `min_image_side` was). A run with tools only routes to those models.

### 4. Limits, enforced by the engine

| Limit | Default | Enforced |
|---|---|---|
| `max_steps` | 8 | model calls per run |
| `timeout_seconds` | 120 | one deadline for the whole run, tools included |
| `max_cost_usd` | none | before every step, from usage × catalog prices |
| tool calls per step | 8 | extra calls are refused with an error result |

**Prices:**
- The catalog gets prices per model: input, output and cache read, in USD per million tokens. They are copied from each provider's pricing page with the date.
- Local models (Ollama) cost 0.
- When `max_cost_usd` is set, models without a price are skipped, because their cost cannot be bounded.
- A run that hits any limit ends with `RunFailed` and the code `limit_exceeded`, naming the limit.

### 5. Memory per thread, in SQLite

With `memory=True`, the engine stores each thread's history for each agent: user messages, assistant messages, tool calls and tool results.
- **Storage:** `.nexalware/agentos.db`, using the pure-Go driver `modernc.org/sqlite`, so the build stays free of C dependencies. PostgreSQL comes with the shared-service mode.
- **Fitting the context window:** when the history does not fit the chosen model, the oldest whole turns are dropped. A turn's tool call is never separated from its result.
- **Privacy:** thread content stays on the developer's machine, and it is never written to logs.

### 6. Approvals, inside the open run (v0)

When a `requires_approval` tool is called:
1. The engine sends `ApprovalRequired` and waits.
2. The SDK calls the agent's `approver` function, which returns approve or reject with a reason.
3. With no approver, the call is **rejected**: a safe default.
4. The model is told the outcome.

Approvals that survive restarts (a run paused for hours, approved from a channel or the dashboard) need durable runs. They come with workflows.

### 7. Observability

One usage log line per model call, as today, now with `run_id`, `agent` and `step`. Then one line per run, with:
- its outcome
- the number of steps and tool calls
- the total tokens and cost
- the duration

Message content and tool arguments are never logged.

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
- The child's own tool calls reach the SDK as ordinary `ToolCallRequested` messages. Each carries the `run_id` of the agent that asked, so the SDK runs the right function.
- The child's final text goes back to the parent's model as the tool result, wrapped as data like any tool result.

**Rules:**
- **A fresh context.** The child sees only the task it was given, never the parent's conversation or memory. Nothing leaks between agents unless the parent passes it on.
- **Shared limits.** The child has its own `max_steps`. Its time and cost count against the parent's `timeout_seconds` and `max_cost_usd`, so nesting can never escape the budget.
- **Failures stay contained.** A child that fails or hits a limit returns an error result to the parent's model, which can recover. It does not end the parent's run.
- **Bounded depth.** Specs are sent inline as a tree, so an agent cannot call itself. Nesting is limited to 3 levels.
- **Approvals pass up.** A child's `requires_approval` tool raises `ApprovalRequired` on the same stream, and the parent's approver decides.
- **Observability.** Each child run has its own `run_id` and the parent's as `parent_run_id` in logs.

**When to use which:**

| Use | When |
|---|---|
| One agent with tools | One job that takes minutes and whose steps the model can choose |
| Agents as tools | Several specialists, each with its own tools and instructions, and the model decides who works when |
| A workflow ([ADR 0006](0006-workflows.md)) | You decide the order of steps, the work may take hours or days, or it must survive restarts and wait for people |

### Out of v0

- `knowledge=` (RAG)
- `handover=`
- structured output (`output=`)
- streaming the final text word by word
- durable runs and approvals
- workflows ([ADR 0006](0006-workflows.md))
- tools as out-of-process drivers (the extensibility ADR)

The SDK refuses these arguments with a clear "not yet available" message instead of ignoring them.

## Consequences

- One new RPC. The existing models RPCs are unchanged.
- Every provider adapter gains tool calling. Each needs live tests for: a tool call, a parallel tool call, a tool error, and a mid-run fallback to another provider.
- The catalog gains `features` and prices, which must be kept current. `nexalware agentos models check` will flag missing prices.
- SQLite adds one pure-Go dependency and one file in `.nexalware/`.
- The conformance suite gains its first agent scenarios: a tool call, invalid arguments, a tool exception, each limit, approve and reject, cancellation, mid-run fallback, and an agent used as a tool with its limits shared.
