# Welcome to Nexalware AgentOS

Hello, and thank you for choosing Nexalware AgentOS.

This folder is now ready for you to build AI agents. This short guide walks you through your first few minutes, one step at a time. Keep it open while you work.

It is yours to keep, change or delete. We will never overwrite it.

---

## What we set up for you

| File | What it is |
|---|---|
| `.env` | Your private keys. **Keep it secret**: never share it or upload it. It is already hidden from Git. |
| `nexalware.toml` | Your settings. Safe to share with your team. |
| `.nexalware/` | The engine's own files. You never need to touch it. |
| `AGENTOS.md` | This guide. |

The engine is already running in the background. There is nothing else to install.

---

## Step 1. Add a key

Your agent needs an AI model to think with. Open `.env` and paste in a key from one provider. One is enough.

```
GROQ_API_KEY=your-key-here
```

Where to get a key:

- **Groq** (free to start): https://console.groq.com/keys
- **OpenAI**: https://platform.openai.com/api-keys
- **Anthropic**: https://console.anthropic.com/settings/keys

Would you rather use free models on your own computer? See *Run models on this computer* near the end.

---

## Step 2. Choose your models

```bash
nexalware agentos models check
```

This finds the models your key can use, gives each one a short test, and saves the ones that pass.

Run it again whenever you add a new key.

---

## Step 3. Say hello

```bash
nexalware agentos chat "Hello"
```

If you get a reply, everything works.

---

## Step 4. Build your first agent

Create a file called `main.py`:

```python
from nexalware_agentos import Agent, toolbox

agent = Agent(
    instructions="You are a helpful assistant.",
    tools=[toolbox.computer],
)
agent.run()
```

Then run it:

```bash
python main.py
```

A conversation opens in your terminal. Ask it to do something, for example *"list the files in this folder"*.

Press **Enter** to send and **Shift+Enter** for a new line. In VS Code, Cursor or Windsurf, type `/terminal-setup` once to turn on Shift+Enter.

**One rule to remember:**

- `agent.run()`, left empty, lets you **talk** with your agent in the terminal.
- `agent.run("a task")`, with a message, does **one task** and gives back the answer. Use this in apps, websites, bots and scripts.

---

## Step 5. Give it your own tools

Any Python function can be a tool. Describe it in a few words inside the function, and the agent knows when to use it.

```python
from nexalware_agentos import Agent, ask_in_terminal, tool


@tool
def order_status(order_id: str) -> str:
    """Look up an order.

    Args:
        order_id: The order number, e.g. A-1042.
    """
    return "A-1042 ships tomorrow."


@tool(approval=True)
def refund(order_id: str) -> str:
    """Refund an order. A person must say yes first.

    Args:
        order_id: The order number.
    """
    return f"Refunded {order_id}."


agent = Agent(tools=[order_status, refund], approver=ask_in_terminal)
print(agent.run("Where is order A-1042?").text)
```

`approval=True` means the agent must ask a person before using that tool.

---

## Your agent is careful by default

- It works freely only inside this folder.
- It **asks you first** before it deletes anything, changes other folders, uses the internet from a command, or installs software.
- Deleted files go to `.nexalware/trash`, so you can get them back.
- It never opens your `.env` or acts as an administrator.

Want firm limits for every agent on this computer? Add this to `nexalware.toml`:

```toml
[tools.permissions]
agents_can_only_use = ["~/projects"]
```

---

## Commands, in the order you will use them

| When | Command | What it does |
|---|---|---|
| Once | `pip install nexalware-agentos` | Installs AgentOS |
| Once per project | `nexalware agentos init` | Sets up the folder (done) |
| After adding a key | `nexalware agentos models check` | Finds and tests your models |
| To check it works | `nexalware agentos chat "Hello"` | A quick hello |
| To try a task | `nexalware agentos run "your task"` | Runs an agent and shows its steps and cost |
| Any time | `nexalware agentos engine status` | Is the engine running? |
| When something is wrong | `nexalware agentos engine logs` | What the engine did |
| To review permissions | `nexalware agentos approvals list` | What agents may always do |
| To take one back | `nexalware agentos approvals forget 1` | Removes permission number 1 |
| To see what happened | `nexalware agentos actions list` | Every action that needed a yes |
| When you are done | `nexalware agentos engine stop` | Stops the engine |

---

## If something goes wrong

| You see | Do this |
|---|---|
| "No AI provider is set up yet" | Add a key to `.env` (Step 1) |
| "the engine is not running" | `nexalware agentos engine start` |
| A model fails or is missing | `nexalware agentos models check` |
| Anything else | `nexalware agentos engine logs` |

---

## Run models on this computer (optional, free)

```bash
nexalware agentos ollama install
nexalware agentos ollama pull qwen3:8b
```

Then add `OLLAMA_BASE_URL=http://127.0.0.1:11434/v1` to `.env` and run `nexalware agentos models check`.

Nothing is downloaded unless you run these commands yourself.

---

## Need more help?

- Full guide and examples: https://github.com/nexalware/nexalware-agentos
- Website: https://nexalware.com/agentos

Happy building!

*The Nexalware team*
