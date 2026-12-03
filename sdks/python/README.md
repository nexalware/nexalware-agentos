# Nexalware AgentOS for Python

Nexalware AgentOS is an open-source agent OS. A small engine runs on your own machine or server, and your code talks to it through this SDK. Your keys, prompts and data never pass through Nexalware.

This preview (0.1) contains the **models** module:

- one API for OpenAI, Anthropic, Groq, Ollama and any OpenAI-compatible endpoint
- quality tiers: `nexalware/frontier`, `nexalware/standard` and `nexalware/small`
- automatic fallback to another model of the same quality, so the conversation continues
- circuit breakers and rate-limit pauses for each provider
- streaming that stops billing when you stop reading

Agents, tools, workflows, memory and channels are coming next.

## Install

```bash
pip install nexalware-agentos
nexalware agentos init
```

`nexalware agentos init` sets up your project:
- creates `.env` for your keys, with every supported provider listed (fill in one; the rest are optional)
- creates `nexalware.toml` with every engine setting (timeouts, fallback models, providers, drivers) at its default, ready to change
- adds `.env` and `.nexalware/` to `.gitignore`, so keys and engine files are never committed
- starts the engine in the background

Keys and settings you change later are picked up on the next call, with no restart. `.env` holds secrets and stays private; `nexalware.toml` holds no secrets, so commit it and your team shares the same behaviour.

## Use

```python
from nexalware_agentos import models

reply = models.chat("nexalware/standard", "Explain MQTT in one sentence.")
print(reply.text)
print(reply.model, reply.usage.output_tokens)

with models.stream("nexalware/standard", "Write a haiku about sensors.") as stream:
    for text in stream:
        print(text, end="", flush=True)
```

To keep a conversation, pass the whole history as `Message` objects. If a model fails, the model that takes over sees the same history:

```python
from nexalware_agentos import Message, models

history = [
    Message("user", "My name is Ada."),
    Message("assistant", "Hi Ada!"),
    Message("user", "What is my name?"),
]
print(models.chat("nexalware/small", history, system="Be brief.").text)
```

### Images

Add images to a user message: file paths, bytes or `Image` objects, as many as the model accepts. Requests with images go only to models that can read them.

```python
from nexalware_agentos import Message, models

reply = models.chat("nexalware/standard", [
    Message("user", "Which plant looks healthier?", images=["plant-a.jpg", "plant-b.jpg"]),
])
print(reply.text)
```

PNG, JPEG, GIF and WebP up to 5 MiB each. The type comes from the file extension, or from the bytes themselves.

### Voice

Voice works the same way: the best available model, with fallback.

```python
from nexalware_agentos import audio

print(audio.transcribe("voice-note.ogg").text)                    # speech to text
audio.speak("Your AC is off.", voice="troy").save("reply.wav")    # text to speech
```

`transcribe` takes a file path (the type comes from the extension) or bytes with `media_type=`.

Give several voices in order of preference, and speech keeps working when a provider is busy:

```python
audio.speak("Your AC is off.", voice=["diana", "nova"])   # Groq's diana; OpenAI's nova if Groq is limited
```

Each model uses the first voice in the list it offers. A model with none of them is never used, so your app never changes to a voice you did not choose. The reply's `voice`, `model` and `fallback` say what was used.

When every model is busy, the error says how long to wait: `err.retry_after` is in seconds.

### Local models with Ollama

Local models run on your own machine, with no key. Nothing is downloaded unless you ask:

```bash
nexalware agentos ollama install     # official installer, after you confirm
# set OLLAMA_BASE_URL=http://127.0.0.1:11434/v1 in .env
nexalware agentos ollama pull        # downloads the catalog's local models, with progress
nexalware agentos ollama status      # what is installed
```

### Usage labels

Every call writes a usage record to the engine log: model, tokens, duration and outcome, never the content. Label calls to see later who and what they were for:

```python
from nexalware_agentos import Labels, models

models.chat("nexalware/small", "Hi", labels=Labels(user="customer-42", agent="support"))
```

`chat`, `stream`, `transcribe` and `speak` all take `labels`. Replies also carry `served_model`, the exact model version the provider ran.

Errors raise `NexalwareError`. Its `code` is stable, so you can branch on it (for example `upstream_rate_limited` or `model_not_found`).

## Engine

| Command | Purpose |
|---|---|
| `nexalware agentos engine status` | Version, address and configured providers |
| `nexalware agentos engine logs -f` | Follow the engine log |
| `nexalware agentos engine restart` | Restart after a crash |
| `nexalware agentos engine stop` | Stop it |
| `nexalware agentos models` | Catalog models and which ones you can use |

From code, `status()` reports the same: the engine's version, configured providers, and each module's and driver's state.

```python
from nexalware_agentos import status

report = status()
print(report.providers, [(d.name, d.state) for d in report.drivers])
```

If the engine isn't running, the first call starts it. To use an engine on another host, set `NEXALWARE_ENGINE_ADDRESS` (for example `tcp:10.0.0.5:7233`) and `NEXALWARE_ENGINE_TOKEN`.

License: Apache 2.0.
