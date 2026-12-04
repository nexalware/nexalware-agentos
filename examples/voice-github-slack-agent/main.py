"""Start the voice assistant: check that everything is ready, then listen for its name.

Run it with ``python main.py``. Every problem found before starting is explained in plain
steps; nothing is downloaded or installed by this program.
"""

from __future__ import annotations

import logging
import sys

import servers
import settings
from assistant import Assistant

MODEL_STEPS = f"""The small speech model that listens for "agent" is missing.

  1. Download https://alphacephei.com/vosk/models/vosk-model-small-en-us-0.15.zip (about 40 MB)
  2. Unzip it into the "models" folder here, so this folder exists:
     {settings.WAKE_MODEL}
  3. Run python main.py again"""

FOLDER_STEPS = f"""The project folder {settings.PROJECT_FOLDER} does not exist.

  1. Open settings.py in this folder
  2. Set PROJECT_FOLDER to the folder of the project you want pushed
  3. Run python main.py again"""


def ready() -> bool:
    """Check the speech model, the project folder and the MCP servers, and explain what is missing.

    Returns:
        True when the assistant can start.
    """
    if not settings.WAKE_MODEL.is_dir():
        print(MODEL_STEPS)
        return False
    if not settings.PROJECT_FOLDER.is_dir():
        print(FOLDER_STEPS)
        return False
    problems = [problem for server in servers.ALL for problem in server.check()]
    for problem in problems:
        print(f"\n{problem}")
    return not problems


def main() -> int:
    """Run the assistant until the person says goodbye or presses Ctrl+C.

    Returns:
        The exit code: 0 when it stopped normally, 1 when something was missing.
    """
    logging.basicConfig(
        filename=settings.LOG_FILE,
        level=logging.INFO,
        format="%(asctime)s %(levelname)s %(name)s: %(message)s",
    )
    if not ready():
        return 1
    try:
        Assistant().run()
    except KeyboardInterrupt:
        print("\nGoodbye.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
