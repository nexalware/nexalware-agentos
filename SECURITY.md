# Security policy

AgentOS runs on your own machines and handles your model keys, so we take security reports seriously.

## Reporting a vulnerability

**Please do not open a public issue for security problems.**

Report privately in one of two ways:

1. **GitHub:** open the repository's **Security** tab and choose **Report a vulnerability**.
2. **Email:** future@nexalware.com, with "SECURITY" in the subject.

Include what you found, how to reproduce it, and the version or commit you tested. We will confirm receipt within 3 working days, keep you updated while we fix it, and credit you in the release notes unless you prefer otherwise.

## Supported versions

AgentOS is in early development (0.x). Security fixes go into the latest release only.

## Scope

In scope: the engine, the `nexalware` command-line tool, the SDKs in this repository, and the protocol.

Examples of what we especially want to hear about:
- a way for model keys, prompts or audio to leave the machine or appear in logs
- reaching the engine from another host without the engine token
- the command-line tool overwriting or exposing `.env`
