from __future__ import annotations

import json
from pathlib import Path

import pytest
from conftest import FakeOpenAI

from nexalware_agentos import Engine, Image, Labels, Message, NexalwareError, models, status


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


def test_explicit_address_is_never_started(caplog: pytest.LogCaptureFixture) -> None:
    remote = Engine(address="tcp:127.0.0.1:1")

    with pytest.raises(NexalwareError) as raised:
        models.list_models(engine=remote)

    assert raised.value.code == "engine_unavailable"
    assert str(raised.value).startswith(
        "I can't work right now because part of this app isn't running."
    )
    assert "127.0.0.1" not in str(raised.value)
    assert "nexalware agentos engine status" in raised.value.for_developer
    assert raised.value.for_developer in caplog.text


PNG = b"\x89PNG\r\n\x1a\n" + b"\x00\x00\x00\rIHDR" + (64).to_bytes(4, "big") * 2 + bytes(5)
JPEG = b"\xff\xd8\xff\xc0\x00\x11\x08" + (48).to_bytes(2, "big") * 2 + bytes(10)


def test_images_go_first_in_the_order_given(engine: Engine, tmp_path: Path) -> None:
    photo = tmp_path / "photo.JPG"
    photo.write_bytes(JPEG)

    models.chat(
        "fake/echo", [Message("user", "Compare these.", images=[PNG, photo])], engine=engine
    )

    content = FakeOpenAI.last_body["messages"][0]["content"]  # type: ignore[index]
    assert [part["type"] for part in content] == ["image_url", "image_url", "text"]
    assert content[0]["image_url"]["url"].startswith("data:image/png;base64,")
    assert content[1]["image_url"]["url"].startswith("data:image/jpeg;base64,")
    assert content[2]["text"] == "Compare these."


def test_image_without_text_is_allowed(engine: Engine) -> None:
    models.chat("fake/echo", [Message("user", "", images=[Image(PNG, "image/png")])], engine=engine)

    content = FakeOpenAI.last_body["messages"][0]["content"]  # type: ignore[index]
    assert [part["type"] for part in content] == ["image_url"]


def test_engine_refuses_bytes_that_are_not_the_named_type(engine: Engine) -> None:
    with pytest.raises(NexalwareError) as raised:
        models.chat(
            "fake/echo", [Message("user", "Hi", images=[Image(JPEG, "image/png")])], engine=engine
        )

    assert raised.value.code == "invalid_request"


def test_image_mistakes_fail_before_any_call(tmp_path: Path) -> None:
    notes = tmp_path / "notes.txt"
    notes.write_text("hi")

    with pytest.raises(ValueError, match="unknown image type"):
        models.chat("fake/echo", [Message("user", "Hi", images=[notes])])
    with pytest.raises(ValueError, match="not a PNG"):
        models.chat("fake/echo", [Message("user", "Hi", images=[b"hello"])])
    with pytest.raises(TypeError, match="must be a list"):
        models.chat("fake/echo", [Message("user", "Hi", images="photo.jpg")])


def test_reply_names_the_served_model(engine: Engine) -> None:
    reply = models.chat("fake/echo", "Hi", engine=engine)

    assert reply.served_model == "echo-2026"


def test_labels_reach_the_usage_record(engine: Engine) -> None:
    labels = Labels(user="customer-42", thread="t-7", agent="support", run="r-1")

    reply = models.chat("fake/echo", "Hi", labels=labels, engine=engine)

    records = [
        json.loads(line)
        for line in Path(".nexalware/engine.log").read_text().splitlines()
        if reply.id in line and '"msg":"usage"' in line
    ]
    assert records, "no usage record for the call"
    record = records[-1]
    assert (record["user"], record["thread"], record["agent"], record["run"]) == (
        "customer-42",
        "t-7",
        "support",
        "r-1",
    )
    assert "Hi" not in json.dumps(record)


def test_status_reports_providers_and_modules(engine: Engine) -> None:
    report = status(engine=engine)

    assert "fake" in report.providers
    assert report.pid > 0
    assert [m.name for m in report.modules] == ["models", "memory", "actions", "tools", "agents"]
    assert report.modules[0].state == "ready"
    assert all(d.name == "weather" and d.kind == "tool" for d in report.drivers)
