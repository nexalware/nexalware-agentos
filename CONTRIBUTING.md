# Contributing to Nexalware AgentOS

Thank you for helping. Bug reports, fixes, documentation and new SDK features are all welcome.

## Before you start

- **Bugs:** open an issue with the steps to reproduce it.
- **New features or protocol changes:** open an issue first so we can agree on the design. Larger decisions are written up as ADRs in [`docs/adr`](docs/adr).
- **Security problems:** do not open an issue. Follow [SECURITY.md](SECURITY.md).

## Repository layout

| Path | What it is |
|---|---|
| [`engine/`](engine) | The Go engine (the kernel) and the `nexalware` command-line tool |
| [`proto/`](proto) | The AgentOS protocol that every SDK speaks |
| [`sdks/python/`](sdks/python) | The Python SDK |
| [`engine/conformance/`](engine/conformance) | The conformance suite every SDK must pass |
| [`docs/adr/`](docs/adr) | Architecture decision records |

## Development setup

You need Go (see `engine/go.mod` for the version), Python 3.11 or newer, `make`, and `protoc` only if you change the protocol.

```bash
# Engine
cd engine
make build     # builds bin/nexalware-engine and bin/nexalware
make check     # protocol checks, gofmt, go vet, tests with the race detector

# Python SDK
cd sdks/python
make venv      # creates .venv with the SDK and dev tools
make check     # ruff, mypy, tests and the conformance suite
```

## Changing the protocol

The protocol in `proto/` is shared by every SDK, so it must stay backwards compatible.

1. Edit the `.proto` file.
2. Run `make proto` in `engine/` and in `sdks/python/` to regenerate the code.
3. Run `make proto-check` in `engine/`. It refuses changes that would break existing SDKs.

Never run `make proto-baseline` in a pull request; it is used only when releasing.

## Pull requests

- Keep each pull request to one change, with tests.
- `make check` must pass in every part you touched; CI runs the same checks.
- Use clear commit messages in the imperative mood, for example `engine: retry Ollama health check after restart`.
- By contributing, you agree that your contribution is licensed under the [Apache License 2.0](LICENSE).

## Code style

- Go: `gofmt`, `go vet`, no C dependencies.
- Python: `ruff` and `mypy` in strict mode, as configured in `pyproject.toml`.
- One docstring per function, class or message that explains what it does; avoid comments that repeat the code.
