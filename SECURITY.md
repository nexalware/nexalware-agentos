# Security policy

**Nexalware AgentOS: the safe way to run AI agents.** Agents ask permission before risky actions, run in a sandbox, and switch to another provider when one fails.

AgentOS runs on your own machines. It holds your model keys, runs commands for agents, connects to MCP servers and keeps sign-ins to other services. Security is its first design goal, and we take every report seriously.

## Contents

- [Reporting a vulnerability](#reporting-a-vulnerability)
- [What to include](#what-to-include)
- [What happens next](#what-happens-next)
- [Supported versions](#supported-versions)
- [Scope](#scope)
- [Security model](#security-model): [what protects you](#what-protects-you) · [prompt injection](#prompt-injection)
- [Keeping your own setup safe](#keeping-your-own-setup-safe)
- [How we check our own security](#how-we-check-our-own-security)
- [Safe harbor](#safe-harbor)

## Reporting a vulnerability

**Please do not report security problems in public issues, discussions or pull requests.**

Report privately in one of two ways:

1. **GitHub (preferred):** open the repository's **Security** tab and choose **[Report a vulnerability](https://github.com/nexalware/nexalware-agentos/security/advisories/new)**.
2. **Email:** future@nexalware.com, with "SECURITY" in the subject.

## What to include

The more of this you can give, the faster we can fix it:

- [ ] What kind of problem it is (e.g. a secret leaking, a sandbox escape, a way round an approval)
- [ ] The files or commands involved
- [ ] The version (`pip show nexalware-agentos`) or the commit you tested
- [ ] Your operating system
- [ ] Step-by-step instructions to reproduce it
- [ ] Any settings needed (`nexalware.toml`, or the code that builds the agent), with keys removed
- [ ] Proof-of-concept code, if you have it
- [ ] What an attacker could do with it

**Never send real keys or tokens**, even your own. Replace them with `REDACTED`.

## What happens next

| When | What we do |
|---|---|
| Within 3 working days | Confirm we received your report |
| Within 10 working days | Tell you whether we can reproduce it and how serious we think it is |
| While we fix it | Keep you updated, and agree with you when it will be made public |
| When the fix is released | Publish a GitHub security advisory and credit you, unless you prefer to stay anonymous |

## Supported versions

AgentOS is in early development (0.x). Security fixes go into the latest release only, so please upgrade to it:

```bash
pip install --upgrade nexalware-agentos
nexalware agentos engine restart
```

| Version | Security fixes |
|---|---|
| Latest 0.x release | Yes |
| Older releases | No |

## Scope

**In scope:** the engine, the `nexalware` command-line tool, the SDKs in this repository, the protocol, and the examples.

Examples of what we especially want to hear about:
- model keys, tokens, prompts, audio or images leaving the machine, or appearing in logs or error messages
- reaching the engine from another host without the engine token
- an agent, command or MCP server escaping the sandbox, changing files outside approved folders, or reaching the internet when it should not
- a way to make a risky tool run without the person's approval, or to make the approval message show something other than the real call
- one user of an app reaching another user's memory, sign-ins or keys
- reading or changing a stored sign-in without `NEXALWARE_SECRETS_KEY`
- a forged sign-in return page being accepted
- the command-line tool overwriting or exposing `.env`
- anything being downloaded or installed without someone asking

**Out of scope:**
- what an AI model says or decides, when the engine still enforces every rule (e.g. a model choosing a bad tool call that a person then approves)
- problems in third-party MCP servers, model providers or drivers that AgentOS does not ship; please report those to their makers
- attacks that need someone who can already change your code, `.env` or `nexalware.toml`
- denial of service by sending the engine very large amounts of work from your own code

## Security model

AgentOS treats the AI model as untrusted. The model only proposes tool calls; the engine decides what runs, asks a person when the rules say so, and refuses what the owner forbids.

### What protects you

- **Secrets** come only from the environment or `.env`, never from code or `nexalware.toml`, and are never logged.
- **Programs the engine starts** (commands, MCP servers, drivers) get a minimal environment plus only their own named keys.
- **Sandboxes** (macOS's own, bubblewrap on Linux; Windows' AppContainer does not work yet, so there every command asks first) let commands change only approved folders and keep them off the internet until allowed. The engine's own files and `.env` are always off limits.
- **Approvals** are shown in plain words built from the exact call, never from the model's text. The engine refuses what the owner forbids before any model is paid.
- **Sign-ins** to MCP servers use OAuth 2.1 with PKCE, a single-use `state` that expires, and the `resource` parameter so tokens work only for that server. They are stored encrypted with AES-256-GCM, bound to the server and account they belong to, in owner-only files written atomically.
- **The sign-in return page** listens only on this computer and sends no-store, no-referrer, nosniff and content-security-policy headers.
- **The engine** listens on a Unix socket by default. Listening on another host needs `NEXALWARE_ENGINE_TOKEN`.
- **The action log** records each sensitive call before it runs, and an outcome cannot be changed once recorded.

### Prompt injection

Anything an agent reads can carry hidden instructions: a web page, a file, an email, or what an MCP server or tool returns. A model may follow them. This is what such text could try, and what stops it.

| An injection tries to | What stops it |
|---|---|
| Run a harmful command or change files | Commands run in the sandbox and change only approved folders. Deleting, installing and changing files outside the project folder ask first. After an agent reads the web, changes in the project folder ask first too. |
| Send your files to the internet | Commands stay off the internet until allowed. After an agent reads the web, internet access allowed earlier asks again; only an "always" answer still counts. |
| Read your keys | `.env` and the engine's own files are always off limits. Files that usually hold keys and system folders ask every time and can never be allowed "always". |
| Work outside your folders | `can_only_use` and `agents_can_only_use` keep agents in the folders you chose, even if someone says yes. |
| Make your tools pay or send messages | A tool that moves money must ask first. Amounts over `max_amount` or `max_total` are refused before anyone is asked. MCP tools ask first unless you list them in `run_without_asking`. |
| Trick the person approving | The approval question is built from the exact call and its arguments, never from the model's words. |
| Hide what happened | The action log records each sensitive call before it runs, with its outcome. |

What AgentOS cannot stop:
- **A person saying yes to a harmful call.** Read each request before approving it.
- **Tools you write without `approval=True`.** They run whenever the model chooses them, so give approval to any tool that changes something important.
- **`ask="nothing"`.** It asks only before opening files that hold keys or changing system folders. Use it only on a computer you can throw away.
- **Windows commands without a sandbox.** The Windows sandbox does not work yet, so every command asks first there instead.
- **What the agent says.** Injected text can still change an answer's words; check important answers before acting on them.

## Keeping your own setup safe

1. **Never commit `.env`.** `nexalware agentos init` adds it to `.gitignore`; keep it there.
2. **Keep `NEXALWARE_SECRETS_KEY` secret.** Anyone with it and your `.nexalware` folder can read your sign-ins. If it leaks, delete `.nexalware/sign-ins`, make a new key, and sign in again.
3. **Use an approver.** Give agents that use risky tools `approver=` and read each request before saying yes.
4. **Limit folders.** Use `toolbox.computer(can_only_use=[...])`, and `agents_can_only_use` in `nexalware.toml` on shared machines.
5. **Only use MCP servers you trust.** A server's tools can do anything its maker built them to do. Leave out the tools you do not need with `never_use_these_tools`.
6. **Keep AgentOS up to date** and restart the engine after upgrading.
7. **Use a token** (`NEXALWARE_ENGINE_TOKEN`) whenever the engine listens on TCP.

## How we check our own security

- **OpenSSF Scorecard.** Every week and on every change to `main`, the [OpenSSF Scorecard](https://scorecard.dev) checks this repository's security practices: branch protection, code review, pinned dependencies, token permissions in CI, signed releases and more. The [current score](https://scorecard.dev/viewer/?uri=github.com/nexalware/nexalware-agentos) is public, and the badge is at the top of the README.
- **Random-input (fuzz) tests** run on every change for the parts of the engine that read text from outside, such as web pages, sign-in headers and commands. Run them yourself with `make -C engine fuzz`.
- **CodeQL** scans the code for security problems on every pull request.
- **Dependabot** opens a pull request when a dependency or GitHub Action has an update, so security fixes reach AgentOS quickly.
- **PyPI releases** are published from GitHub Actions with trusted publishing, so no long-lived PyPI token exists to leak. Each GitHub release has the same wheels with a signed record of how they were built; check one with `gh attestation verify <wheel> --repo nexalware/nexalware-agentos`.
- **GitHub Actions** are pinned to exact commits, so a changed tag cannot alter a release.

## Safe harbor

We will not take legal action against anyone who, in good faith:
- reports a problem to us privately as described above,
- tests only on their own machines and accounts, not other people's data or systems,
- avoids harming people, data and services, and stops once they have shown the problem,
- gives us reasonable time to fix it before making it public.

If you are unsure whether something you want to try is covered, ask us first at future@nexalware.com.
