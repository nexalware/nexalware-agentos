"""The outside tools: GitHub and Slack, through their own MCP servers on the internet.

Both are servers on the internet (``url=``), so nothing is installed on this computer. The
first time the assistant uses one, the person signs in with their own GitHub or Slack account
in the browser (see ``sign_in.py``); the engine keeps that sign-in, encrypted, and renews it.

GitHub and Slack do not let apps register themselves, so you register one app with each, once,
and put its id and secret in ``.env`` (the README has the steps). ``sign_in_permissions`` is
all the person is asked to allow.

``each_user_has_own_account=False`` because this assistant is for one person, on their own
computer. An app for many people leaves it out, so each person uses their own account.

Every tool asks before it runs, except those in ``run_without_asking``: here, GitHub tools that
only read. Every Slack tool asks. To see every tool a server offers after signing in, run
``nexalware agentos mcp tools github``, or call ``servers.github.tools()``.
"""

import settings

from nexalware_agentos import MCP

github = MCP(
    "github",
    url=settings.GITHUB_MCP_URL,
    each_user_has_own_account=False,
    run_without_asking=[
        "get_me",
        "list_commits",
        "get_commit",
        "list_pull_requests",
        "get_pull_request",
        "list_releases",
        "get_latest_release",
    ],
    never_use_these_tools=[
        "delete_file",
        "merge_pull_request",
    ],
    sign_in_app_id="GITHUB_APP_ID",
    sign_in_app_secret="GITHUB_APP_SECRET",
    sign_in_permissions=["repo"],
)

slack = MCP(
    "slack",
    url=settings.SLACK_MCP_URL,
    each_user_has_own_account=False,
    sign_in_app_id="SLACK_APP_ID",
    sign_in_app_secret="SLACK_APP_SECRET",
    sign_in_permissions=["channels:read", "channels:history", "chat:write"],
)

ALL = [github, slack]
