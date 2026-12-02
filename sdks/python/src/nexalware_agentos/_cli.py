"""The ``nexalware`` command installed with the SDK, which runs the bundled CLI."""

from __future__ import annotations

import os
import subprocess
import sys

from nexalware_agentos._engine import binary
from nexalware_agentos.errors import NexalwareError


def main() -> None:
    """Run the bundled ``nexalware`` program with this process's arguments."""
    try:
        program = binary("nexalware")
    except NexalwareError as error:
        sys.exit(str(error))
    if sys.platform == "win32":
        sys.exit(subprocess.call([program, *sys.argv[1:]]))
    os.execv(program, [program, *sys.argv[1:]])
