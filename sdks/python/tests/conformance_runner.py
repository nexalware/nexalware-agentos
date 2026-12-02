"""Conformance runner for the Python SDK: turns the suite's requests into SDK calls.

Run it through the suite: ``nexalware agentos conformance -- python tests/conformance_runner.py``.
The protocol is described in engine/conformance/README.md.
"""

from __future__ import annotations

import base64
import dataclasses
import json
import sys
from collections.abc import Callable
from typing import Any

from nexalware_agentos import Message, NexalwareError, audio, models
from nexalware_agentos._engine import sdk_version

Params = dict[str, Any]


def _chat_args(p: Params) -> dict[str, Any]:
    """Map runner chat params to SDK keyword arguments, keeping None apart from []."""
    args: dict[str, Any] = {
        "model": p["model"],
        "prompt": [Message(m["role"], m["text"]) for m in p["messages"]],
    }
    for name in ("system", "max_tokens", "temperature", "stop", "allow_downgrade"):
        if p.get(name) is not None:
            args[name] = p[name]
    if "fallback_models" in p:
        args["fallback_models"] = p["fallback_models"]
    return args


def _usage(usage: models.Usage | None) -> dict[str, int] | None:
    """Render token counts as the runner protocol does."""
    return dataclasses.asdict(usage) if usage is not None else None


def chat(p: Params) -> dict[str, Any]:
    """Run the chat action."""
    reply = models.chat(**_chat_args(p))
    return {
        "text": reply.text,
        "model": reply.model,
        "provider": reply.provider,
        "finish_reason": reply.finish_reason,
        "usage": _usage(reply.usage),
        "fallback": reply.fallback,
        "downgraded": reply.downgraded,
    }


def stream(p: Params) -> dict[str, Any]:
    """Run the stream action, closing the stream after ``cancel_after_pieces`` pieces."""
    limit = p.get("cancel_after_pieces") or 0
    pieces: list[str] = []
    cancelled = False
    with models.stream(**_chat_args(p)) as s:
        for piece in s:
            pieces.append(piece)
            if limit and len(pieces) >= limit:
                cancelled = True
                break
    return {
        "pieces": pieces,
        "text": "".join(pieces),
        "model": s.model,
        "provider": s.provider,
        "finish_reason": s.finish_reason,
        "usage": _usage(s.usage),
        "fallback": s.fallback,
        "downgraded": s.downgraded,
        "cancelled": cancelled,
    }


def list_models(p: Params) -> dict[str, Any]:
    """Run the list_models action."""
    return {
        "models": [
            {"model": m.model, "kind": m.kind, "tier": m.tier, "usable": m.usable}
            for m in models.list_models()
        ]
    }


def transcribe(p: Params) -> dict[str, Any]:
    """Run the transcribe action."""
    t = audio.transcribe(
        base64.b64decode(p["audio_base64"], validate=True),
        media_type=p["media_type"],
        model=p.get("model") or "nexalware/transcribe",
        language=p.get("language"),
    )
    return {
        "text": t.text,
        "language": t.language,
        "duration_seconds": t.duration_seconds,
        "model": t.model,
        "provider": t.provider,
        "fallback": t.fallback,
    }


def speak(p: Params) -> dict[str, Any]:
    """Run the speak action."""
    args = {name: p[name] for name in ("voice", "format", "model") if p.get(name)}
    s = audio.speak(p["text"], **args)
    return {
        "audio_base64": base64.b64encode(s.audio).decode(),
        "media_type": s.media_type,
        "voice": s.voice,
        "model": s.model,
        "provider": s.provider,
        "fallback": s.fallback,
    }


ACTIONS: dict[str, Callable[[Params], dict[str, Any]]] = {
    "chat": chat,
    "stream": stream,
    "list_models": list_models,
    "transcribe": transcribe,
    "speak": speak,
}


def answer(request: dict[str, Any]) -> dict[str, Any]:
    """Answer one request with a result or an error."""
    action, params = request.get("action"), request.get("params") or {}
    if action == "describe":
        result = {"sdk": "python", "version": sdk_version(), "actions": list(ACTIONS)}
        return {"id": request["id"], "result": result}
    handler = ACTIONS.get(action or "")
    if handler is None:
        error = {"code": "unsupported_action", "message": f"{action} is not implemented"}
        return {"id": request["id"], "error": error}
    try:
        return {"id": request["id"], "result": handler(params)}
    except NexalwareError as e:
        return {"id": request["id"], "error": {"code": e.code, "message": str(e)}}


def main() -> None:
    """Serve requests from standard input until it closes."""
    for line in sys.stdin:
        if line.strip():
            sys.stdout.write(json.dumps(answer(json.loads(line))) + "\n")
            sys.stdout.flush()


if __name__ == "__main__":
    main()
