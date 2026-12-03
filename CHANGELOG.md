# Changelog

All notable changes to this project are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Security
- The engine and the Python wheels are built with Go 1.27.4, which fixes known flaws in the standard library's HTTP, HTTP/2 and certificate code that Go 1.27.1 had (GO-2026-6859, GO-2026-6809, GO-2026-6617 and others). `nexalware agentos driver new` writes drivers that need Go 1.27.4 too.

### Added
- Engine kernel with hot-reloaded settings from `.env` and `nexalware.toml`.
- Models module: OpenAI, Anthropic, Groq, Ollama and any OpenAI-compatible endpoint, quality tiers, automatic fallback, circuit breakers, rate-limit pauses, streaming and images.
- Voice: speech to text and text to speech, with fallback that keeps the same voice.
- `nexalware` command-line tool: `init`, `engine`, `chat`, `models`, `transcribe`, `speak`, `ollama` and `conformance`.
- Python SDK `nexalware-agentos` 0.1.0a1.
- SDK conformance suite that runs offline against fake providers.
- Model drivers: separate programs declared in `[drivers.<name>]` that add models to routing. The engine starts each in a clean environment with only its listed secrets, checks its health, restarts it after a crash, and skips its models while it is down. The driver protocol is `nexalware.agentos.driver.v1`.
- `Status` reports each driver's state, version and restarts; `nexalware agentos engine status` shows them.
- Go driver kit `driverkit`: a model driver is one type with `Models` and `Complete`; the kit does the handshake, health, serving, shutdown and error mapping.
- `nexalware agentos driver new` creates a working driver project; `nexalware agentos driver test` starts a driver as the engine would and checks it against the driver protocol.
- Public Go package `github.com/nexalware/agentos/engine`: embed the engine with `engine.New`, `Run`, `WaitReady` and an in-process `Client`. `nexalware-engine` and the conformance suite now use it.
- Driver models without a tier are listed by `ListModels`.
- Voice fallback across providers: `SpeakRequest.voices` lists voices in order of preference, and each model uses the first it offers. The catalog adds OpenAI's `gpt-4o-mini-tts`, `tts-1` and `whisper-1`.
- Rate-limit errors carry a `RetryInfo` detail and say how long to wait, also when every model was skipped while paused.
- `SpeakRequest.choices`: voices in order of preference, each optionally pinned to one model. Preferences are tried in the caller's order.
- `nexalware agentos voices` lists every voice; `speak -voice a,b` takes several.
- Named voices in `[models.voices.<name>]` of `nexalware.toml`, used by name from code and listed by `ListModels.named_voices`.
- A conversation (`labels.thread`) that had to switch voice keeps the new voice until it has been idle for an hour; the engine logs each switch.
- `RunAgent` protocol for agents: tools, approvals, helpers, progress and results.
- Tool calling in every provider adapter (OpenAI, Groq, Ollama and OpenAI-compatible servers, Anthropic), streamed or not, with live tests (`make live`).
- Agents module: `RunAgent` runs a model that calls tools in a loop, with argument checks against each tool's JSON Schema, parallel tool calls, step, time, cost and per-tool limits, fallback to another model mid-run, and runs that never slow each other down (`[agents] max_runs`).
- Messages during a run: `AddMessage` joins a new user message before the agent's next step, or at once with `interrupt`.
- Python SDK agents: `Agent` with `run`, `stream`, `arun` and `astream`; plain functions as tools with their schema read from type hints and docstrings; parallel tools; `send` to add a message while the agent works; `cancel`; `events=True` for every step.
- `nexalware/agent` alias, the default model of agents: models proven at leading helpers first, then any that call tools. When an agent's model cannot lead helpers, the run's first event carries plain-words advice, shown to the developer once as an `AgentAdvice` warning; `helpers=0` hides it.
- Memory module: agents with `memory` keep each thread's history in the owner's store (`[memory]`: SQLite by default, Postgres, or none), trimmed by whole turns to fit the model, at most `max_messages_per_thread` per thread, images left out. `ForgetThread` deletes a thread. Python: `Agent(memory=True)`, `thread=` on runs, `agent.forget(thread)`.
- Sensitive actions: tools with effects or approval are written to a permanent action log (`[actions]`: SQLite by default, or Postgres) before they run, and every step after. Approvals are locked to the exact arguments and used once; the engine enforces `max_amount` and `max_total`, flags repeats, runs sensitive calls one at a time, and records results that never arrive as `unknown`. `ListActions`, `GetAction` and `ResolveAction` review and settle them.
- Agents as tools: a tool can be another agent (`ToolSpec.agent`), run by the engine in the same stream with a fresh context, its parent's time and cost budget, its parent's approver, and at most 3 levels of nesting. `ToolCallRequested.agent` and `ApprovalRequired.agent` name the agent that asked. Python: `agent.as_tool(description)` and `AgentTool`; the warning about a missing approver now appears at the first run and covers the whole team.
- Helpers: an agent whose model passed the live tests for leading helpers splits big tasks among helpers that run at the same time, with the built-in tools `start_helper`, `next_result`, `list_helpers` and `cancel_helper`. Helpers start fresh, get only the agent's tools and its model or a cheaper tier, share its time, budget, approver and `max_total`, never start helpers of their own, and are stopped when the agent ends. Progress events name each helper's part; `RunCompleted.helpers` summarises them. `[agents] helpers` caps or turns them off for every agent. Tool names `start_helper`, `next_result`, `list_helpers` and `cancel_helper` are reserved.
- Catalog: Claude Opus 5.5, Fable 5.2, Sonnet 5.5, Haiku 5.5 and gpt-oss-120b passed the live tests for leading helpers (`features = ["tools", "helpers"]`).
- Python SDK helpers: `AgentReply.helpers` with `HelperSummary`, and `task` and `run_id` on progress events.
- `nexalware agentos models check`: asks every configured provider, and Ollama, which chat models it offers now; shows the model each quality level uses; then, one question at a time with the arrow keys, adds new models after a short practice task that checks they use tools, and stops using models a provider removed. Choices are appended to `nexalware.toml` and never change what is already there; without a terminal it only reports, and `--yes` takes the defaults. `init` points to it.
- `nexalware agentos init` is a guided screen in the same style: the Nexalware AgentOS banner on the first run, one line per step in plain words (what was created, kept or protected, and the engine starting with the providers it found), what you can build, and numbered next steps with a first program in your project's language. Plain text without a terminal or with `NO_COLOR`.
- When a provider says it no longer offers a model, the engine skips that model for 15 minutes instead of calling it on every request, falls back to the next model, and logs one warning that says to run `nexalware agentos models check`. The caller's error says the same. Other models of the provider are unaffected, a model downloaded through Ollama is tried again at once, and the list of skipped models has a fixed size.
- One log line per agent run, for the owner: outcome (with a stable reason code when it failed), steps, tool calls per tool, model, duration, tokens and cost. Agents used as tools and helpers log their own line, and the main run's line holds the whole tree of runs under it with each one's model, outcome, time and cost. Message content and tool arguments are never logged.
- `nexalware agentos run "task"`: try an agent from the terminal. It shows the model, each helper as it starts and finishes, the answer, and the time, steps, tool calls, helpers and cost; Ctrl-C stops the run.
- `nexalware.toml` takes `[[models.chat]]` entries, which join the built-in catalog (replacing a built-in entry of the same model), and `[[models.unavailable]]` entries, which are never used. Ollama models report their tools, images and context size.
- A shared look for the command line: a NEXALWARE AGENTOS banner in the brand colours, steps along a guide line, spinners, and questions answered with the arrow keys; plain text without a terminal or with `NO_COLOR`.
- `nexalware agentos actions list|show|resolve` to review sensitive tool calls and record what really happened.
- Python SDK approvals: `tool(approval=True, effects=[...], amount=..., max_amount=..., max_total=...)`, usable as `@tool(...)`; `Agent(approver=..., approval_timeout=...)` with `ApprovalRequest` and `Approval`; an `approval` event; `ToolContext.action_id`. A tool call runs at most once, and a sensitive tool's result that arrives after the run's connection closed is recorded in the action log. `nexalware_agentos.actions` lists, gets and resolves actions.
- Catalog `features` (`tools`, proven by live tests) and `price` per model, including Anthropic's cache prices and Haiku's long-prompt prices.
- Python SDK 0.2.0a1: agents (`Agent`, tools from functions, memory, approvals, agents as tools, helpers), plus `audio.list_voices()`, `audio.named_voices()`, `audio.preview()`, `Voice`, `Speech.play()`, and an automatic restart of an engine left running from an older release.
- Python SDK 0.1.0a3: `audio.speak(voice=[...])` and `NexalwareError.retry_after`.
- Python SDK 0.1.0a2: images in messages (`Message(..., images=[...])`, any number), usage `Labels` on chat, stream, transcribe and speak, `served_model` on replies and streams, and `status()` for the engine's providers, modules and drivers.
