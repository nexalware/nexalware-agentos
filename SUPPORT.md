# Support

## Where to get help

| You want to | Go to |
|---|---|
| Learn how to use AgentOS | The [README](README.md), the [Python SDK README](sdks/python), and the [documentation](https://docs.nexalware.com/docs/agentos) |
| Fix a common problem | [Troubleshooting](https://docs.nexalware.com/docs/agentos/troubleshooting) in the documentation |
| Report a bug | [Open a bug report](https://github.com/nexalware/nexalware-agentos/issues/new?template=bug_report.yml) |
| Suggest a feature | [Open a feature request](https://github.com/nexalware/nexalware-agentos/issues/new?template=feature_request.yml) |
| Ask a question | [Search the issues](https://github.com/nexalware/nexalware-agentos/issues?q=is%3Aissue), then open one if nobody has asked |
| Report a security problem | **Not in an issue.** Follow [SECURITY.md](SECURITY.md) |
| Report behaviour that breaks the Code of Conduct | future@nexalware.com, as described in the [Code of Conduct](CODE_OF_CONDUCT.md) |

## Before you open an issue

1. **Upgrade and restart.** Many problems are already fixed:
   ```bash
   pip install --upgrade nexalware-agentos
   nexalware agentos engine restart
   ```
2. **Read the message.** AgentOS errors say what went wrong and give steps to fix it.
3. **Look at the engine's log:** `nexalware agentos engine logs`.
4. **Check your setup:** `nexalware agentos engine status`, `nexalware agentos models`, and for MCP servers, `nexalware agentos mcp check`.
5. **Search the issues** for the same message.

## What to put in an issue

- The version: `pip show nexalware-agentos`
- Your operating system and Python version
- The smallest code that shows the problem
- The full error message, and the relevant lines from `nexalware agentos engine logs`
- What you expected to happen

**Remove every key, token and private detail** before you post. Logs never contain keys, but your code or settings might.

## Support policy

AgentOS is free, open-source software maintained by Nexalware and its contributors. Help in GitHub issues is given on a best-effort basis, with no guaranteed response time.

- Only the latest release is supported. Please check that a problem still happens on it.
- We answer questions about AgentOS itself. For problems with a model provider, an MCP server or a driver made by someone else, please ask its makers.
- Nexalware does not host AgentOS or see your data, so we cannot look at your keys, runs or logs. Everything we need must be in the issue.
