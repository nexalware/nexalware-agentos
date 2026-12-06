# ADR 0005: The engine as a kernel: modules, drivers and a public protocol

**Status:** Accepted
**Date:** 2026-12-02

## In plain words

Today the engine is one program that does one thing: talk to models. Agents, memory, workflows, devices and other people's extensions come next. Each needs a place to plug in.

This ADR turns the engine into a **kernel** with three parts:
- **Modules** are features compiled into the engine. Models is the first; agents and memory come later.
- **Drivers** are separate programs, written in any language, that the engine starts and supervises. A crashing driver never takes the engine down.
- **The protocol** is the public contract between the engine and its SDKs. Anyone may build their own SDK against it, and a conformance suite proves that SDK behaves correctly.

The engine also becomes usable as a Go library.

Linux works the same way. The kernel is small and stable. Features are modules. Hardware support comes from drivers. Programs use system calls, which never break.

## Context

[ADR 0003](0003-go-engine-and-thin-sdks.md) put all the logic in one Go engine with thin SDKs. Today the engine has:
- one feature: the models module, with providers, catalog, routing, fallback, voice and Ollama supervision
- `main` and the reloader wiring that feature in by hand: configuration, hot reload, the gRPC server, the Ollama supervisors

That worked for one feature, but it does not scale:
1. **Every new feature would edit `main` and the reloader.** Agents, memory and workflows would each add their own start-up, reload and shutdown code to the same functions.
2. **Only we can add providers.** A company with its own model server, or a provider we do not support, must fork the engine.
3. **The protocol has no guard.** Nothing stops a change that breaks existing SDKs, and nothing proves a new SDK behaves like the Python one.
4. **Go programs cannot embed the engine.** They must run it as a separate process.

Nexalware itself will be rebuilt on AgentOS: devices, its cloud and the agent products. So these limits would hit us first.

## Decision

### 1. A kernel with modules

**The kernel** owns what every feature needs:
- the lifecycle: start, run, reload and stop
- loading `nexalware.toml` and `.env`, and hot reload
- the gRPC server, the engine token and the protocol handshake
- logging, and the engine's status and health
- the drivers (section 3)

**A module** is a feature compiled into the engine. It implements one interface:

```go
type Module interface {
    Name() string                                // e.g. "models"; also its nexalware.toml section
    Settings() any                               // an empty struct its section is decoded into
    Start(ctx context.Context, env Env) error    // build from settings; start background work
    Reload(env Env) error                        // apply changed settings; keep the old ones on error
    Register(r *Registrar)                       // claim the protocol methods it serves
    Health() Health                              // ready, degraded or failed, with a reason
    Stop(ctx context.Context) error              // stop background work
}
```

The protocol is one gRPC service, `Engine`, so it cannot be split into a service per module without breaking every SDK. Instead the **registrar** builds that one service from parts:
- each module claims the methods it serves, e.g. models claims `Chat`
- the kernel keeps `Hello` and `Status`
- a method claimed twice, or one that does not exist, stops the engine at start-up
- methods nobody claims answer `Unimplemented`

SDKs see exactly the same service as before.

**Settings.** The kernel decodes `nexalware.toml` in one strict pass into a document built from every module's settings type:
- errors point at the right line
- a section no module owns is refused
- a misspelt setting is refused with its name

`Env` gives a module:
- its own section of `nexalware.toml`, e.g. `[models]`
- the secrets it is allowed to read
- a logger already labelled with the module's name
- the drivers of the kinds it serves

How the kernel uses modules:
- **Order:** it starts modules in a fixed order and stops them in reverse.
- **Start-up failures:** if a module fails to start, the engine refuses to start and names the module and the reason. A half-working engine is harder to debug than one that says what is wrong.
- **Reload:** it reads the files once and hands each module its section. A module that rejects new settings keeps its old ones, as the engine does today, and the failure is logged once.
- **Unknown settings:** a top-level section that no module claims is an error. This keeps today's protection against typos in `nexalware.toml`.
- **Status:** `nexalware agentos engine status` shows each module's state. The `Status` RPC gains a module list; the change only adds fields.

**The models module** is today's `internal/models` and nothing changes for users:
- the `[models]` settings and the protocol calls stay the same
- providers, routing, voice and the Ollama supervisors move behind the module interface
- the reloader's model-specific code moves into the module's `Reload`

**Layout:**

```
engine/
  internal/kernel/            kernel, Module, Env, registrar, lifecycle, settings, Hello and Status, the drivers manifest
  internal/driverhost/        starting, handshaking, health-checking and restarting drivers
  internal/modules/models/    today's internal/models, its [models] settings and its protocol methods
  internal/transport/         listening socket, engine token, the Nexalware error format
  cmd/nexalware-engine/       flags, then kernel.Run: about 30 lines
  cmd/nexalware/              the command-line client, unchanged
```

The kernel stays under `internal/` until section 5. Making it public earlier would freeze its API before we have learned what it needs.

### 2. The protocol is the public contract

