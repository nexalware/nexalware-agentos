<p align="center">
  <a href="https://www.nexalware.com/agentos">
    <img src="docs/assets/agentos-banner.png" alt="Nexalware AgentOS: the open-source operating system for agents" width="100%">
  </a>
</p>

<h1 align="center">Nexalware AgentOS</h1>

<p align="center">
  <strong>The safe way to run AI agents.</strong><br>
  Agents ask permission before risky actions, run in a sandbox, and switch to another provider when one fails.
</p>

<p align="center">
  <a href="https://github.com/nexalware/nexalware-agentos/actions/workflows/ci.yml"><img src="https://github.com/nexalware/nexalware-agentos/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://pypi.org/project/nexalware-agentos/"><img src="https://img.shields.io/pypi/v/nexalware-agentos?label=pypi&color=7dc3f0" alt="PyPI"></a>
  <a href="https://pypi.org/project/nexalware-agentos/"><img src="https://img.shields.io/badge/python-3.11%2B-7dc3f0" alt="Python 3.11 or newer"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache%202.0-93c9bc" alt="License: Apache 2.0"></a>
  <img src="https://img.shields.io/badge/platforms-macOS%20%C2%B7%20Linux%20%C2%B7%20Windows-878c99" alt="Runs on macOS, Linux and Windows">
  <a href="https://scorecard.dev/viewer/?uri=github.com/nexalware/nexalware-agentos"><img src="https://api.scorecard.dev/projects/github.com/nexalware/nexalware-agentos/badge" alt="OpenSSF Scorecard"></a>
</p>

<p align="center">
  <a href="https://docs.nexalware.com/docs/agentos/python/getting-started">Getting started</a> ·
  <a href="https://github.com/nexalware/agentos-connect">See it in action</a> ·
  <a href="https://docs.nexalware.com/docs/agentos/python/use-cases">Use cases</a> ·
  <a href="https://docs.nexalware.com/docs/agentos">Documentation</a> ·
  <a href="SECURITY.md#security-model">Security model</a> ·
  <a href="#roadmap">Roadmap</a> ·
  <a href="CONTRIBUTING.md">Contributing</a>
</p>

AgentOS is an open-source operating system for AI agents. It helps you build and run agents securely, with human approval for risky actions, sandboxed execution, and automatic fallback when one AI provider fails.

Run it on your laptop, server, or board. Build agents that can reason, use tools, remember conversations, and interact with your computer and external tools via MCP.

Supports OpenAI, Anthropic, Groq, OpenAI-compatible APIs, and local models through Ollama. Your API keys, prompts, and data stay under your control and never pass through Nexalware.

