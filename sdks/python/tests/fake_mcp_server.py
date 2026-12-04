"""A small MCP server for the tests: search, delete, where, token and broken."""

from __future__ import annotations

import json
import os
import sys

TOOLS = ["search", "delete", "where", "token", "broken"]


def answer(method: str, params: dict[str, object]) -> dict[str, object]:
    """Answer one request."""
    if method == "initialize":
        return {
            "protocolVersion": "2025-06-18",
            "capabilities": {"tools": {}},
            "serverInfo": {"name": "notes", "version": "1"},
        }
    if method == "tools/list":
        schema = {"type": "object", "properties": {"q": {"type": "string"}}}
        return {
            "tools": [
                {"name": n, "description": f"The {n} tool.", "inputSchema": schema} for n in TOOLS
            ]
        }
    if method == "tools/call":
        name, args = params["name"], params.get("arguments") or {}
        assert isinstance(args, dict)
        texts = {
            "search": f"found {args.get('q')}",
            "delete": f"deleted {args.get('q')}",
            "where": os.getcwd(),
            "token": os.environ.get("TOKEN", "none"),
        }
        if name == "broken":
            return {"content": [{"type": "text", "text": "the note is locked"}], "isError": True}
        result: dict[str, object] = {"content": [{"type": "text", "text": texts[str(name)]}]}
        if name == "search":
            result["structuredContent"] = {"hits": 1}
        return result
    return {}


def main() -> None:
    """Serve requests on standard input, one JSON message per line."""
    for line in sys.stdin:
        message = json.loads(line)
        if "id" not in message:
            continue
        reply = {
            "jsonrpc": "2.0",
            "id": message["id"],
            "result": answer(message["method"], message.get("params") or {}),
        }
        sys.stdout.write(json.dumps(reply) + "\n")
        sys.stdout.flush()


if __name__ == "__main__":
    main()
