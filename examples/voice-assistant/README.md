# Alisa: a voice assistant that can see

Talk to Alisa or type to her, and she answers in voice, in text, or both. Show her a picture, or your screen, and she tells you what she sees. About 300 lines of Python on top of AgentOS.

## What it shows

| AgentOS feature | Used for |
|---|---|
| `audio.transcribe` | Turning what you said into text (Whisper on Groq) |
| `models.chat` with `nexalware/standard` | The answer, with automatic fallback to another model if one fails |
| `audio.speak` | Alisa's voice (Orpheus on Groq) |
| `Message(..., images=[...])` | Pictures you drop into the terminal, and screenshots |
| Conversation history | Follow-up questions keep their context |

On top of that, the example adds:
- **Speech detection** with [Silero VAD](https://github.com/snakers4/silero-vad) (2 MB, MIT). It knows when you stop talking even with a fan or traffic in the background. Press Enter to send early.
- **An identity.** Alisa introduces herself and stays in character. Edit `IDENTITY` in `agent.py` to change her personality.

## Run it

You need Python 3.10 to 3.14, a microphone, speakers and a [Groq API key](https://console.groq.com/keys).

```bash
cd examples/voice-assistant
python -m venv venv
source venv/bin/activate            # Windows: venv\Scripts\activate
pip install -r requirements.txt

curl -L --create-dirs -o models/silero_vad.onnx \
  https://raw.githubusercontent.com/snakers4/silero-vad/master/src/silero_vad/data/silero_vad.onnx

nexalware agentos init              # creates .env and starts the engine
```

Put your key in `.env` as `GROQ_API_KEY=...`, then:

```bash
python agent.py                     # asks: 1) voice  2) text  3) both
python agent.py --reply voice
```

Talk, and Alisa answers when you pause. Or type a message and press Enter. You can mix both in one conversation. Say or type "goodbye", or press Ctrl+C, to stop.

**Show her a picture:** drag one or more image files (PNG, JPEG, GIF or WebP) into the terminal. Type your question after them and press Enter, or press Enter and ask out loud: "What's in this photo?" or "Which of these two looks better?"

**Show her your screen:** say or type "look at my screen". On macOS she takes a screenshot and sends it with your question. The screenshot goes to the AI provider like any other image, so close anything private first. The first time, macOS asks to allow screen recording for your terminal or editor.

The first time, your system may ask for permission to use the microphone. On macOS, allow it for your terminal or editor.

## When something goes wrong

The person talking to Alisa only ever sees plain messages, such as "I can't speak right now, so here is my answer in text." The technical reason (a provider's rate limit, a missing key, how long to wait) goes to `alisa.log` in this folder, for you as the owner.

## Settings

All in the top of `agent.py`:

| Setting | Default | Change it to |
|---|---|---|
| `VOICE` | Groq's `diana`, then OpenAI's `nova` | Any voices from `nexalware agentos voices`, in the order you want them tried. Listen first with `python -c "from nexalware_agentos import audio; audio.preview('hannah').play()"` |
| `CHAT_MODEL` | `nexalware/standard` | `nexalware/frontier`, or a model such as `anthropic/claude-sonnet-5-5` |
| `SILENCE_SECONDS` | `0.8` | Higher if Alisa answers before you finish |
| `GREETING`, `IDENTITY` | | Her first words and her personality |