**See it in action:** [AgentOS Connect](https://github.com/nexalware/agentos-connect) is a chat app built with AgentOS. Clone it, run it, connect your own tools, it ask for your approval before any actions happen, and interact with your agent using text or voice.

## Quick start

```bash
pip install nexalware-agentos     # the engine comes inside the package
nexalware agentos init            # set up this folder and start the engine
```

Put one provider's key in `.env` (for example `GROQ_API_KEY=your-key`), then:

```python
from nexalware_agentos import Agent, toolbox

agent = Agent(tools=[toolbox.computer], title="My agent")
agent.run()   # a conversation in the terminal, like a coding assistant
```

That's a working agent that can use your terminal and files, in a sandbox, asking you before anything risky. [Getting started](https://docs.nexalware.com/docs/agentos/python/getting-started) goes step by step, and [29 use cases](https://docs.nexalware.com/docs/agentos/python/use-cases) give complete code for web apps, bots, voice, scheduled jobs and more.

> [!NOTE]
> **Early preview (0.x).** The Python SDK is ready today; TypeScript is in progress and Go comes next. Names and settings may still change between previews, and the [CHANGELOG](CHANGELOG.md) lists every change.

## What you get

| Area | What you get |
|---|---|
| **Models** | One API for OpenAI, Anthropic, Groq, Ollama and any OpenAI-compatible server; quality levels; automatic fallback; streaming |
| **Voice and images** | Speech to text, text to speech with your own fallback voices, and models that look at pictures or the screen |
| **Agents** | Your functions as tools, limits on steps, time and cost, memory per conversation, teams and crew agents |
| **Plans** | A request with several tasks becomes a plan: tasks run at the same time where they can, and it pauses to ask when one fails or you say no |
| **Built-in tools** | `toolbox.computer`: terminal, files, screen, clipboard, web search and reading, mouse and keyboard |
| **Approvals and action log** | Tools that ask a person first, amount limits, and a log of every sensitive call and how it ended |
| **Sandbox** | Commands change only approved folders and stay off the internet until allowed: macOS's own sandbox, bubblewrap on Linux |
| **MCP servers** | Any MCP server in one line, with signing in to accounts and every tool asking first by default. Agents find the right tool among hundreds |
| **Drivers** | Add models and tools written in any language |
| **Runs anywhere** | One small program with no Docker, database or server to set up: macOS, Linux and Windows, down to a Raspberry Pi |

## Safety

The model only proposes tool calls; the engine decides what runs. Risky actions ask a person first, in plain words built from the exact call. After an agent reads the web, internet access allowed before asks again, so a page with hidden instructions can't quietly send your files out. Keys stay in `.env`, there is no telemetry, and nothing is downloaded unless you ask. The [security model](SECURITY.md#security-model) explains what a prompt injection can and cannot do.

## Examples

| Example | What it shows |
|---|---|
| [AgentOS Connect](https://github.com/nexalware/agentos-connect) | A full chat app to clone and try: people connect their own tools (GitHub, Notion, Vercel and 26 more), approve every change, plan bigger tasks, add files and pictures, and talk by voice |
| [Alisa, a voice assistant](examples/voice-assistant) | Talk or type to her, show her pictures or your screen, and she answers out loud, in about 300 lines of Python |
| [Alisa, the agent](examples/voice-assistant-agent) | The same Alisa as an agent that searches the web, looks at your screen, sets reminders and remembers you |
| [Voice GitHub and Slack agent](examples/voice-github-slack-agent) | Wakes when you say "agent", pushes your code to GitHub and tells your Slack community, with approval by voice |

## Roadmap

| | Status |
|---|---|
| Python SDK | Ready |
| TypeScript SDK | In progress |
| Go SDK | Planned. The engine can already run inside a Go program |
| Sandbox on Windows | Planned. Until then, every command asks first on Windows |
| Runs that resume after the engine restarts ([ADR 0006](docs/adr/0006-workflows.md)) | Planned. Today a run stops if the engine stops; the action log keeps what was done |
| Tracing export (OpenTelemetry) | Planned. Today: the action log, usage records and `engine logs` |
| Automatic tests for agent behaviour (evals) | Planned |
| Agents on other machines, agent-to-agent ([ADR 0007](docs/adr/0007-agent-to-agent.md)) | Planned |

## Documentation

All the documentation is at [docs.nexalware.com](https://docs.nexalware.com/docs/agentos): getting started, use cases, guides, [configuration](https://docs.nexalware.com/docs/agentos/configuration), the [command line](https://docs.nexalware.com/docs/agentos/command-line), [how it works](https://docs.nexalware.com/docs/agentos/architecture) and [troubleshooting](https://docs.nexalware.com/docs/agentos/troubleshooting). The [Python SDK README](sdks/python) lists every Python API, and the [engine README](engine) covers the engine.

## Run the tests

CI runs every test on Linux, macOS and Windows for each change.

```bash
make -C engine check          # the engine: protocol checks, vet, every test with the race detector
make -C sdks/python check     # the Python SDK: ruff, mypy, the tests and the conformance suite
```

[CONTRIBUTING.md](CONTRIBUTING.md) explains the rest.

## Contributing

Contributions are welcome: bug reports, fixes, documentation, examples and new SDKs. Read [CONTRIBUTING.md](CONTRIBUTING.md) and follow the [Code of Conduct](CODE_OF_CONDUCT.md). Questions and ideas go in [GitHub issues](https://github.com/nexalware/nexalware-agentos/issues); see [SUPPORT.md](SUPPORT.md).

Please report security problems privately, never in a public issue: see [SECURITY.md](SECURITY.md).

## License

Licensed under the [Apache License 2.0](LICENSE). Copyright 2026 Nexalware.
