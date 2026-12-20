# Nexalware AgentOS engine

**Language:** Go 1.27, no C dependencies
**Status:** 0.2 preview: models (chat, streaming, tiers, fallback, circuit breakers, images, voice), agents (tools, crew agents, teams, limits), memory, the action log and approvals, the built-in toolbox, and MCP servers with sign-in, over the AgentOS protocol

The engine is the kernel of Nexalware AgentOS: one program that holds all of its logic and runs on the developer's own machine, server or edge device. SDKs in Python, TypeScript and Go are thin clients of it ([ADR 0003](../docs/adr/0003-go-engine-and-thin-sdks.md)). This version contains the models, agents, memory, actions and tools modules; workflows and agent-to-agent (A2A) follow.

**Website:** [nexalware.com/agentos](https://www.nexalware.com/agentos) · **Documentation:** [docs.nexalware.com](https://docs.nexalware.com/docs/agentos)

## Quick start

In the developer's project directory, after installing an SDK (which ships `nexalware` and `nexalware-engine`):

```bash
nexalware agentos init                  # creates .env and nexalware.toml, protects .env in .gitignore, starts the engine
# fill in at least one provider in .env; the others can stay empty
nexalware agentos chat "Hello"          # the engine picks up .env on the next request
nexalware agentos chat -model anthropic/claude-haiku-5-5 -stream "Count to 5"
nexalware agentos speak -voice troy -o hello.wav "Hello from Nexalware AgentOS"
nexalware agentos transcribe hello.wav
```

`nexalware agentos init` never overwrites values already in `.env`: it only appends settings that are missing. It writes `.env` readable by its owner only. It also creates `nexalware.toml` if there is none, listing every engine setting with its default, all commented out, so the engine behaves the same until you change a line.

**Changes apply without a restart.** Before every request the engine checks whether `.env`, `nexalware.toml` or the catalog file changed, and if so reloads providers, keys, fallbacks and the catalog first; circuit breakers start fresh. A file that fails to load (for example half-typed) is logged once and the last working configuration stays in force. Variables set in the engine's own environment always win over `.env`. Only `engine.listen` and the engine token need `nexalware agentos engine restart`.

| Command | Purpose |
|---|---|
| `nexalware agentos engine start [-listen tcp:127.0.0.1:7233]` | Start in the background; waits until the engine answers |
| `nexalware agentos engine status` | Version, pid, address, uptime, configured providers |
| `nexalware agentos engine restart` | Restart after a crash, or to apply `engine.listen` or the engine token |
| `nexalware agentos engine stop` | Stop gracefully, forcing after 10 s |
| `nexalware agentos engine logs [-n 100] [-f]` | Show or follow `.nexalware/engine.log` |
| `nexalware agentos models` | Catalog models (chat, speech-to-text, text-to-speech) and which are usable |
| `nexalware agentos models check [--yes] [--no-test]` | Ask each provider which models it offers now, then, one question at a time, add new ones (after a short practice task that checks they use tools) and stop using removed ones; the choices are appended to `nexalware.toml` as `[[models.chat]]` and `[[models.unavailable]]`, which join the built-in catalog. Without a terminal it only reports; `--yes` takes the defaults |
| `nexalware agentos run [-model m] [-instructions text] [-thread id] [-max-cost usd] [-timeout 2m] [-crew-agents n] "task"` | Try an agent from the terminal: it shows the model, each crew agent as it starts and finishes, the answer, and the time, steps, tool calls, crew agents and cost. The agent has no tools of its own; it can lead crew agents. `-thread` keeps the conversation in memory so the next run can continue it |
| `nexalware agentos actions list [-status unknown] [-agent a] [-user u] [-thread t] [-run id]` | Sensitive tool calls from the action log, `unknown` ones first |
| `nexalware agentos actions show <id>` | Everything recorded about one action, and what to check if its outcome is open |
| `nexalware agentos actions resolve <id> -done\|-failed -note "..." [-by name]` | Record what really happened to a `running` or `unknown` action, once |
| `nexalware agentos ollama status` | Is Ollama running, and which catalog Ollama models are installed |
| `nexalware agentos ollama install [-yes]` | Install Ollama with its official installer, after you confirm |
| `nexalware agentos ollama pull [model ...]` | Download models with progress; without names, the catalog's missing ones |
| `nexalware agentos transcribe [-model m] [-language en] <file>` | Print the text of a `.wav`, `.mp3`, `.ogg`, `.opus`, `.webm`, `.flac` or `.m4a` file |
| `nexalware agentos speak [-voice v[,v2...]] [-format wav] [-o file] "text"` | Write the spoken text to an audio file; several voices are tried in order |
| `nexalware agentos voices` | List every voice of every speech model, whether it can be used now, and the voices named in `nexalware.toml` |

The engine's files live in `.nexalware/`: `engine.sock`, `engine.pid`, `engine.addr`, `engine.log`. `stop` signals a process only after it has answered as the engine, so a stale pid file can never stop an unrelated program.

**On a server** the same commands work. To also survive reboots and crashes, run `nexalware-engine` under the system's supervisor instead, e.g. a systemd unit with `ExecStart=/usr/local/bin/nexalware-engine -listen unix:/run/nexalware/engine.sock` and `Restart=on-failure`, or as a container with a restart policy. Keys then come from the supervisor's environment or secret files (`<NAME>_FILE`).

Building from source: `make build` puts both programs in `bin/`.

`make check` runs gofmt, go vet and the tests with the race detector. `make proto` regenerates `gen/` from `../proto`.

## Configuration

There are two settings files:

| | `.env` | `nexalware.toml` |
|---|---|---|
| Holds | Secrets and per-machine values: API keys, `OLLAMA_BASE_URL`, the engine token | How the engine behaves: timeouts, fallbacks, catalog, extra providers, listen address |
| In git | Never; `nexalware agentos init` adds it to `.gitignore` | Yes, so the whole team shares it |
| Needed | Yes, for at least one provider | No; every setting has a default |

`nexalware agentos init` creates `nexalware.toml` with every setting commented out at its default, the settings people change most first. Settings renamed to plainer words in 0.2.0a2 still work under their old names (`stream_max_seconds`, `circuit_failure_threshold`, `circuit_open_seconds`, `ollama_auto_pull`, `max_runs`, `url_env`); the engine log names the new one. With no `nexalware.toml`, or one with nothing changed, the engine enables every built-in provider whose key is in the environment. A `nexalware.toml` (see `-config`) sets everything explicitly:

```toml
[engine]
listen = "unix:.nexalware/engine.sock"        # or "tcp:127.0.0.1:7233"; other hosts need NEXALWARE_ENGINE_TOKEN

[models]
timeout_seconds = 60                     # whole request, shared by every fallback
attempt_timeout_seconds = 30             # each attempt but the last
longest_reply_seconds = 600              # a streamed reply after its first words
skip_provider_after_failures = 5         # failures in a row before a provider is skipped
skip_provider_for_seconds = 30           # and for how long
fallback_models = []                     # empty: the catalog chooses
catalog = ""                             # empty: the built-in catalog
download_missing_ollama_models = false   # true: the engine downloads missing catalog Ollama models itself
most_per_million_output_tokens = 25      # US dollars; dearer models are used only when your code names them

[models.providers.groq]                  # built-in kinds: openai, groq, anthropic, ollama
api_key_env = "GROQ_API_KEY"

[models.providers.acme-vllm]             # any OpenAI-compatible endpoint
kind = "openai_compatible"
base_url = "https://llm.acme.internal/v1"
api_key_env = "ACME_VLLM_KEY"

[agents]
keep_most_used_tools_ready = true        # keep each service's most-used tools ready, so agents search less
```

Keys are read only from the environment, or from the file named by `<NAME>_FILE`, never from `nexalware.toml`. A key is never sent over plain HTTP except to this machine.

The `[tools]` section is the owner's last word over every tool agents use, built-in or the developer's own ([ADR 0008](../docs/adr/0008-built-in-tools-and-permissions.md)):

```toml
[tools.permissions]
ask_first = ["screen", "clipboard", "money", "messages"]   # tools touching these ask the approver first (the default)
never = []                                                # tools touching these are refused before a run, e.g. ["mcp"]
agents_can_only_use = ["~/projects"]                      # agents never read or change files outside these, even with a yes

[tools.mcp]
allowed = true                                            # false turns MCP servers off on this machine
sign_in_return_address = ""                               # where the browser comes back after signing in; empty: http://127.0.0.1:47619/nexalware/signed-in, or the next free port up to 47628
```

What a tool touches is one of `files`, `network`, `screen`, `clipboard`, `commands`, `money`, `messages` and `mcp`. Sign-ins to MCP servers are kept encrypted in `.nexalware/sign-ins` with `NEXALWARE_SECRETS_KEY` from `.env`, which `init` creates ([ADR 0010](../docs/adr/0010-mcp-servers.md)).

## Drivers

A driver is a separate program, in any language, that the engine starts, talks to over gRPC on a private Unix socket, and restarts if it crashes. There are two kinds:
- a **model driver** adds models the engine has no built-in provider for, such as a company's own model server;
- a **tool driver** gives agents tools, written once and used from every SDK.

Drivers are declared in `nexalware.toml`:

```toml
[drivers.acme-llm]
kind = "model"                           # model or tool
command = ["./drivers/acme-llm"]         # relative to nexalware.toml; you install it, the engine never downloads drivers
secrets = ["ACME_API_KEY"]               # the only variables from the environment or .env it receives

[drivers.weather]
kind = "tool"
command = ["./drivers/weather"]
secrets = ["WEATHER_API_KEY"]
```

- **Tools:** an agent names a tool driver (in Python, `Agent(tools=[Driver("weather")])`), and the engine lists its tools at the start of each run. The model sees them as `<driver>__<tool>`, e.g. `weather__forecast`. Each tool says what it touches (files, network, screen, clipboard, commands, money or messages) and whether it changes something, so the owner's `[tools.permissions]` rules apply, calls that change something are written to the action log, and a tool can ask first. The agent can choose tools with `use_only_these_tools` and `never_use_these_tools`, and make more ask with `ask_before_using`. A run waits up to 20 seconds for a driver that is still starting.
- **Models:** a model driver lists its models when it starts. They are called `<driver>/<model>`, e.g. `acme-llm/large`, and join routing like any provider: tier aliases, fallback, circuit breakers, rate-limit pauses and usage records all work. A model the catalog file already lists keeps the catalog's entry.
- **Clean environment:** the driver receives only its listed `secrets` and `NEXALWARE_DRIVER_SOCKET`, the socket it must listen on. It never receives the engine token or other keys. The socket's directory is readable only by you.
- **Supervision:** the engine checks the driver every 5 seconds. If it exits or misses 3 checks, its models are skipped (and its tools fail with a plain message) and it is restarted after 1, 2, 4… up to 60 seconds. Each change is logged once. A driver that speaks another protocol version or reports another kind is stopped, not restarted; save `nexalware.toml` to try again.
- **Trust:** a driver runs with your permissions, like any program you install. The engine limits its secrets but not its network or file access. Install only drivers you trust.
- **Status:** `nexalware agentos engine status` shows each driver's state, version and restarts.

The protocol is in [`proto/nexalware/agentos/driver/v1/driver.proto`](../proto/nexalware/agentos/driver/v1/driver.proto). A driver:
- listens on the Unix socket named by `NEXALWARE_DRIVER_SOCKET`
- exits when its standard input closes, so it never outlives the engine
- a model driver reports errors with gRPC codes: `INVALID_ARGUMENT` for a refused request, `UNAUTHENTICATED` for a bad key, `NOT_FOUND` for an unknown model, `RESOURCE_EXHAUSTED` for a rate limit (optionally with a `retry-after` trailer in seconds), `UNIMPLEMENTED` for an optional call it does not offer, and `UNAVAILABLE` or `DEADLINE_EXCEEDED` for an outage
- sends streamed text as pieces, then the finished reply last; text in the finished reply counts as one more piece
- a tool driver answers `ListTools` and `CallTool`; a call that did not work is a result with `failed = true` and a reason the model can act on, and a tool it does not list is `NOT_FOUND`

### Writing a driver

The Go driver kit, `github.com/nexalware/nexalware-agentos/engine/driverkit`, does the handshake, health checks, serving, shutdown and error mapping. A model driver is one type with `Models` and `Complete`, plus `Stream`, `Transcribe` or `Synthesize` if it offers them:

```bash
nexalware agentos driver new acme-llm -kind model     # a working project that serves an echo model
cd acme-llm && go mod tidy && go build -o acme-llm .     # on Windows: -o acme-llm.exe
nexalware agentos driver test -- ./acme-llm           # start it as the engine would and check it
```

A tool driver is one type with `Tools` and `Call`:

```bash
nexalware agentos driver new weather -kind tool       # a working project with one tool
cd weather && go mod tidy && go build -o weather .        # on Windows: -o weather.exe
nexalware agentos driver test -kind tool -- ./weather
```

```go
func (driver) Tools(context.Context) ([]driverkit.Tool, error) {
	return []driverkit.Tool{{Name: "forecast", Description: "Today's weather in a city.",
		Parameters: `{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`,
		Touches: driverkit.TouchesNetwork}}, nil
}

func (driver) Call(ctx context.Context, call driverkit.Call) (string, error) {
	return "31°C and sunny", nil
}
```

`call.Arguments` are already checked against `Parameters`; `call.User` is the user the agent works for, and `call.CallID` is the same for every try of one call.

For a model driver, `driver test` checks the handshake, health, the model list, chat, streaming, an unknown model, a cancelled stream, voice and shutdown. For a tool driver it checks the tool list, an unknown tool, and one call of a tool that changes and touches nothing, so it never sends messages or spends money. Give it the driver's secrets with `-secret NAME`. Chat and voice checks make a few small calls to the driver's models, so a driver for a paid API costs a little to test. Drivers in other languages pass the same checks by implementing the protocol directly.

The kit passes on only the messages of its own errors (`driverkit.Rejected`, `RateLimited` and so on, and `driverkit.Failed` for tools), because callers and models see them. Any other error is reported as an outage without its text, since it may contain a key or an address.

## Behaviour

How the models module behaves:

- **Tiers and catalog:** `nexalware/frontier`, `nexalware/standard`, `nexalware/small`, and `nexalware/agent` for agents (models that lead crew agents well, then any that call tools); the built-in catalog is `internal/modules/models/catalog.toml`. Each chat model lists its `features`, set only after live tests (`tools`: it calls tools reliably; `crew_agents`: it also leads crew agents well), and its `price` in USD per million tokens, from the provider's pricing page. `make live` runs the live tests with the keys in your environment; it costs a little.
- **Fallback:** same tier only unless `allow_downgrade`; skips models that cannot take the request (images, image size, stop sequences, output length, context).
- **Limits:** one deadline per request, a cap per attempt, circuit breakers per provider, rate-limit pauses per model with Retry-After.
- **Streaming:** fallback only before the first text; afterwards a failure ends the stream. Cancelling the call closes the provider connection.
- **Agents:** `RunAgent` runs a model that calls tools in a loop until it can answer. The SDK sends the agent and the user's message; the engine streams the agent's words, asks the SDK to run each tool call (after checking its arguments against the tool's JSON Schema, so bad calls never reach your code), and ends with the answer, steps, tokens and cost. Limits are enforced by the engine: `max_steps` (default 8, at most 1000; the last step asks for an answer with what it has), `timeout_seconds` (default 120), `max_cost_usd`, and 30 seconds per tool call. Every step can fall back to another tool-capable model with the full history. Runs share nothing but the models service: each has its own goroutines, a client that is slow or stops reading holds up only its own run, and at most `[agents] most_agents_at_once` (default 256) run at once; more are refused as busy rather than slowed down.
- **Crew agents:** an agent whose model leads crew agents well gets four built-in tools (`start_crew_agent`, `next_result`, `list_crew_agents`, `cancel_crew_agent`) and splits big tasks among crew agents that run at the same time. Each crew agent starts fresh with only its part, a subset of the agent's tools and the agent's model or a cheaper tier, and shares the run's time, budget, approver and action limits. At most `crew_agents` work at once (the agent's setting, capped by `[agents] crew_agents` in `nexalware.toml`; `0` turns crew agents off for every agent), and none is left running when the agent ends. `RunCompleted.crew_agents` gives each one's task, outcome, time and cost.
- **Memory:** agents with memory keep each conversation (thread) in the store the owner picks in `[memory]`: a private SQLite file by default, Postgres, or none. `ForgetThread` deletes a conversation.
- **Voice:** `Transcribe` (speech to text, at most 25 MiB; the bytes must match the declared type) and `Speak` (text to speech, 1 to 4000 characters). `nexalware/transcribe` and `nexalware/speech` pick the best usable catalog model. `voices` lists voices in order of preference, e.g. Groq's `diana` then OpenAI's `nova`; each model uses the first it offers, and a model with none of them is skipped, so the reply never changes to a voice the caller did not choose. Voices named in `[models.voices.<name>]` can be used by name. With `labels.thread` set, a conversation that had to switch voice keeps the new one until it has been idle for an hour. OpenAI, Groq and OpenAI-compatible providers offer audio; Anthropic and Ollama do not.
- **Ollama models:** nothing is downloaded unless you ask, because servers and boards may not have the space. Install Ollama with `nexalware agentos ollama install` and download models with `nexalware agentos ollama pull`. The engine checks every minute (every 10 seconds while a model is missing) which catalog Ollama models are installed. Missing ones are skipped, so requests fall back at once, and a model is used within seconds of being downloaded. While Ollama is down, all its models are skipped and it is checked again after 5, 15, 30, then every 60 seconds. Each change is logged once. A server that should download models by itself can set `download_missing_ollama_models = true`.
- **Waiting:** a rate-limit error carries a `RetryInfo` detail and ends with "try again in 40s", including when every model was skipped because it is paused.
- **Usage:** one JSON log line per provider attempt (`"msg":"usage"`), failed and cancelled ones included, never with message content, text or audio. `operation` is `chat`, `transcription` (with `audio_seconds`) or `speech` (with `voice` and `input_characters`).
- **Errors:** gRPC statuses carrying `google.rpc.ErrorInfo` with the error code (e.g. `upstream_rate_limited`) and domain `nexalware.com`.

## Embedding the engine in Go

A Go program can run the engine inside itself instead of starting `nexalware-engine`:

```go
e, err := engine.New(engine.Options{InProcess: true, Modules: []engine.Module{engine.Models()}})
go e.Run(ctx)
e.WaitReady(ctx)
res, err := e.Client().Chat(ctx, req)
```

- `engine.New` reads the same `nexalware.toml` and `.env`. Every option has a default.
- `InProcess: true` opens no socket, so only this program can call it. Without it, the engine also serves SDKs on its usual socket.
- `Client()` calls the engine in memory, sending the engine token when one is set.
- `WaitReady` waits until the engine is serving and every driver's models have joined routing.

`examples/embedded` is a complete program. `nexalware-engine` itself is built on this package, and the SDK conformance suite runs against it.

## SDK conformance

Every SDK must behave the same way, so one suite checks them all. It starts a real engine wired to fake providers for each scenario, so it is offline and free:

```bash
nexalware agentos conformance -- python tests/conformance_runner.py
nexalware agentos conformance -run stream -v -- node runner.js
```

An SDK provides a small *runner* program that turns the suite's JSON requests into SDK calls. [conformance/README.md](conformance/README.md) describes the runner protocol and the scenarios. The Python SDK runs it in `make check`. The engine's own tests run the suite with a Go reference runner, and with versions of it that make known SDK mistakes, to prove the suite catches them.

## Layout

The engine is a small kernel running modules ([ADR 0005](../docs/adr/0005-kernel-and-extensibility.md)). A module implements `kernel.Module`, owns one section of `nexalware.toml` and claims the protocol methods it serves. `nexalware agentos engine status` shows each module's health.

| Path | Role |
|---|---|
| `engine.go` | The public `engine` package: embed the engine in a Go program |
| `cmd/nexalware-engine` | The engine program: flags, then `engine.New` and `Run` |
| `examples/embedded` | A program that embeds the engine and asks it one question |
| `cmd/nexalware` | Command-line client: `init`, `engine`, `chat`, `run`, `transcribe`, `speak`, `voices`, `models`, `models check`, `actions`, `approvals`, `mcp`, `searxng`, `ollama`, `conformance`, `driver` |
| `internal/kernel` | Starts drivers, then modules in order, and stops them in reverse; settings, the `[drivers]` manifest and hot reload; assembles the protocol from module methods; `Hello` and `Status` |
| `internal/modules/models` | The models module: providers, model drivers, catalog, images and audio, health, router, runner, Ollama supervisor, its `[models]` settings and protocol methods |
| `internal/modules/agents` | The agents module: the tool loop, crew agents, teams, limits, approvals during a run |
| `internal/modules/memory` | Conversations kept per thread in SQLite, Postgres or nowhere, and its `[memory]` settings |
| `internal/modules/actions` | The action log of sensitive tool calls and their outcomes |
| `internal/modules/tools` | The toolbox: built-in tools (terminal, files, screen, clipboard, web, mouse and keyboard), sandboxes, MCP servers, sign-ins, and the owner's `[tools]` rules |
| `internal/mcp` | The MCP client: programs on this computer (stdio) and servers on the internet (Streamable HTTP) |
| `internal/oauth` | Signing in to MCP servers: discovery, registration, PKCE, tokens; a fake sign-in service in `oauthtest/` |
| `internal/driverhost` | Starts drivers in a clean environment, handshakes, health checks and restarts; a test driver in `testdriver/` |
| `driverkit` | The public Go driver kit, versioned with the driver protocol |
| `internal/drivercheck` | The checks behind `nexalware agentos driver test` |
| `internal/drivertemplate` | The project `nexalware agentos driver new` creates |
| `conformance` | The SDK conformance scenarios and the runner protocol ([README](conformance/README.md)) |
| `internal/conformance` | The harness: fake providers, an engine per scenario, the runner connection, matching; a Go reference runner in its tests |
| `internal/transport` | Listening socket, engine token, the Nexalware error format |
| `gen/` | Generated protocol code (committed) |
