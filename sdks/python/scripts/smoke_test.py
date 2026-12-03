"""Check an installed wheel: its command runs and its bundled engine starts and answers."""

import os
import subprocess
import sys
import tempfile

from nexalware_agentos import models


def main() -> None:
    """Run the installed CLI, start the bundled engine through the SDK, then stop it."""
    os.chdir(tempfile.mkdtemp())
    subprocess.run(["nexalware", "agentos", "help"], check=True, stdout=subprocess.DEVNULL)
    try:
        listed = models.list_models()
        if not listed:
            sys.exit("the engine listed no models")
        print(f"bundled engine answered: {len(listed)} catalog models")
    finally:
        subprocess.run(["nexalware", "agentos", "engine", "stop"], check=False)


if __name__ == "__main__":
    main()
