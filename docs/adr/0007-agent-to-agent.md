# ADR 0007: Agent to agent (A2A)

**Status:** Proposed
**Date:** 2026-12-03

## In plain words

Agents built on AgentOS must be able to work with agents built anywhere else, and the other way round:
- **Call other agents.** Your agent can hand a job to an agent that runs in another program, on another machine or at another company, and use its answer. It works the same way as calling one of your own agents.
- **Be called by other agents.** You can let outside agents send jobs to your agent. You choose which agents are offered, who may call them and how much they may use.

Both sides speak **A2A (Agent2Agent)**, the open standard for agents talking to each other, so AgentOS works with any agent that supports it, whatever it was built with.

Nothing is offered to the outside unless you turn it on.

## Context

[ADR 0004](0004-agents-and-tools.md) lets one agent use another as a tool, but only inside the same engine. [ADR 0006](0006-workflows.md) runs long work that survives restarts. Neither lets an agent work with an agent that someone else runs.

A2A is the open protocol for that, run by the Linux Foundation. Version 1.0 ([specification](https://a2a-protocol.org/latest/specification/)) gives:
- an **Agent Card** at `/.well-known/agent-card.json`: the agent's name, skills, address, protocol versions and how to authenticate; it may be signed (JWS)
- **tasks**: a unit of work with an id and a state (`submitted`, `working`, `input-required`, `auth-required`, `completed`, `failed`, `canceled`, `rejected`)
- **messages** and **artifacts** made of parts: text, file bytes, a file URL or structured data
- a **context id** that groups the tasks of one conversation
- operations `SendMessage`, `SendStreamingMessage`, `GetTask`, `ListTasks`, `CancelTask`, `SubscribeToTask`, push notification settings, and `GetExtendedAgentCard`
- three bindings for the same operations: JSON-RPC 2.0, HTTP+JSON, and gRPC (`lf.a2a.v1.A2AService`)
- authentication declared on the card (API key, HTTP auth, OAuth 2, OpenID Connect, mutual TLS), sent with every request, over TLS

**Approaches we considered:**

| Approach | Verdict |
|---|---|
| Our own agent-to-agent protocol | Rejected. It would only reach other AgentOS agents. |
| A2A in each SDK | Rejected. Every language would repeat the protocol, the security and the limits, and they would drift apart ([ADR 0003](0003-go-engine-and-thin-sdks.md)). |
| **A2A in the engine, as one module** | **Chosen.** One implementation for every SDK, with the engine's limits, logs and security. |

## Decision

### 1. Calling a remote agent

A remote agent is declared once in `nexalware.toml`, so its address and credentials stay out of code:

```toml
[a2a.remotes.travel]
card = "https://agents.example.com/.well-known/agent-card.json"
token_env = "TRAVEL_AGENT_TOKEN"
```

In code, it is used like any agent:

```python
travel = RemoteAgent("travel")
planner = Agent(model="nexalware/standard", tools=[travel.as_tool("Books trains and hotels.")])
planner.run("Plan two days in Lagos next week.")

travel.send("Find a hotel near Victoria Island.")   # or call it directly
```

**How it runs:**
- The engine fetches the card, checks it (below), and picks the first interface it supports, preferring gRPC, then HTTP+JSON, then JSON-RPC.
- `as_tool()` works like agents as tools in ADR 0004: the tool's argument is `{"task": string}`; the engine sends it as one A2A task and returns the result to the parent's model **as data, never as instructions**.
- One parent thread maps to one A2A `contextId`, so follow-up calls in the same conversation reach the same remote conversation.
- When the remote agent asks for more input (`input-required`), the parent's model sees the question as the tool result and can answer with another call. `auth-required` fails the call with a clear message to the owner.
- Text, data and files go both ways. Files are size-limited and their type is checked.

**Rules (the same as ADR 0004 where they apply):**
- **A fresh context.** The remote agent gets only the task text. Never the parent's conversation, memory, keys or labels.
- **Shared limits.** Its time counts against the parent's `timeout_seconds`. A remote agent's cost is unknown, so a remote may set `max_calls_per_run`, and every call is counted per remote in usage records.
- **Failures stay contained.** A remote that fails, times out or is rejected returns an error result the parent's model can recover from. Remotes get the same circuit breakers as model providers.
- **Long jobs belong in workflows.** A remote task that takes longer than the run's limit is started from a workflow step ([ADR 0006](0006-workflows.md)), which waits for it durably by polling or push notification.

### 2. Offering your agents

The owner turns on the A2A listener and lists exactly which agents it offers:

```toml
[a2a]
listen = "0.0.0.0:8443"
tls_cert = "certs/agent.crt"
tls_key = "certs/agent.key"

[a2a.agents.support]
description = "Answers questions about our products."
skills = [{ id = "orders", name = "Order status", description = "Looks up an order." }]
callers = ["partner-a"]
max_tasks_per_minute = 30

[a2a.callers.partner-a]
token_env = "PARTNER_A_TOKEN_SHA256"
```

The agent itself is still defined in code, because its tools run in the developer's process:

```python
support = Agent(model="nexalware/standard", tools=[order_status])
support.serve("support")          # takes tasks from outside agents until stopped
```

**How it runs:**
- `serve()` opens a stream to the engine, like `RunAgent`. Each incoming A2A task becomes one agent run on that stream, and its tool calls run in the developer's process as usual.
- The engine publishes the Agent Card from `nexalware.toml`, serves the A2A operations, and turns A2A states into run events and back: a run that needs approval or more input shows as `input-required`; cancel ends the run.
- The A2A `contextId` becomes the run's `thread`, prefixed with the caller's name, so callers never share memory and one caller cannot reach another's conversation.
- If no program is serving that agent, new tasks are rejected with a clear error, and the card stays published.
- Streaming (`SendStreamingMessage`, `SubscribeToTask`) sends status and artifact updates as the run goes.

### 3. Security

Off by default, and closed until the owner opens it:
- **No listener** unless `[a2a] listen` is set. The engine's own socket is never exposed.
- **TLS required**, except on `127.0.0.1` for local testing.
- **Every request is authenticated.** v1 supports bearer tokens (stored only as hashes) and mutual TLS; OAuth 2 / OpenID Connect come later. A caller only reaches the agents that list it.
- **Limits per caller:** tasks per minute, open tasks, message size, file size and run budget. Callers never choose the model or the limits.
- **Remote output is untrusted.** It is passed to the model as data, never as system text, and never runs a tool by itself.
- **Outgoing calls are guarded.** Only declared remotes are called. Addresses inside private networks are refused unless the remote is marked `private = true`. Push notification URLs follow the same rules (no SSRF).
- **Cards are checked.** HTTPS only. A signed card is verified, and a remote can pin the signing key (`card_key`). A card that changes its address or auth is used only after the owner reloads it.
- **Secrets stay in `.env`.** Tokens are never written to logs, cards or usage records.
- **Every task is logged** with the caller, agent, task id, context id, state, duration and usage, for the owner only.

### 4. One implementation

- A new engine module `a2a` holds the listener, the client, cards, auth and the mapping to runs.
- Wire types come from the official `lf.a2a.v1` proto. We use the official Go SDK if it fits our security and dependency rules; otherwise we generate from the proto.
- A2A version 1.0 is the target. The `A2A-Version` header is checked, and unsupported versions get the standard error.
- Interop is tested against the official SDK clients and servers in other languages, and the conformance suite gains A2A scenarios.

### Phases

| Phase | What |
|---|---|
| A1 | Call remote agents: cards, `SendMessage`, `GetTask`, `CancelTask`, as tools and directly, bearer tokens |
| A2 | Offer agents: listener, card, `serve()`, auth per caller, limits, HTTP+JSON and JSON-RPC |
| A3 | Streaming both ways, gRPC binding, `ListTasks` |
| A4 | Long tasks: push notifications, remote tasks inside workflows |
| A5 | Signed cards we publish, extended card, OAuth 2 / OpenID Connect, mutual TLS |

A1 needs Agent v0 ([ADR 0004](0004-agents-and-tools.md)); A4 needs workflows ([ADR 0006](0006-workflows.md)).

## Consequences

- AgentOS agents can work with any A2A agent, in any language or framework, and they can be offered to them.
- The engine can listen on the network for the first time. That is why it is off by default, needs TLS and auth, and is limited per caller.
- New settings sections `[a2a]`, `[a2a.remotes.*]`, `[a2a.agents.*]` and `[a2a.callers.*]`, all hot-reloaded and validated like `[models]`.
- The SDKs gain `RemoteAgent` and `Agent.serve()`, both thin.
- A2A changes over time; the module must follow its releases and keep earlier versions working where the spec asks for it.
