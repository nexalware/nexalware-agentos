# Nexalware AgentOS conformance suite

Every SDK for Nexalware AgentOS must behave the same way. This applies to the official Python, TypeScript and Go SDKs, and to any SDK someone else writes. This suite proves it: it runs the same scenarios against any SDK and checks the results.

```bash
nexalware agentos conformance -- python my_runner.py
nexalware agentos conformance -run stream -v -- node runner.js
```

For each scenario, the suite:
1. starts a real engine wired to fake providers, so nothing touches the network or costs money
2. starts your **runner**
3. asks the runner to make calls with your SDK
4. compares the results with the scenario's expectations

Scenarios are JSON files in [`scenarios/`](scenarios/).

## Writing a runner

A runner is a small program that turns the suite's requests into calls to your SDK. It needs only standard input and output and a JSON library, so any language works. See [`sdks/python/tests/conformance_runner.py`](../../sdks/python/tests/conformance_runner.py) for a complete example.

Options:
- `-run text` runs only scenarios whose name contains `text`.
- `-v` explains each scenario and, on failure, shows the engine's log and the runner's standard error.
- `-scenarios dir` uses scenario files from `dir` instead of the built-in ones.

The command exits with status 1 if any scenario fails, or if every one was skipped.

### Rules

**Starting up:**
- The suite starts your command in an empty temporary directory. Paths in the command are resolved from where you ran the suite, so `python tests/runner.py` works.
- Connect to the engine at `NEXALWARE_ENGINE_ADDRESS`, e.g. `tcp:127.0.0.1:53121`.
- If `NEXALWARE_ENGINE_TOKEN` is set, send it.
- **Never start an engine yourself** when an address is given.

**Talking to the suite:**
- Read one JSON request per line from standard input.
- Write exactly one JSON reply per line to standard output, then flush.
- Write anything else, such as logs, to standard error.
- Exit when standard input closes.
- Requests arrive one at a time. Each reply echoes the request's `id`.

### Messages

Request:
```json
{"id": 3, "action": "chat", "params": {"model": "fake/echo", "messages": [{"role": "user", "text": "hi"}]}}
```

Success:
```json
{"id": 3, "result": {"text": "hi", "model": "fake/echo"}}
```

Failure:
```json
{"id": 3, "error": {"code": "model_not_found", "message": "provider \"x\" is not configured"}}
```

- `code` is the SDK's stable error code: the engine's code, such as `upstream_rate_limited`, or one of the client-side codes below.
- An action the SDK does not support answers `{"code": "unsupported_action"}`. Scenarios that need an action missing from `describe` are skipped, not failed.

### Actions

The first request is always `describe`.

| Action | Params | Result |
|---|---|---|
| `describe` | none | `sdk`, `version`, `actions`: the actions this runner supports |
| `chat` | `model`, `messages`, and optionally `system`, `max_tokens`, `temperature`, `stop`, `fallback_models`, `allow_downgrade` | `text`, `model`, `provider`, `finish_reason`, `usage`, `fallback`, `downgraded` |
| `stream` | as `chat`, plus `cancel_after_pieces` | `pieces`, `text`, `model`, `provider`, `finish_reason`, `usage`, `fallback`, `downgraded`, `cancelled` |
| `list_models` | none | `models`: each with `model`, `kind`, `tier`, `usable` |
| `transcribe` | `audio_base64`, `media_type`, and optionally `model`, `language` | `text`, `language`, `duration_seconds`, `model`, `provider`, `fallback` |
| `speak` | `text`, and optionally `voice`, `format`, `model` | `audio_base64`, `media_type`, `voice`, `model`, `provider`, `fallback` |

Details:
- **`messages`** is a list of `{"role": "system" | "user" | "assistant", "text": "..."}`.
- **`fallback_models`:**
  - missing or `null` means the engine's defaults
  - an empty list turns fallback off
  - **keep these two cases apart**; they mean different things
- **`usage`** is `{"input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens"}`.
- **`finish_reason`** is `stop`, `length`, `content_filter` or `other`; in a stream, `null` until the reply finishes.
- **`stream`:**
  - read text pieces in order and return them in `pieces`
  - when `cancel_after_pieces` is above 0, cancel the call after that many pieces and return `cancelled: true`
  - cancelling must stop the call at the engine, not just stop reading
  - an error before or during the stream answers with `error`
- Omitted optional params mean "use the SDK's default".
- `audio_base64` is standard base64 with padding.

### Client-side error codes

| Code | When |
|---|---|
| `engine_unavailable` | The engine cannot be reached |
| `engine_error` | The engine failed without a code |
| `unsupported_action` | The runner does not implement the action |

## Scenarios

Each file in [`scenarios/`](scenarios/) holds a list of scenarios:

```json
{
  "name": "chat/fallback-to-explicit-model",
  "about": "A failed model hands over to the next fallback model.",
  "engine": {"token": "", "runner_token": "", "mode": "normal"},
  "steps": [
    {"action": "chat", "params": {"...": "..."}, "expect": {"result": {"model": "backup/echo", "fallback": true}}}
  ],
  "expect_usage": [{"model": "fake/down-1", "outcome": "upstream_unavailable"}],
  "expect_upstream": [{"provider": "backup", "model": "echo", "disconnected": false}]
}
```

**Matching rules:**
- Only the listed fields are compared.
- Lists must have the same length and match item by item, unless marked otherwise below.
- Special values:
  - `"$nonempty"`: any value except an empty string, list or `null`
  - `{"$contains": "text"}`: a string containing `text`
  - `{"$includes": [ ... ]}`: a list containing items that match each one given, in any order

**What scenarios can check:**
- **`expect_usage`** matches the engine's usage records in order. Each record is one provider attempt.
- **`expect_upstream`** matches the requests the fake providers received: `provider`, `model`, the request `body` in the provider's own format, and whether the caller `disconnected`.
- **`engine.mode`** picks the engine:
  - `normal`: the engine with fake providers
  - `unreachable`: nothing listens at the address
  - `old_engine`: an engine that refuses this SDK's protocol version
- **`engine.token`** makes the engine require a token; **`engine.runner_token`** is the token the runner receives.

### The fake providers

Every scenario's engine has two providers, `fake` and `backup`. How a model behaves depends on how its name starts:

| Name | Behaviour |
|---|---|
| `echo…` | Replies with the last user message; streams it word by word. Usage: 7 in, 4 out. |
| `down…` | Fails with 503 |
| `ratelimit…` | Fails with 429 and `Retry-After: 30` |
| `endless…` | Streams `tick ` every 20 ms until the caller disconnects |
| `midway…` | Streams two words, then ends without finishing |
| `whisper…` | Transcribes any audio to `hello from the fake` (English, 1.5 s) |
| `voice…` | Speaks any text as a small WAV file |

The catalog every scenario's engine uses:

| Tier or kind | Models, in order |
|---|---|
| `frontier` | `fake/down-top` |
| `standard` | `fake/down-std`, `backup/echo-std` |
| `small` | `fake/echo`, `backup/echo` |
| transcription | `fake/whisper` |
| speech | `fake/voice`, with voices `alto` and `bass`, format `wav` |