**Public means:**
- the official SDKs use only the public protocol, with no private calls
- anything an official SDK can do, a third-party SDK can do too

**Two guards keep the contract:**

**1. The breaking-change check.** `buf lint` and `buf breaking` run in `make check`:
- `buf breaking` compares `proto/` with a saved snapshot of the last release, `proto/baseline.binpb`
- removing or renumbering a field, changing a type or renaming a call fails the check
- within `v1`, changes may only add
- the snapshot is updated as part of each release
- once the repository is on GitHub, CI runs the same check on every pull request

**2. The conformance suite.** It lives in `conformance/` and proves an SDK behaves like the others:
- **Scenarios are data files.** Each scenario sets up fake providers, makes calls and states the expected results. Examples: fallback, a stream cancelled halfway, an unreachable engine, a protocol mismatch, an error code.
- **The harness starts everything.** It runs a real engine wired to fake providers, then a small *runner* program from the SDK under test, and compares results.
- **Every SDK must pass.** An official SDK passes before each release. A third-party SDK (Rust, Java, Swift) proves itself with `nexalware agentos conformance -- <runner command>`.

### 3. Drivers: extensions as separate programs

A **driver** is a program the engine starts and talks to over gRPC on a private Unix socket (a named pipe on Windows). Terraform providers and Kubernetes storage drivers work the same way.

**Why separate programs:**
- A driver can be written in any language.
- A crash, memory leak or bad dependency in a driver cannot take the engine down.
- A driver written once works from every SDK: Python, TypeScript and Go apps all use the same driver. This is the key difference from toolkits whose integrations are per-language packages.

**Rejected:**
- **Go's `plugin` package:** it breaks whenever the engine and plugin are built with different Go or library versions, and it does not work on Windows.
- **WebAssembly for now:** it is a strong option for small sandboxed extensions later, but too limited today for drivers that need the network and native libraries.

**The manifest.** Drivers are declared in `nexalware.toml`. This is the engine's boot sequence, written by the operator:

```toml
[drivers.acme-llm]
kind = "model"                           # model and tool now; memory, channel, device, guard later
command = ["./drivers/acme-llm"]         # the user installs it; the engine never downloads drivers
secrets = ["ACME_API_KEY"]               # the only variables from .env the driver receives
```

**Boot sequence for each driver:**
1. **Start.** The engine starts `command` in a clean environment: only the listed `secrets`, plus the socket path. It is not handed the engine's own keys or token.
2. **Handshake.** The driver reports its driver-protocol version, kind, name and version. A mismatch stops that driver with a clear message.
3. **Register.** A model driver lists its models. They join routing as one more provider, so fallback, circuit breakers, rate-limit pauses and usage records work unchanged.
4. **Supervise.** Health checks run continuously. If the driver crashes:
   - its models are skipped, just as missing Ollama models are today
   - the driver is restarted after 1, 2, 4… up to 60 seconds
   - each change is logged once

**The driver protocol is separate from the SDK protocol:**
- package `nexalware.agentos.driver.v1` in `proto/nexalware/agentos/driver/v1/`
- the same additive-only rules and breaking-change check as the SDK protocol
- a model driver implements `Describe`, `Complete`, `StreamComplete`, `Transcribe` and `Synthesize`; the last two are optional

**Model drivers come first,** because agents and tools are postponed (ADR 0004). Built-in providers (OpenAI, Anthropic, Groq, Ollama) stay compiled in; drivers are for everything else. Tool drivers follow with Agent v0.

**What the engine enforces, honestly:**

| Control | v1 |
|---|---|
| Secrets | **Enforced:** a driver receives only the variables it lists |
| Crash isolation | **Enforced:** separate process; supervised and restarted |
| Engine token and keys | **Enforced:** never passed to drivers |
| Network and file access | **Not enforced in v1.** A driver runs with the user's own permissions, like any program they install. Operating-system sandboxing comes later. The manifest will gain `network` and `files` lists then. |

So **installing a driver means trusting it**, as with any program, and the docs say so plainly. No driver is downloaded or installed automatically.

### 4. The driver kit

The driver kit makes writing a driver an afternoon's work:
- **A Go package:** `github.com/nexalware/nexalware-agentos/engine/driverkit`. It does the handshake, serving, health checks and error mapping, so a model driver is one type with `Complete` and `Stream` methods.
- **Commands:**
  - `nexalware agentos driver new <name> -kind model` creates a working driver project
  - `nexalware agentos driver test <command>` runs the driver conformance scenarios against it
- **Other languages:** Python and TypeScript driver kits follow, built into the SDKs. The driver protocol is public, so any language can also implement it directly.

`driverkit` is the engine's first public Go package. It is versioned with the driver protocol.

### 5. The engine as a Go library

Once sections 1 to 4 have settled the kernel's API, it becomes public:

