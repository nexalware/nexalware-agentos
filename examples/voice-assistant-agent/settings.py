"""Settings for Alisa. Change these to make her yours.

Attributes:
    NAME: Her name, on screen and in her instructions.
    GREETING: Her first words.
    MODEL: The model she thinks with; ``None`` means ``nexalware/agent``, the models that are good
        at using tools. When you show her a picture, the engine picks one of them that can see.
    VOICE: The voices she speaks with, tried in order.
    MEMORY_THREAD: The conversation she remembers between visits; say "forget everything" to
        clear it.
    MOST_COST_PER_ANSWER_USD: The most one answer may cost; she stops before going over it.
    SILENCE_SECONDS: How long a pause ends what you are saying.
    LONGEST_TURN_SECONDS: The longest you may talk in one go.
    WAIT_FOR_ANSWER_SECONDS: How long she waits for a yes or no before taking it as a no.
    SPEECH_MODEL: The small speech detection model (Silero VAD) that hears when you stop talking.
    SPEECH_MODEL_URL: Where to download it.
    LOG_FILE: Where technical details go, for you as the owner; the person talking to her only
        sees plain words.
"""

from pathlib import Path

from nexalware_agentos import Voice

NAME = "Alisa"
GREETING = "Hi, I'm Alisa. What can I do for you?"

MODEL: str | None = None
VOICE = [
    Voice("diana", "groq/canopylabs/orpheus-v1-english"),
    Voice("nova", "openai/gpt-4o-mini-tts"),
]

MEMORY_THREAD = "alisa"
MOST_COST_PER_ANSWER_USD = 0.10

SILENCE_SECONDS = 0.8
LONGEST_TURN_SECONDS = 30
WAIT_FOR_ANSWER_SECONDS = 8

SPEECH_MODEL = Path(__file__).parent / "models" / "silero_vad.onnx"
SPEECH_MODEL_URL = "https://raw.githubusercontent.com/snakers4/silero-vad/master/src/silero_vad/data/silero_vad.onnx"
LOG_FILE = Path(__file__).parent / "alisa.log"
