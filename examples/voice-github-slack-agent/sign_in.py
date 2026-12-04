"""Signing in to GitHub and Slack: the first time, the person signs in with their own account.

The engine runs the standard MCP sign-in (OAuth). When a server needs it, the engine gives a
link; this opens it in the browser and tells the person out loud. The engine waits until they
have signed in, keeps the sign-in encrypted on this computer, and renews it, so they are asked
only once per account.
"""

from __future__ import annotations

import webbrowser
from collections.abc import Callable

from mouth import Mouth

from nexalware_agentos import SignInRequest


def sign_in_in_browser(mouth: Mouth) -> Callable[[SignInRequest], None]:
    """Make a sign-in helper that opens the sign-in page and explains it out loud.

    Args:
        mouth: The voice that explains.

    Returns:
        A helper for ``Agent(ask_to_sign_in=...)``.
    """

    def ask_to_sign_in(request: SignInRequest) -> None:
        opened = webbrowser.open(request.link)
        print(f"  sign in to {request.server}: {request.link}", flush=True)
        where = "I've opened the page in your browser" if opened else "the link is in the terminal"
        mouth.say(
            f"To use {request.server}, I need you to sign in with your "
            f"{request.server} account once. {where}. "
            "I'll carry on as soon as you've signed in."
        )

    return ask_to_sign_in
