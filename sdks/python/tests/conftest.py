from __future__ import annotations

import base64
import json
import os
import shutil
import socket
import subprocess
import threading
from collections.abc import Iterator
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import ClassVar

import pytest

from nexalware_agentos import Engine
from nexalware_agentos._engine import binary

SPEECH_BYTES = 5 << 20


class FakeOpenAI(BaseHTTPRequestHandler):
    last_body: ClassVar[dict[str, object]] = {}
    last_upload: ClassVar[bytes] = b""

    def do_POST(self) -> None:
        raw = self.rfile.read(int(self.headers["Content-Length"]))
        if self.path.endswith("/audio/transcriptions"):
            FakeOpenAI.last_upload = raw
            self._send("application/json", b'{"text":" hi there ","language":"en","duration":1.25}')
            return
        body = json.loads(raw)
        FakeOpenAI.last_body = body
        if self.path.endswith("/audio/speech"):
            if body.get("input") == "slow down":
                self.send_response(429)
                self.send_header("Retry-After", "30")
                self.send_header("Content-Length", "0")
                self.end_headers()
                return
            self._send("audio/wav", b"RIFF\x00\x00\x00\x00WAVE" + bytes(SPEECH_BYTES))
            return
        if body.get("tools"):
            self._agent(body)
            return
        words = ["Hello", " from", " the", " fake"]
        if body.get("stream"):
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            chunks: list[dict[str, object]] = [
                {"choices": [{"delta": {"content": w}}]} for w in words
            ]
            chunks.append({"choices": [{"delta": {}, "finish_reason": "stop"}]})
            chunks.append({"choices": [], "usage": {"prompt_tokens": 7, "completion_tokens": 4}})
            for chunk in chunks:
                self.wfile.write(f"data: {json.dumps(chunk)}\n\n".encode())
            self.wfile.write(b"data: [DONE]\n\n")
            return
        reply = {
            "id": "fake-1",
            "model": "echo-2026",
            "choices": [
                {
                    "message": {"role": "assistant", "content": "".join(words)},
                    "finish_reason": "stop",
                }
            ],
            "usage": {"prompt_tokens": 7, "completion_tokens": 4},
        }
        data = json.dumps(reply).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def _agent(self, body: dict[str, object]) -> None:
        """Play an agent's model: "call: [[tool, args]]" asks for tools; results are echoed."""
        messages = body["messages"]
        assert isinstance(messages, list)
        last = messages[-1]
        calls: list[dict[str, object]] = []
        if last["role"] == "tool":
            results: list[str] = []
            for m in reversed(messages):
                if m["role"] != "tool":
                    break
                results.insert(0, _content(m))
            text = "Got: " + " | ".join(results)
        elif _content(last).startswith("call:"):
            text = "Let me check."
            for i, (name, args) in enumerate(json.loads(_content(last)[5:])):
                calls.append(
                    {
                        "id": f"call-{i}",
                        "type": "function",
                        "function": {"name": name, "arguments": json.dumps(args)},
                    }
                )
        else:
            text = "You said: " + _content(last)
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        chunks: list[dict[str, object]] = [{"choices": [{"delta": {"content": text}}]}]
        for i, call in enumerate(calls):
            chunks.append({"choices": [{"delta": {"tool_calls": [{"index": i, **call}]}}]})
        finish = "tool_calls" if calls else "stop"
        chunks.append({"choices": [{"delta": {}, "finish_reason": finish}]})
        chunks.append({"choices": [], "usage": {"prompt_tokens": 10, "completion_tokens": 5}})
        for chunk in chunks:
            self.wfile.write(f"data: {json.dumps(chunk)}\n\n".encode())
        self.wfile.write(b"data: [DONE]\n\n")

    def _send(self, content_type: str, data: bytes) -> None:
        self.send_response(200)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, format: str, *args: object) -> None:
        pass


def _content(message: dict[str, object]) -> str:
    """Return a message's text, whether sent as a string or as parts."""
    content = message.get("content") or ""
    if isinstance(content, str):
        return content
    assert isinstance(content, list)
    return "".join(str(part.get("text", "")) for part in content)


def free_port() -> int:
    """Return a port on this computer that nobody uses now."""
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        port: int = s.getsockname()[1]
        return port


ENGINE_SOURCE = Path(__file__).resolve().parents[3] / "engine"
"""The engine's Go source, where the test tool driver is built from."""


def tool_driver(folder: Path) -> str:
    """Build the engine's test tool driver, made with the Go driver kit, and return its path.

    Returns:
        The program's path, or an empty string when Go is not installed.
    """
    go = shutil.which("go")
    if go is None:
        return ""
    program = folder / ("weather.exe" if os.name == "nt" else "weather")
    subprocess.run(
        [
            go,
            "build",
            "-o",
            str(program),
            "github.com/nexalware/nexalware-agentos/engine/internal/driverhost/testtooldriver",
        ],
        cwd=ENGINE_SOURCE,
        check=True,
        capture_output=True,
    )
    return str(program)


@pytest.fixture(scope="session")
def engine(tmp_path_factory: pytest.TempPathFactory) -> Iterator[Engine]:
    project = tmp_path_factory.mktemp("project")
    weather = tool_driver(project)
    drivers = (
        f'[drivers.weather]\nkind = "tool"\ncommand = [{json.dumps(weather)}]\n' if weather else ""
    )
    server = ThreadingHTTPServer(("127.0.0.1", 0), FakeOpenAI)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    (project / "nexalware.toml").write_text(
        "[models.providers.fake]\n"
        'kind = "openai_compatible"\n'
        f'base_url = "http://127.0.0.1:{server.server_port}/v1"\n'
        'api_key_env = "FAKE_KEY"\n'
        "[models.voices.host]\n"
        'use = [{ voice = "shimmer", model = "fake/tts-hd" }, { voice = "nova" }]\n'
        "[tools.mcp]\n"
        f'sign_in_return_address = "http://127.0.0.1:{free_port()}/signed-in"\n' + drivers
    )
    key = base64.b64encode(os.urandom(32)).decode()
    (project / ".env").write_text(f"FAKE_KEY=test\nNEXALWARE_SECRETS_KEY={key}\n")
    previous = Path.cwd()
    os.chdir(project)
    connection = Engine()
    try:
        yield connection
    finally:
        connection.close()
        subprocess.run(
            [binary("nexalware"), "agentos", "engine", "stop"], capture_output=True, check=False
        )
        os.chdir(previous)
        server.shutdown()
