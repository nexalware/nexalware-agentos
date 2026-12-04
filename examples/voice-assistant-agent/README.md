# Alisa, the agent: a voice assistant that can look things up and act

The [first Alisa](../voice-assistant) could talk and see. This one is the same Alisa rebuilt as an AgentOS agent, so she can also do things: search the web, read pages, tell the time anywhere, look at your screen, open links and apps, use the clipboard, show notifications and set reminders. She remembers you between visits, and asks before anything that touches your screen, apps or clipboard.

```
You:    "What's the time in Tokyo right now?"
Alisa:  "It's 22:56 on Friday in Tokyo."
You:    "Remind me in 2 minutes to stretch."
Alisa:  "Got it. I'll remind you in two minutes to stretch."
You:    "Look at my screen. What's this error?"
Alisa:  "May I take a picture of your screen? Say or type yes or no."
You:    "Yes."
Alisa:  "It says the port is already in use. Something else is running on 8080."
           ... two minutes later ...
Alisa:  "A reminder: time to stretch."
```

## What it shows

| AgentOS feature | Used for |
|---|---|
| `Agent(...)` | Alisa decides which tools to use, and when, to answer you |
| `toolbox.web_search`, `toolbox.web_fetch` | Looking things up and reading pages |
| `toolbox.clock` | The date and time, here or anywhere |
| `toolbox.screenshot` | "Look at my screen", on macOS, Windows and Linux; asks first, every time |
| `toolbox.open`, `toolbox.clipboard`, `toolbox.notify` | Opening links and apps, the clipboard, notifications |
| A plain Python function as a tool | `set_reminder`: AgentOS turns its docstring into the tool's description |
| `run(..., images=[...])` | Pictures you drop into the terminal; the engine picks a model that can see |
| `memory=True` and `forget()` | She remembers your conversations; say "forget everything" to clear them |
| `approver=` | Asking you before acting, by voice or by typing |
| `notifier=` | Showing what she does; saying aloud anything you must do, e.g. allow screen recording |
| `max_cost_usd=` | No answer may cost more than 10 cents |
| `audio.transcribe`, `audio.speak` | Hearing you, and her voice |

## The files

| File | What it does |
|---|---|
| `main.py` | The conversation: listen, think, act, answer |
| `brain.py` | The agent: who she is, her tools and how she asks before acting |
| `voice.py` | The microphone, typed messages, dropped pictures and her voice |
| `settings.py` | Her name, voice, model, memory and limits |

## Run it

You need Python 3.10 or newer, a microphone and speakers.

**Step 1.** Install:

```bash
cd examples/voice-assistant-agent
python -m venv venv
source venv/bin/activate            # Windows: venv\Scripts\activate
pip install -r requirements.txt
nexalware agentos init              # creates .env and starts the engine
```

**Step 2.** Download the speech detection model (2 MB), once:

```bash
curl -L --create-dirs -o models/silero_vad.onnx \
  https://raw.githubusercontent.com/snakers4/silero-vad/master/src/silero_vad/data/silero_vad.onnx
```

**Step 3.** Put your [Groq API key](https://console.groq.com/keys) in `.env` as `GROQ_API_KEY=...`. It is enough for hearing, thinking and speaking. For web search, add `ANTHROPIC_API_KEY=...` too (Claude searches the web itself), or run a free search engine on this computer with `nexalware agentos searxng install` (needs Docker).

**Step 4.** Start her:

```bash
python main.py                      # asks: 1) voice  2) text  3) both
python main.py --reply voice
```

Talk, and she answers when you pause. Or type a message and press Enter. You can mix both in one conversation.

- **Show her a picture:** drag image files (PNG, JPEG, GIF or WebP) into the terminal, then ask about them.
- **Show her your screen:** say "look at my screen". She asks first. The first time, your computer may ask you to allow screen recording for your terminal or editor; she tells you how.
- **Clear her memory:** say "forget everything".
- **Stop:** say "goodbye", or press Ctrl+C.

The first time, your system may ask for permission to use the microphone. On macOS, allow it for your terminal or editor.

## What she can and cannot do

She can only use the tools in `brain.py`. She cannot run commands, change your files, read your email or buy anything. Taking a picture of your screen, opening something and using the clipboard ask you first, every time; if you say nothing, the answer is no.

A screenshot goes to the AI provider like any other picture, so close anything private before saying yes.

Reminders last while she is running. They come back the next time she is waiting for you.

## When something goes wrong

The person talking to Alisa only ever sees plain messages, such as "I can't speak right now, so here it is in text." The technical reason (a provider's rate limit, a missing key) goes to `alisa.log` in this folder, for you as the owner.

## Make her yours

All in `settings.py`:

| Setting | Default | Change it to |
|---|---|---|
| `NAME`, `GREETING` | Alisa | Any name and first words; her personality is `IDENTITY` in `brain.py` |
| `MODEL` | `nexalware/agent` | A model such as `anthropic/claude-sonnet-5-5` |
| `VOICE` | Groq's `diana`, then OpenAI's `nova` | Any voices from `nexalware agentos voices`, in the order you want them tried |
| `MEMORY_THREAD` | `alisa` | Another name gives her a fresh memory |
| `MOST_COST_PER_ANSWER_USD` | `0.10` | Higher for long research, lower to save |
| `SILENCE_SECONDS` | `0.8` | Higher if she answers before you finish |

To give her more abilities, add tools to the list in `build_agent` in `brain.py`: another toolbox tool, a Python function, an MCP server or a tool driver.
