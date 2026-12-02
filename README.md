# Nexalware AgentOS

**The open-source operating system for AI agents.**

AgentOS is a small engine that runs on your own machine, server or board, and SDKs that your code talks to. You import the SDK; the engine does the heavy lifting in the background. Your keys, prompts and data never pass through Nexalware.

[Website](https://nexalware.com/agentos) · [Python SDK](sdks/python) · [Engine](engine) · [Contributing](CONTRIBUTING.md)

> **Status: early preview (0.1).** The models module is ready: any model, quality tiers, automatic fallback, streaming, images and voice. Agents, tools, memory, workflows and channels are being built next. Expect breaking changes before 1.0.

## Why AgentOS

- **Any model, one API.** OpenAI, Anthropic, Groq, Ollama and any OpenAI-compatible endpoint.
- **Automatic fallback.** Ask for a quality tier (`nexalware/frontier`, `nexalware/standard`, `nexalware/small`). If a provider fails, another model of the same tier answers and the conversation continues.
- **Built to stay up.** Circuit breakers, rate-limit pauses and per-request deadlines for every provider.
- **Voice included.** Speech to text and text to speech, with fallback that keeps the same voice.
- **Runs anywhere.** One Go binary with no C dependencies: macOS, Linux, Windows and boards like the Raspberry Pi.
- **Your data stays yours.** Keys are read only from your environment, and nothing is downloaded unless you ask.

## Quick start (Python)

```bash
pip install nexalware-agentos
nexalware agentos init        # creates .env, protects it in .gitignore, starts the engine
```

Add at least one provider key to `.env`, then:

```python
from nexalware_agentos import models

reply = models.chat("nexalware/standard", "Explain MQTT in one sentence.")
print(reply.text)

with models.stream("nexalware/standard", "Write a haiku about sensors.") as stream:
    for text in stream:
        print(text, end="", flush=True)
```

TypeScript and Go SDKs are on the way.

## How it works

```
your code ──► SDK ──► AgentOS engine ──► OpenAI · Anthropic · Groq · Ollama · …
                         │
                         └─ tiers, fallback, circuit breakers, voice, hot-reloaded settings
```

Every SDK is a thin client of the same engine over the [AgentOS protocol](proto), so behaviour is identical in every language. A shared [conformance suite](engine/conformance) proves it, and anyone writing a new SDK can run it too.

## Repository layout

| Path | What it is |
|---|---|
| [`engine/`](engine) | The Go engine and the `nexalware` command-line tool |
| [`proto/`](proto) | The AgentOS protocol |
| [`sdks/python/`](sdks/python) | The Python SDK |
| [`engine/conformance/`](engine/conformance) | The SDK conformance suite |
| [`docs/adr/`](docs/adr) | Architecture decisions |

## Contributing

Contributions are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) to set up the engine and the SDK, and follow the [Code of Conduct](CODE_OF_CONDUCT.md). Report security issues privately as described in [SECURITY.md](SECURITY.md).

## License

Licensed under the [Apache License 2.0](LICENSE).
