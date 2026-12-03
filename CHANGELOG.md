# Changelog

All notable changes to this project are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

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
- Python SDK 0.1.0a3: `audio.speak(voice=[...])` and `NexalwareError.retry_after`.
- Python SDK 0.1.0a2: images in messages (`Message(..., images=[...])`, any number), usage `Labels` on chat, stream, transcribe and speak, `served_model` on replies and streams, and `status()` for the engine's providers, modules and drivers.
