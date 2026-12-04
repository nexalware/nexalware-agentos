"""A fake MCP server on the internet with its own sign-in service, for the sign-in tests."""

from __future__ import annotations

import base64
import hashlib
import json
import secrets
import threading
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any, ClassVar


class Hub(BaseHTTPRequestHandler):
    """Serves /mcp, which needs a token, and a sign-in service that lets apps register."""

    base: ClassVar[str] = ""
    codes: ClassVar[dict[str, dict[str, str]]] = {}
    tokens: ClassVar[dict[str, str]] = {}

    def do_GET(self) -> None:
        url = urllib.parse.urlsplit(self.path)
        if url.path == "/.well-known/oauth-protected-resource/mcp":
            self._json(
                {"resource": f"{self.base}/mcp", "authorization_servers": [f"{self.base}/auth"]}
            )
        elif url.path == "/.well-known/oauth-authorization-server/auth":
            self._json(
                {
                    "issuer": f"{self.base}/auth",
                    "authorization_endpoint": f"{self.base}/auth/authorize",
                    "token_endpoint": f"{self.base}/auth/token",
                    "registration_endpoint": f"{self.base}/auth/register",
                    "code_challenge_methods_supported": ["S256"],
                }
            )
        elif url.path == "/auth/authorize":
            q = dict(urllib.parse.parse_qsl(url.query))
            code = secrets.token_urlsafe(8)
            Hub.codes[code] = {"challenge": q["code_challenge"], "user": q.get("login", "ada")}
            back = (
                q["redirect_uri"]
                + "?"
                + urllib.parse.urlencode({"code": code, "state": q["state"]})
            )
            self.send_response(302)
            self.send_header("Location", back)
            self.end_headers()
        else:
            self._json({}, 404)

    def do_POST(self) -> None:
        raw = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        if self.path == "/auth/register":
            self._json({"client_id": "app-" + secrets.token_hex(4)}, 201)
            return
        if self.path == "/auth/token":
            form = dict(urllib.parse.parse_qsl(raw.decode()))
            grant = Hub.codes.pop(form.get("code", ""), None)
            digest = hashlib.sha256(form.get("code_verifier", "").encode()).digest()
            challenge = base64.urlsafe_b64encode(digest).rstrip(b"=").decode()
            if grant is None or grant["challenge"] != challenge:
                self._json({"error": "invalid_grant"}, 400)
                return
            token = secrets.token_urlsafe(12)
            Hub.tokens[token] = grant["user"]
            self._json({"access_token": token, "token_type": "Bearer", "expires_in": 3600})
            return
        user = Hub.tokens.get(self.headers.get("Authorization", "").removeprefix("Bearer "))
        if user is None:
            self.send_response(401)
            self.send_header(
                "WWW-Authenticate",
                f'Bearer resource_metadata="{self.base}/.well-known/oauth-protected-resource/mcp"',
            )
            self.send_header("Content-Length", "0")
            self.end_headers()
            return
        message = json.loads(raw)
        if "id" not in message:
            self._json({}, 202)
            return
        method = message["method"]
        result: Any = {}
        if method == "initialize":
            result = {
                "protocolVersion": "2025-06-18",
                "capabilities": {"tools": {}},
                "serverInfo": {"name": "hub"},
            }
        elif method == "tools/list":
            result = {
                "tools": [
                    {
                        "name": "whoami",
                        "description": "Who is signed in.",
                        "inputSchema": {"type": "object"},
                    }
                ]
            }
        elif method == "tools/call":
            result = {"content": [{"type": "text", "text": f"signed in as {user}"}]}
        self._json({"jsonrpc": "2.0", "id": message["id"], "result": result})

    def _json(self, body: object, status: int = 200) -> None:
        data = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, format: str, *args: object) -> None:
        pass


def start() -> tuple[str, ThreadingHTTPServer]:
    """Start the fake and return its MCP address."""
    server = ThreadingHTTPServer(("127.0.0.1", 0), Hub)
    Hub.base = f"http://127.0.0.1:{server.server_port}"
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return f"{Hub.base}/mcp", server
