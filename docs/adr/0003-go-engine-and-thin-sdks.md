# ADR 0003: One Go engine, thin SDKs in Python, TypeScript and Go

**Status:** Accepted
**Date:** 2026-12-02

## Context

Nexalware AgentOS ships in three languages. Writing the whole toolkit natively in each, as LangChain does, doubles the work and the bugs, and the versions drift apart. A shared core in Rust wrapped for each language (the Polars and Pydantic-core approach) keeps behaviour identical, but an agent framework constantly calls back into the developer's own functions, which is awkward across that boundary.

Nexalware AgentOS's job is closer to an operating system than a library: run agents durably, schedule work, talk to models, keep memory and traces. That logic should exist once.

## Decision

### The engine

The **AgentOS engine** is one Go program and holds all the logic:

- models: catalog, tiers, fallback, circuit breakers, caching, streaming, images, speech, cost
- the agent loop, limits and guardrails
- durable workflows
- memory and knowledge
- channels, devices and safety
- tracing

Go because it builds one dependency-free binary for macOS, Linux and Windows on Intel and ARM, including edge devices; uses little memory; handles many concurrent runs well; and matches the team's backend language.

- **Storage:** SQLite on a laptop or edge device, PostgreSQL in production. SQLite uses a pure-Go driver, so the engine needs no C toolchain and cross-compiles with one command.
- **Configuration:** `nexalware.toml` plus environment variables. Secrets are only ever read from the environment or secret files, never from `nexalware.toml`.

### The SDKs

The **SDKs** are thin. They define agents, tools and workflows, start runs, stream events and run the developer's own tool and workflow code when the engine asks.

The SDK and engine talk over a **versioned gRPC protocol** defined in `proto/nexalware/agentos/v1`, with a bidirectional stream through which the engine hands tool and workflow tasks to the SDK, as Temporal's workers do. Locally the connection is a Unix socket, or a named pipe on Windows. Over a network it needs TLS and an engine token.

| Language | Package | Engine delivery |
|---|---|---|
| Python | `pip install nexalware-agentos` | Platform wheels include the engine binary; the SDK starts it automatically |
| TypeScript | `npm install @nexalware/agentos` | Per-platform optional packages carry the binary, as esbuild does; started automatically |
| Go | `go get github.com/nexalware/nexalware-agentos` | Can run the engine in-process as a Go library, or connect to a running engine |

### Three ways to run, same engine

1. **Embedded:** the SDK starts the engine beside the app. The default; zero setup.
2. **Sidecar:** the engine runs in its own container next to the app.
3. **Shared service:** one engine deployment on PostgreSQL serves many app instances. The production setup for webhooks and durable workflows.

### Keeping three SDKs identical

- One **conformance suite** in `conformance/` runs the same scenarios against every SDK: fallback, tool calls, approvals, streaming, crash and resume, cancellation. An SDK release must pass it.
- The protocol changes only additively within `v1`, following the repository's contract rules. Each SDK declares the protocol versions it supports, and the engine refuses unsupported ones with a clear upgrade message.

### Repository layout

```
engine/              Go: the engine
sdk/python/          Python SDK
sdk/typescript/      TypeScript SDK
sdk/go/              Go SDK
proto/               engine protocol and shared contracts
conformance/         cross-SDK behaviour tests
website/             Next.js site and SDK documentation
backend/             future Nexalware Cloud services (paused)
docs/                architecture and decisions
```

## Consequences

- Logic is written and fixed once; a new language needs only a thin SDK and a passing conformance run.
- The design, decisions and tests of the earlier Python model gateway port to the engine's models module in Go.
- Developers never manage the engine in development: installing the SDK is enough. In production they add one container or binary.
- Tool and workflow code runs in the developer's process, so it can use their libraries, database clients and secrets directly. The engine never needs their database credentials.
- Workflows resume after crashes by replaying the developer's workflow function and returning saved results for completed steps. Side effects must therefore live inside steps; the SDK documentation and runtime checks enforce this.
- The engine binary must be built and signed for every supported platform on each release, so release automation is part of version 1.
