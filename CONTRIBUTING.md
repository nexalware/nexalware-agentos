# Contributing to Nexalware AgentOS

Thank you for helping build AgentOS. This guide explains what we are looking for, how to set up the code on your computer, how to make a change, and how to send it to us.

Everyone who takes part follows our [Code of Conduct](CODE_OF_CONDUCT.md).

## Contents

- [What we are looking for](#what-we-are-looking-for)
- [Before you start](#before-you-start)
- [What you need](#what-you-need)
- [Set up the code](#set-up-the-code)
- [How the code is organised](#how-the-code-is-organised)
- [Making a change, step by step](#making-a-change-step-by-step)
- [Tests](#tests)
- [Changing the protocol](#changing-the-protocol)
- [Code style](#code-style)
- [Writing for people](#writing-for-people)
- [Security rules every change follows](#security-rules-every-change-follows)
- [Commit messages](#commit-messages)
- [Pull requests](#pull-requests)
- [Releases](#releases)
- [Resources](#resources)

## What we are looking for

| Welcome | Please talk to us first |
|---|---|
| Bug reports with steps to reproduce | New public APIs in an SDK |
| Fixes for bugs, with a test that fails before the fix | Changes to the protocol in `proto/` |
| Clearer error messages and documentation | New settings in `nexalware.toml` |
| New examples in their own folder under `examples/` | New built-in tools, or anything that changes what agents may do |
| Tests for behaviour that has none yet | New dependencies |
| Making something work on another operating system | Large refactors |

For anything in the right column, [open an issue](https://github.com/nexalware/nexalware-agentos/issues/new/choose) first so we can agree on the design before you spend time on it. Larger decisions are written up as architecture decision records (ADRs) in [`docs/adr`](docs/adr). Read the ones that touch your change.

**Security problems** never go in an issue. Follow [SECURITY.md](SECURITY.md).

## Before you start

1. Look through the [open issues](https://github.com/nexalware/nexalware-agentos/issues) to check that nobody else is working on the same thing.
2. For a new issue, use one of the templates: **Bug report** or **Feature request**.
3. Comment on the issue to say you are working on it.

## What you need

| Tool | Version | Needed for |
|---|---|---|
| [Go](https://go.dev/dl/) | As in [`engine/go.mod`](engine/go.mod) | The engine and the command-line tool |
| [Python](https://www.python.org/downloads/) | 3.11 or newer | The Python SDK |
| `make` | Any | Building and checking (on Windows, use Git Bash or WSL) |
| `git` | Any | Getting the code |
| `bubblewrap` and `poppler-utils` | Linux only | The sandbox tests and reading PDFs |
| `protoc` with `protoc-gen-go` and `protoc-gen-go-grpc` | Recent | Only if you change the protocol |

`buf`, which checks the protocol, comes with the engine's Go tools; `make check` runs it for you.

## Set up the code

**Step 1. Fork and clone.** Fork the repository on GitHub, then:

```bash
git clone https://github.com/<your-name>/nexalware-agentos.git
cd nexalware-agentos
```

**Step 2. Build and check the engine.**

```bash
cd engine
make build     # builds bin/nexalware-engine and bin/nexalware
make check     # protocol checks, gofmt, go vet, and every test with the race detector
```

**Step 3. Set up and check the Python SDK.**

```bash
cd ../sdks/python
make venv      # creates .venv with the SDK and the development tools
make check     # ruff, mypy, the tests, and the conformance suite
```

`make check` in `sdks/python` builds the engine first, so the SDK is always tested against the engine in your copy.

**Step 4. Try it.** Use the engine you just built in a scratch folder:

```bash
mkdir -p ~/try-agentos && cd ~/try-agentos
<path-to-your-clone>/engine/bin/nexalware agentos init
```

Run `make help` in `engine/` or `sdks/python/` to see every target.

## How the code is organised

| Path | What it is |
|---|---|
| [`engine/cmd/nexalware`](engine/cmd/nexalware) | The `nexalware` command-line tool |
| [`engine/cmd/nexalware-engine`](engine/cmd/nexalware-engine) | The engine program |
| [`engine/internal/kernel`](engine/internal/kernel) | The kernel: starts modules, gives each its section of `nexalware.toml`, reloads settings |
| [`engine/internal/modules`](engine/internal/modules) | The modules: models, agents, memory, actions, and tools (the toolbox, MCP servers, sign-ins) |
| [`engine/internal/mcp`](engine/internal/mcp) | The MCP client, for programs (stdio) and servers on the internet (Streamable HTTP) |
| [`engine/internal/oauth`](engine/internal/oauth) | Signing in to MCP servers (OAuth 2.1 with PKCE) |
| [`engine/driverkit`](engine/driverkit) | The kit for writing model drivers in Go |
| [`engine/conformance`](engine/conformance) | The scenarios every SDK must pass |
| [`proto/`](proto) | The AgentOS protocol and the driver protocol |
| [`sdks/python/src/nexalware_agentos`](sdks/python/src/nexalware_agentos) | The Python SDK |
| [`sdks/python/tests`](sdks/python/tests) | The Python tests, run against a real engine |
| [`examples/`](examples) | Example apps, one folder each |
| [`docs/adr/`](docs/adr) | Architecture decision records |

The logic lives in the engine. An SDK is a thin layer that turns the language's own style into protocol calls, so every SDK behaves the same. If you are about to write real logic in an SDK, it probably belongs in the engine.

## Making a change, step by step

1. **Make a branch** from `main`: `git checkout -b fix-ollama-health-check`.
2. **Write a test that fails** for the bug or the new behaviour.
3. **Make the change** until the test passes.
4. **Run `make check`** in every part you changed (`engine/`, `sdks/python/`, or both).
5. **Update the docs** if people will notice the change: the README of the part you changed, and `CHANGELOG.md` under **Unreleased**.
6. **Commit** with a clear message (see [Commit messages](#commit-messages)).
7. **Push** your branch and open a pull request.

## Tests

| Command | Where | What it runs |
|---|---|---|
| `make check` | `engine/` | Protocol checks, `gofmt`, `go vet`, every test with the race detector |
| `make test` | `engine/` | The tests only |
| `make live` | `engine/` | Tests against real providers. They need keys in your environment and cost a little money. Never required for a pull request |
| `make check` | `sdks/python/` | `ruff`, `mypy`, the tests and the conformance suite |
| `make conformance` | `sdks/python/` | The conformance suite only |

Rules for tests:
- **No network** in normal tests. Use the fakes already in the code: `httptest` servers, the fake MCP servers, and the fake sign-in service in [`engine/internal/oauth/oauthtest`](engine/internal/oauth/oauthtest).
- **Every operating system.** CI runs the engine and the SDK on Linux, macOS and Windows. Use `filepath`, not a hard-coded `/`, and do not assume a particular shell.
- **No secrets** in tests, ever. Generate keys inside the test.
- Name tests for what they prove, e.g. `TestEachUserSignsInWithTheirOwnAccount`.

## Changing the protocol

The protocol in `proto/` is shared by every SDK, so it must stay backwards compatible.

1. Edit the `.proto` file. Add new fields with new numbers. Never change or reuse an old number.
2. Run `make proto` in `engine/` and in `sdks/python/` to regenerate the code.
3. Run `make proto-check` in `engine/`. It refuses changes that would break existing SDKs.
4. If every SDK must behave the same way for the new feature, add a scenario to the [conformance suite](engine/conformance).

Never run `make proto-baseline` in a pull request. It is used only when releasing.

## Code style

**Go**
- `gofmt` and `go vet` must pass. No C dependencies: the engine must build with `CGO_ENABLED=0`.
- One doc comment for each function, type and constant, saying what it does. Struct fields are described in a `Fields:` block in the type's comment, not one by one.
- No comments inside function bodies. If code needs explaining, give it a better name or move it into a function with a doc comment.
- Errors shown to people say what happened and what to do next.

**Python**
- `ruff` and `mypy --strict`, as configured in [`pyproject.toml`](sdks/python/pyproject.toml).
- One Google-style docstring for each public function and class, with `Args:`, `Returns:` and `Raises:` sections.
- No comments inside function bodies.
- Type hints on everything public.

**Protocol**
- One comment per message, describing each field inside it.

## Writing for people

Many people using AgentOS are new to programming. Everything a person reads, from error messages to setting names to docs, should make sense to them.

- **Plain names.** A setting reads as plain words: `never_use_these_tools`, `agents_can_only_use`, `run_without_asking`. Avoid jargon such as "allowlist" or "scopes" in anything a person sees.
- **Steps, not puzzles.** An error that needs action gives numbered steps, with the exact command to run.
- **Settings in code first.** A new option goes into the SDK first. `nexalware.toml` is the machine owner's backstop, not the main way to configure things.
- **Nothing happens by itself.** Never download, install or pull models unless someone asked or turned that on.

## Security rules every change follows

Security is the first design goal of AgentOS. Every change must keep these rules:

1. **Secrets only come from the environment or `.env`.** Never from code, `nexalware.toml` or any file that might be committed. Never log a secret or put one in an error message.
2. **Programs the engine starts get only what they need.** Commands, MCP servers and drivers get a minimal environment plus their own named keys.
3. **Risky actions ask first.** A new tool that deletes, spends, sends messages or reaches outside its folder must ask a person, with a message built from the exact call.
4. **The owner's rules win.** Everything in `[tools.permissions]` in `nexalware.toml` is enforced in the engine, before any model is paid.
5. **Files that hold secrets are written atomically, readable only by their owner (0600).**

If you are not sure whether a change affects security, say so in the pull request and we will look at it together.

## Commit messages

- Write in the imperative mood, naming the part first: `engine: retry Ollama health check after restart`, `sdk/python: accept a path for images`.
- Keep the first line under about 72 characters. Then leave a blank line and explain why, if it is not obvious.
- One logical change per commit.

## Pull requests

1. Fill in the [pull request template](.github/PULL_REQUEST_TEMPLATE.md): what changed, how you tested it, and the checklist.
2. Link the issue: `Fixes #123`.
3. Keep each pull request to one change. Small pull requests are reviewed faster.
4. CI must pass on every operating system.
5. A maintainer reviews it. We may ask for changes; that is normal, not a rejection.
6. Once it is approved, a maintainer merges it.

By contributing, you agree that your contribution is licensed under the [Apache License 2.0](LICENSE).

## Releases

Maintainers make releases. The version lives in [`sdks/python/pyproject.toml`](sdks/python/pyproject.toml). When it changes on `main`, the release workflow builds the engine for every platform, packs it into the Python wheels and publishes them to PyPI. [`CHANGELOG.md`](CHANGELOG.md) lists every change by release.

## Resources

- [README](README.md): what AgentOS is and how to use it
- [Python SDK README](sdks/python): every Python API
- [Engine README](engine): commands, configuration, drivers
- [Architecture decisions](docs/adr)
- [Documentation](https://docs.nexalware.com/docs/agentos) and the [website](https://www.nexalware.com/agentos)
- [SUPPORT.md](SUPPORT.md): where to ask questions
- [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments) and the [Google Python Style Guide](https://google.github.io/styleguide/pyguide.html)