```go
import "github.com/nexalware/nexalware-agentos/engine"

e, err := engine.New(engine.Options{
    Config:  "nexalware.toml",
    Modules: []engine.Module{engine.Models()},   // only what this program needs
})
err = e.Run(ctx)                                 // or e.Client() to call it in-process
```

- **Who it is for:** Go services (the future Nexalware rewrite among them) and edge devices that want exactly the modules they need, in one binary.
- **Same engine:** the standalone `nexalware-engine` program becomes a thin user of this library.
- **Stability:** from here on, breaking the library API needs a new major version, like the protocol.

### Phases

Each phase ends with every existing test passing and nothing changed for users unless stated.

| Phase | Builds | Done when |
|---|---|---|
| 1 ✅ | Kernel, Module, Env; models becomes a module; transport split out; module status | The engine behaves exactly as before, and `engine status` lists modules |
| 2 ✅ | `buf` lint and breaking check; conformance harness, first scenarios, Python runner | The Python SDK passes. A deliberately breaking proto change fails `make check`. |
| 3 ✅ | Driver protocol; driver host with manifest, clean environment and supervision; model drivers in routing | A test driver serves chat, falls back, crashes and is restarted, and its models are skipped meanwhile |
| 4 ✅ | `driverkit`, `driver new`, `driver test` | A generated driver passes `driver test` unchanged |
| 5 ✅ | Public `engine` package; `nexalware-engine` built on it | An example program embeds the engine and passes the conformance suite |

### As built in Phase 3

Phase 3 follows section 3, with these details settled while building it:
- **Sockets on every system.** Drivers listen on a Unix socket on Windows too, which Windows 10 and later support, instead of a named pipe. One transport keeps the driver kit simple.
- **Drivers never outlive the engine.** The engine holds the driver's standard input open. A driver exits when it closes, which also covers an engine that is killed.
- **Failed is final until the settings change.** A driver with another protocol version or kind is not restarted. Saving `nexalware.toml` tries it again.
- **Restart delays reset** after a driver has run for 60 seconds, so an old crash does not slow the next restart.
- **Models describe themselves.** `Describe` gives each model's tier, context window, image input and output limit. A model with no tier is listed by `ListModels` but used only when named. Entries in the catalog file win over what a driver says.
- **Status lists drivers.** `Status` gained a `drivers` field with each driver's state, version and restarts. The change only adds fields.

### As built in Phase 4

- **The kit's interface.** A model driver implements `Models` and `Complete`. `Stream`, `Transcribe`, `Synthesize` and `Ready` are optional interfaces it may add. Without `Stream`, a streamed request gets the whole reply as one piece.
- **Errors never leak.** Only the kit's own errors (`Rejected`, `AuthFailed`, `NotFound`, `RateLimited`, `Unavailable`) pass their message on. Any other error becomes an outage with a fixed message, because its text may hold a key or an address.
- **Unknown models are refused by the kit,** with `NOT_FOUND`, checked against the models the driver listed. So every driver lets the engine fall back correctly.
- **`driver test` starts the real program** through the driver host, in the same clean environment as the engine, then runs named checks. It also starts the driver a second time to check that it exits when its input closes. Chat and voice checks call the driver's models, so testing a driver for a paid API costs a little. This is said in the command's help.
- **Text in a stream's last message** is treated as one more piece, so a driver that sends its whole reply at the end still works.
- **Generated drivers** use `TierNone`, so a new driver never answers `nexalware/<tier>` requests until its author chooses a tier.

### As built in Phase 5

- **The package is the module root,** `github.com/nexalware/nexalware-agentos/engine`, as section 5 shows.
- **Modules are opaque.** `engine.Models()` returns a `Module` value. Programs choose built-in modules but cannot write their own yet, because the `Env` and `Registrar` types are still internal. Custom modules wait until agents and memory have tested the module API.
- **Two ways to serve.** By default the engine serves SDKs on its socket and the program in memory. `InProcess` serves only the program, with no socket.
- **`WaitReady`** waits until the engine serves and every driver's models have joined routing. Without it, a call made at start-up could find a driver's models still skipped.
- **Proof.** The conformance suite starts every engine through this package, so all SDK scenarios exercise it. `examples/embedded` runs it in-process.

## Consequences

- **New features** (agents, memory, workflows) each become a module. None of them touches `main`, the reloader or another module.
- **New providers and integrations** need no change to the engine, and work from every SDK.
- **Phase 1 is a refactor with no new behaviour.** It is safe only because the existing tests cover the engine well; they must all pass unchanged, except for import paths.
- **The protocol, driver protocol and `driverkit`** become promises to outside developers. Breaking any of them later costs a new major version, and the checks make that a deliberate decision.
- **Drivers add a supervised process each**, with a few MB of memory and one socket. On small devices, operators list only the drivers they need.
- **Trust is explicit.** Network and file sandboxing of drivers is not in v1, and the docs must say so wherever drivers are installed.
- **The Ollama supervisor and future driver supervision share one pattern:** hold models while their backend is unavailable, release them when ready, and log each change once. Phase 3 should reuse it rather than build a second one.
