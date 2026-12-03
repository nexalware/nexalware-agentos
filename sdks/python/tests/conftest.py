from __future__ import annotations

import json
import os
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

    def _send(self, content_type: str, data: bytes) -> None:
        self.send_response(200)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, format: str, *args: object) -> None:
        pass


@pytest.fixture(scope="session")
def engine(tmp_path_factory: pytest.TempPathFactory) -> Iterator[Engine]:
    project = tmp_path_factory.mktemp("project")
    server = ThreadingHTTPServer(("127.0.0.1", 0), FakeOpenAI)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    (project / "nexalware.toml").write_text(
        "[models.providers.fake]\n"
        'kind = "openai_compatible"\n'
        f'base_url = "http://127.0.0.1:{server.server_port}/v1"\n'
        'api_key_env = "FAKE_KEY"\n'
    )
    (project / ".env").write_text("FAKE_KEY=test\n")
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
