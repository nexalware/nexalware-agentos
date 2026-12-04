package main

import (
	"errors"
	"io/fs"
	"os"
)

// guidePath is the guide nexalware agentos init writes beside .env and nexalware.toml.
const guidePath = "AGENTOS.md"

// guideText is the project's guide to Nexalware AgentOS: what init made, and every next step.
const guideText = "# Nexalware AgentOS in this project\n" + `
` + "`nexalware agentos init`" + ` set up this folder. This guide explains what it made and how to build with it, step by step.
It is yours: change it or delete it. Running init again never overwrites it.

## What init made

| File | What it is | Share it? |
|---|---|---|
| ` + "`.env`" + ` | Your API keys and other secrets | **Never.** It is in ` + "`.gitignore`" + ` |
| ` + "`nexalware.toml`" + ` | How the engine behaves: models, timeouts, memory, tool permissions | Yes, commit it so your team shares it |
| ` + "`.nexalware/`" + ` | The engine's own files: its socket, logs and database | No, it is in ` + "`.gitignore`" + ` |
| ` + "`AGENTOS.md`" + ` | This guide | Up to you |

Every line in ` + "`nexalware.toml`" + ` starts commented out at its default. Change only what you need; the engine picks up changes without a restart.

## Step 1: Add a model provider

Open ` + "`.env`" + ` and fill in at least one key. One provider is enough to start:

` + "```" + `
GROQ_API_KEY=...         # https://console.groq.com/keys (free tier)
OPENAI_API_KEY=...       # https://platform.openai.com/api-keys
ANTHROPIC_API_KEY=...    # https://console.anthropic.com/settings/keys
` + "```" + `

Or use free models on this computer with Ollama: run ` + "`nexalware agentos ollama install`" + `, set ` + "`OLLAMA_BASE_URL=http://127.0.0.1:11434/v1`" + ` in ` + "`.env`" + `, then download a model that can use tools: ` + "`nexalware agentos ollama pull qwen3:8b`" + `. Nothing downloads unless you ask.

## Step 2: Choose your models

` + "```bash" + `
nexalware agentos models check
` + "```" + `

It asks each provider which models it offers today, tries new ones on two short practice tasks (using a tool, and running commands on a pretend computer), and adds your choices to ` + "`nexalware.toml`" + `. Run it again whenever you add a key, download a local model, or a provider changes its models. If a provider removes a model, the engine skips it and tells you in its log to run this command.

## Step 3: Say hello

` + "```bash" + `
nexalware agentos chat "Hello"
nexalware agentos run "Plan a three-day trip to Lagos and keep it under 200 words"
` + "```" + `

` + "`run`" + ` starts an agent: you see its helpers as they work, its answer, and what it cost.

## Step 4: Build with Python

` + "```bash" + `
pip install nexalware-agentos
` + "```" + `

A model call:

` + "```python" + `
from nexalware_agentos import models

print(models.chat("nexalware/small", "Hello!").text)
` + "```" + `

Model names like ` + "`nexalware/small`" + `, ` + "`nexalware/standard`" + ` and ` + "`nexalware/frontier`" + ` pick the best model you have at that level, and fall back to another if one fails. You can also name a model, e.g. ` + "`groq/openai/gpt-oss-120b`" + `.

## Step 5: Make an agent

An agent is a model that uses your tools until it can answer. Any function becomes a tool with ` + "`@tool`" + `: its type hints and docstring tell the model how to call it.

` + "```python" + `
from nexalware_agentos import Agent, ask_in_terminal, tool, toolbox


@tool
def order_status(order_id: str) -> str:
    """Look up an order.

    Args:
        order_id: The order's number, e.g. A-1042.
    """
    return "A-1042 ships tomorrow."


@tool(approval=True)
def refund(order_id: str, reason: str) -> str:
    """Refund an order. Asks a person first.

    Args:
        order_id: The order's number.
        reason: Why, in a few words.
    """
    return f"Refunded {order_id}."


agent = Agent(
    instructions="You help customers of our shop. Be brief and kind.",
    tools=[order_status, refund, toolbox.web_fetch, toolbox.clock],
    approver=ask_in_terminal,
)
print(agent.run("Where is order A-1042?").text)
` + "```" + `

- **Your own tools:** any function, with ` + "`@tool`" + `. Add ` + "`approval=True`" + ` to ask a person first.
- **Ready-made tools** in ` + "`toolbox`" + `: ` + "`toolbox.computer`" + ` lets the agent use this computer like a person at a terminal: run commands, read and change files, read web pages, check the time. It can also take screenshots, record the screen, use the clipboard, the mouse and the keyboard, open files, links and apps, and show notifications, asking you first where it matters. It can also search the web and read web pages, PDFs and whole documentation sites. You see every file it makes, changes or deletes, and every command it runs, as it happens. Leave parts out with ` + "`toolbox.computer(never_use_these_tools=[\"clipboard\"])`" + `. ` + "`toolbox.terminal`" + `, ` + "`toolbox.files`" + `, ` + "`toolbox.screenshot`" + `, ` + "`toolbox.clipboard`" + `, ` + "`toolbox.open`" + `, ` + "`toolbox.notify`" + `, ` + "`toolbox.web_search`" + `, ` + "`toolbox.web_fetch`" + `, ` + "`toolbox.read_site`" + `, ` + "`toolbox.clock`" + `, ` + "`toolbox.record_screen`" + ` and ` + "`toolbox.mouse_and_keyboard`" + ` give one part each.
- **Approvals:** ` + "`ask_in_terminal`" + ` says what the agent wants to do and shows the exact call. Answer yes once, yes for the rest of the task, no, or no for the rest of the task. For changing or deleting files in a folder, you can also type ` + "`always`" + `: that agent stops asking about it in later tasks too. A no is remembered for the whole task.
- **Big tasks:** the agent can split them among helpers that work at the same time. You see each one start and finish.

## Step 6: Remember conversations

` + "```python" + `
from nexalware_agentos import Agent

agent = Agent(instructions="You are a friendly travel helper.", memory=True)
agent.run("My name is Ada and I love beaches.", thread="chat-123")
print(agent.run("What do I love?", thread="chat-123").text)
agent.forget("chat-123")    # delete that conversation
` + "```" + `

Each ` + "`thread`" + ` is one conversation, kept in ` + "`.nexalware/agentos.db`" + ` (see ` + "`[memory]`" + ` in ` + "`nexalware.toml`" + `).

## Using this computer, safely

` + "```python" + `
from nexalware_agentos import Agent, ask_in_terminal, toolbox

agent = Agent(instructions="You help me with this project.", tools=[toolbox.computer], approver=ask_in_terminal)
print(agent.run("Run the tests, fix what fails, and delete old log files").text)
` + "```" + `

The agent is told which computer it is on and starts in the folder your program runs in. It writes its own commands and works there freely. It asks you first before it:

- deletes anything (deleted files go to ` + "`.nexalware/trash`" + `, so you can restore them)
- changes files in any other folder (say yes for the rest of the task, or always, and it stops asking about that folder)
- uses the internet from a command, or installs software
- opens files that hold keys or passwords, such as ` + "`.env`" + `

It never changes this project's ` + "`.nexalware`" + `, ` + "`nexalware.toml`" + ` or ` + "`.env`" + `, and never acts as an administrator: for ` + "`sudo`" + ` it shows you the command to run yourself. Every command runs in a sandbox that enforces these rules: macOS's own and bubblewrap on Linux (if it is missing, the agent offers to install it; your computer asks for your password in its own window, and the agent never sees it). On Windows the sandbox does not work yet, so there, as anywhere no sandbox works, every command asks first. If a tool needs a program that is missing, the agent asks you and installs it, or gives you simple steps and checks again when you say you are done. Once the agent has read the web, changes in this folder ask first too, and so does anything you allowed before, even with "always". If macOS shows its own window, such as *"Terminal wants to control Safari"*, you answer it: the agent waits, and you are told which window to look for. If your agent runs somewhere else, such as a website or chat app, pass ` + "`Agent(notifier=...)`" + ` a function that sends the message there. If you say no, the agent stops trying, opens System Settings at the right place for you, and tells you what to turn on. Want it to ask about everything? Use ` + "`toolbox.computer(ask=\"everything\")`" + `.

It can only use your home folder and this project's folder. To choose the folders yourself: ` + "`toolbox.computer(can_only_use=[\"~/projects\"])`" + `.

Web search needs no paid search service. If one of your models can search the web (an Anthropic key gives Claude's, about 1 US cent a search), the agent uses it, and the cost is added to the run's. Otherwise you can run your own free, private search engine, SearXNG, with Docker: install Docker Desktop from https://www.docker.com/products/docker-desktop, open it, wait until it says it is running, then run this in your project folder (it downloads about 200 MB once):

` + "```bash" + `
nexalware agentos searxng install
` + "```" + `

See what agents may always do, and take it back:

` + "```bash" + `
nexalware agentos approvals list
nexalware agentos approvals forget 1
` + "```" + `

Two optional lines in ` + "`nexalware.toml`" + ` give you, the person who runs this computer, the last word over every agent:

` + "```toml" + `
[tools.permissions]
never = ["commands"]                   # no agent may run commands here
agents_can_only_use = ["~/projects"]   # agents can never work outside these folders, even if someone says yes
` + "```" + `

Big jobs can be shared out: the agent can start helpers that work at the same time, in the same folder and under the same rules. Your answers count for all of them, and no two of them change the same file at once; their commands take turns.

Every action that needed approval, such as a payment, is kept in a permanent log:

` + "```bash" + `
nexalware agentos actions list
` + "```" + `

## The engine

The engine runs in the background and does the work for every SDK.

` + "```bash" + `
nexalware agentos engine status     # is it running, which providers are ready
nexalware agentos engine logs       # what it did, one line per call and per agent run
nexalware agentos engine restart
nexalware agentos engine stop
nexalware agentos models            # every model and whether it can be used now
` + "```" + `

The log holds what each call and run cost, never your messages or tool arguments.

## When something goes wrong

| You see | What to do |
|---|---|
| "No AI provider is set up yet" | Add a key to ` + "`.env`" + ` (Step 1) |
| "the engine is not running" | ` + "`nexalware agentos engine start`" + ` |
| A model is missing or failing | ` + "`nexalware agentos models check`" + ` |
| A tool is refused | Check ` + "`never`" + ` in ` + "`[tools.permissions]`" + ` |
| A command says "Operation not permitted" | The sandbox stopped it from changing files outside its folder; the agent asks you before trying again |
| Anything else | ` + "`nexalware agentos engine logs`" + ` |

## Learn more

- Website: https://nexalware.com/agentos
- Code, examples and issues: https://github.com/nexalware/agentos
`

// writeGuide creates AGENTOS.md, and reports whether it did; an existing file is never changed.
func writeGuide(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := f.WriteString(guideText); err != nil {
		f.Close()
		return false, err
	}
	return true, f.Close()
}
