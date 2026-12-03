<p align="center">
  <a href="https://nexalware.com/agentos">
    <img src="docs/assets/agentos-banner.png" alt="Nexalware AgentOS: the open-source operating system for agents" width="100%">
  </a>
</p>

<h1 align="center">Nexalware AgentOS</h1>

<p align="center">
  <strong>The open-source operating system for AI agents.</strong><br>
  Build an agent in a few lines of code. Free, and runs on your machine.
</p>

<p align="center">
  <a href="https://pypi.org/project/nexalware-agentos/"><img src="https://img.shields.io/pypi/v/nexalware-agentos?label=pypi&color=7dc3f0" alt="PyPI"></a>
  <a href="https://pypi.org/project/nexalware-agentos/"><img src="https://img.shields.io/badge/python-3.11%2B-7dc3f0" alt="Python 3.11 or newer"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache%202.0-93c9bc" alt="License: Apache 2.0"></a>
  <img src="https://img.shields.io/badge/platforms-macOS%20%C2%B7%20Linux%20%C2%B7%20Windows-878c99" alt="Runs on macOS, Linux and Windows">
</p>

<p align="center">
  <a href="#quick-start-python">Quick start</a> ·
  <a href="#examples">Examples</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="engine">Engine</a> ·
  <a href="sdks/python">Python SDK</a> ·
  <a href="CONTRIBUTING.md">Contributing</a>
</p>

AgentOS is a small engine that runs on your machine, server or board. You install the SDK for your language (Python, TypeScript or Go) and use it to build agents that reason, call tools, remember past context, coordinate with other agents (A2A) and run complex workflows.

The engine is the core. It runs in the background, and the SDK talks to it. It connects to every major AI model (OpenAI, Anthropic, Groq, or free local models with Ollama), with automatic fallback to another model when a provider fails and circuit breakers that keep a failing provider out of the way. It supports text, voice and images.

The engine runs on your own machine and you interact with it through the SDK, which gives you control over everything.

**Step 1.** Install the SDK:

```bash
pip install nexalware-agentos
```

**Step 2.** Set up your project and start the engine:

```bash
nexalware agentos init
```

**There is nothing else to install.** The engine comes inside the SDK package. It is one small program written in Go, about 13 MB on disk, using around 10 MB of memory while it runs. There is no Docker, no database and no server to set up. `nexalware agentos init` starts it in the background, and your code talks to it from then on. It runs on macOS (Apple silicon and Intel), Linux (x86 and ARM, including a 64-bit Raspberry Pi) and Windows.

> **Meet Alisa,** our first example. Talk or type to her, show her pictures or your screen, and she answers out loud. Built on AgentOS in about 300 lines of Python. [See the code.](examples/alisa)

> **Early preview.** Models, images, voice and custom drivers are ready today, with the Python SDK. Agents, tools, memory and workflows are being added now, followed by the TypeScript and Go SDKs.

## What you get

- **Every model, one API.** OpenAI, Anthropic, Groq, Ollama and any OpenAI-compatible server. Switch models by changing one string.
- **Answers that keep coming.** Ask for a quality level (`nexalware/frontier`, `standard` or `small`). If a provider is down or rate-limited, another model of the same level answers, and the conversation carries on.
- **Images and voice built in.** Send pictures with any message, and turn speech into text and text into speech. List every voice, preview them, and choose which voice takes over when your first choice is unavailable.
- **Add any model with a driver.** A driver is a small program, in any language, that plugs a new model into the engine. The engine runs it in a clean environment with only the secrets it needs, and restarts it if it crashes. `nexalware agentos driver new` creates one and `driver test` checks it.
- **Embed it in Go.** Run the whole engine inside your own Go program, with no separate process.
- **Light and self-contained.** One Go program of about 13 MB, installed with the SDK and started by `init`. No Docker, database or server. Runs on macOS, Linux, Windows and boards like the Raspberry Pi.
- **Your data stays yours.** Keys are read only from your own environment, and nothing is downloaded unless you ask.

## Quick start (Python)

**Step 1. Install the SDK.** The engine comes inside it.

```bash
pip install nexalware-agentos
```

**Step 2. Set up your project.** This creates `.env` and `nexalware.toml` and starts the engine in the background.

```bash
nexalware agentos init
```

`.env` holds your keys; it stays private and is added to `.gitignore`. `nexalware.toml` holds engine settings and is safe to share.

**Step 3. Add a key.** Put at least one provider key in `.env`, for example:

```bash
GROQ_API_KEY=your-key
```

**Step 4. Choose your models.** This asks your providers, and Ollama on your computer, which models they offer now. It then walks you through choosing them, one question at a time, and saves your choices in `nexalware.toml`:

```bash
nexalware agentos models check
```

Run it again whenever you add a key, download a local model, or a provider changes its models.

**Step 5. Talk to a model.**

```python
from nexalware_agentos import models

reply = models.chat("nexalware/standard", "Explain MQTT in one sentence.")
print(reply.text)

with models.stream("nexalware/standard", "Write a haiku about sensors.") as stream:
    for text in stream:
        print(text, end="", flush=True)
```

Voice works the same way. List the voices, listen to any of them, and choose your own order of fallbacks:

```python
from nexalware_agentos import audio

for voice in audio.list_voices(usable_only=True):
    print(voice.name, voice.model)

audio.preview("diana").play()                                  # hear one voice
audio.speak("Your AC is off.", voice=["diana", "nova"]).play()  # diana first, nova if diana is unavailable
```

The engine keeps running until you stop it with `nexalware agentos engine stop`. `nexalware agentos engine status` shows what it is doing.

TypeScript and Go SDKs are on the way.

## Examples

Every example is a complete project you can run. New examples are added next to the old ones, so each stays here to learn from. See [examples/](examples) for how to run them.

| Example | What it shows |
|---|---|
| [Alisa](examples/alisa) | An assistant you talk or type to, that can see: speech to text, images, chat with fallback, text to speech |
| [Embedded engine](engine/examples/embedded) | Running the engine inside a Go program |

## How it works

```
your code ──► SDK ──► AgentOS engine ──► OpenAI · Anthropic · Groq · Ollama · …
                         │
                         ├─ quality levels, fallback, circuit breakers, voice
                         └─ drivers ──► your own models, in any language
```

Your code imports a small SDK. The SDK talks to the engine, which runs in the background on the same machine and does the real work: choosing a model, retrying, falling back and keeping track of usage. Settings live in `.env` and `nexalware.toml`, and changes apply without a restart.

Every SDK talks to the engine over the same [AgentOS protocol](proto), so it behaves the same in every language. A shared [conformance suite](engine/conformance) proves it, and anyone writing a new SDK can run it too. Drivers use their own [driver protocol](proto/nexalware/agentos/driver/v1/driver.proto); see the [engine README](engine#drivers) to write one.

## Repository layout

| Path | What it is |
|---|---|
| [`engine/`](engine) | The Go engine and the `nexalware` command-line tool |
| [`proto/`](proto) | The AgentOS protocol |
| [`sdks/python/`](sdks/python) | The Python SDK |
| [`engine/conformance/`](engine/conformance) | The SDK conformance suite |
| [`examples/`](examples) | Example applications |
| [`docs/adr/`](docs/adr) | Architecture decisions |

## Contributing

Contributions are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) to set up the engine and the SDK, and follow the [Code of Conduct](CODE_OF_CONDUCT.md). Report security issues privately as described in [SECURITY.md](SECURITY.md).

## License

Licensed under the [Apache License 2.0](LICENSE).
