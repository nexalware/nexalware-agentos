# Examples

Complete projects built on Nexalware AgentOS. Each one runs on its own: open its folder and follow its README.

| Example | Language | What it shows |
|---|---|---|
| [Voice assistant (Alisa)](voice-assistant) | Python | An assistant you talk or type to, that can see: speech to text, images, chat with fallback, text to speech |
| [Alisa, the agent](voice-assistant-agent) | Python | The same Alisa rebuilt as an agent: she searches the web, reads pages, tells the time anywhere, looks at your screen, sets reminders, remembers you, and asks before acting |
| [Voice GitHub and Slack agent](voice-github-slack-agent) | Python | A Siri-style agent that wakes when you say "agent", pushes your code with `toolbox.computer`, posts in Slack through MCP, and asks for approval by voice |
| [Embedded engine](../engine/examples/embedded) | Go | Running the engine inside a Go program |

## Running an example

**Step 1.** Install the SDK:

```bash
pip install nexalware-agentos
```

**Step 2.** Set up the project and start the engine:

```bash
nexalware agentos init
```

**Step 3.** Open the example's folder and follow its README.

## Adding an example

Each example stays in the repository as it was built, so people can learn from every stage of AgentOS. A new example gets its own folder next to the others; it never replaces or rewrites an existing one.

Each example folder has:

- a `README.md` that says what the example shows, which AgentOS features it uses, and how to run it
- its code, with keys read only from the environment
- its dependencies, e.g. `requirements.txt`

Add a row for it to the table above and to the Examples table in the [main README](../README.md).
