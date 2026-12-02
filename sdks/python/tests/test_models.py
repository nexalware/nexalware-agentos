from __future__ import annotations

from pathlib import Path

import pytest
from conftest import FakeOpenAI

from nexalware_agentos import Engine, Message, NexalwareError, models


def test_first_call_starts_the_engine(engine: Engine) -> None:
    models.list_models(engine=engine)

    assert Path(".nexalware/engine.pid").is_file()


def test_chat_returns_text_model_and_usage(engine: Engine) -> None:
    reply = models.chat("fake/echo", "Hi", system="Be brief.", max_tokens=50, engine=engine)

    assert reply.text == "Hello from the fake"
    assert (reply.model, reply.provider, reply.finish_reason) == ("fake/echo", "fake", "stop")
    assert (reply.usage.input_tokens, reply.usage.output_tokens) == (7, 4)
    assert not reply.fallback
    sent = FakeOpenAI.last_body
    assert sent["max_tokens"] == 50
    assert sent["messages"] == [
        {"role": "system", "content": "Be brief."},
        {"role": "user", "content": "Hi"},
    ]


def test_conversation_history_is_sent_in_order(engine: Engine) -> None:
    history = [
        Message("user", "My name is Ada."),
        Message("assistant", "Hi Ada."),
        Message("user", "What is my name?"),
    ]

    models.chat("fake/echo", history, engine=engine)

    sent = FakeOpenAI.last_body["messages"]
    assert isinstance(sent, list)
    assert [m["content"] for m in sent] == ["My name is Ada.", "Hi Ada.", "What is my name?"]


def test_stream_yields_text_then_usage(engine: Engine) -> None:
    with models.stream("fake/echo", "Hi", engine=engine) as reply:
        pieces = list(reply)

    assert pieces == ["Hello", " from", " the", " fake"]
    assert (reply.model, reply.provider, reply.text) == ("fake/echo", "fake", "Hello from the fake")
    assert reply.finish_reason == "stop"
    assert reply.usage is not None and reply.usage.output_tokens == 4


def test_unknown_tier_raises_its_code(engine: Engine) -> None:
    with pytest.raises(NexalwareError) as raised:
        models.chat("nexalware/genius", "Hi", engine=engine)

    assert raised.value.code == "model_not_found"
    assert "nexalware/standard" in str(raised.value)


def test_list_models_marks_unconfigured_providers(engine: Engine) -> None:
    listed = models.list_models(engine=engine)

    tiers = {m.tier for m in listed}
    assert {"frontier", "standard", "small"} <= tiers
    assert not any(m.usable for m in listed if m.model.startswith("anthropic/"))


def test_explicit_address_is_never_started() -> None:
    remote = Engine(address="tcp:127.0.0.1:1")

    with pytest.raises(NexalwareError) as raised:
        models.list_models(engine=remote)

    assert raised.value.code == "engine_unavailable"
