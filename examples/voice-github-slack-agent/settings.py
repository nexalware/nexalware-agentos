"""Settings for the voice assistant. Change these to make it yours.

Attributes:
    NAME: What it is called on screen.
    WAKE_WORDS: The words that wake it; any of them works. Say "agent" to call it.
    PROJECT_FOLDER: The folder the agent starts in: the project it pushes to GitHub.
    SLACK_CHANNEL: Where community updates are posted.
    GITHUB_MCP_URL: GitHub's own MCP server on the internet; nothing to install.
    SLACK_MCP_URL: Slack's own MCP server on the internet; nothing to install.
    VOICE: The voices the assistant speaks with, tried in order.
    WAKE_MODEL: The small offline speech model that listens for the name on this computer.
    WAIT_FOR_COMMAND_SECONDS: How long to wait for the person to start talking after "Yes?".
    WAIT_FOR_ANSWER_SECONDS: How long to wait for a yes or no.
    LONGEST_COMMAND_SECONDS: The longest the person may talk in one go.
    LOG_FILE: Where technical details go, for the owner; the person only hears plain words.
"""

from pathlib import Path

from nexalware_agentos import Voice

NAME = "Agent"
WAKE_WORDS = ("agent",)

PROJECT_FOLDER = Path("~/projects/agentos").expanduser()
SLACK_CHANNEL = "#announcements"

GITHUB_MCP_URL = "https://api.githubcopilot.com/mcp/"
SLACK_MCP_URL = "https://mcp.slack.com/mcp"

VOICE = [
    Voice("diana", "groq/canopylabs/orpheus-v1-english"),
    Voice("nova", "openai/gpt-4o-mini-tts"),
]

WAKE_MODEL = Path(__file__).parent / "models" / "vosk-model-small-en-us-0.15"

WAIT_FOR_COMMAND_SECONDS = 8
WAIT_FOR_ANSWER_SECONDS = 6
LONGEST_COMMAND_SECONDS = 30

LOG_FILE = Path(__file__).parent / "assistant.log"
