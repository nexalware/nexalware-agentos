from __future__ import annotations

import json
from pathlib import Path

import pytest
from conftest import SPEECH_BYTES, FakeOpenAI

from nexalware_agentos import Engine, Labels, NexalwareError, Voice, audio, models
from nexalware_agentos._engine import _outdated


def test_transcribe_reads_type_from_extension(engine: Engine, tmp_path: Path) -> None:
    note = tmp_path / "note.ogg"
    note.write_bytes(b"OggS-voice-note")

    transcript = audio.transcribe(note, model="fake/whisper", language="en", engine=engine)

    assert transcript.text == "hi there"
    assert (transcript.language, transcript.duration_seconds) == ("en", 1.25)
    assert (transcript.model, transcript.provider, transcript.fallback) == (
        "fake/whisper",
        "fake",
        False,
    )
    assert b'filename="audio.ogg"' in FakeOpenAI.last_upload
    assert b"Content-Type: audio/ogg" in FakeOpenAI.last_upload


def test_transcribe_refuses_mismatched_bytes(engine: Engine) -> None:
    with pytest.raises(NexalwareError) as raised:
        audio.transcribe(b"not audio", media_type="audio/wav", model="fake/whisper", engine=engine)

    assert raised.value.code == "invalid_request"


def test_transcribe_needs_a_media_type_for_bytes() -> None:
    with pytest.raises(ValueError, match="media_type"):
        audio.transcribe(b"OggS")


def test_speak_returns_audio_larger_than_grpc_default(engine: Engine, tmp_path: Path) -> None:
    speech = audio.speak("Hello", model="fake/tts", voice="troy", engine=engine)

    assert speech.media_type == "audio/wav"
    assert len(speech.audio) > SPEECH_BYTES
    assert (speech.voice, speech.model) == ("troy", "fake/tts")
    assert FakeOpenAI.last_body == {
        "model": "tts",
        "input": "Hello",
        "voice": "troy",
        "response_format": "wav",
    }
    assert speech.save(tmp_path / "hello.wav").read_bytes()[:4] == b"RIFF"


def test_speak_outside_the_catalog_needs_a_voice(engine: Engine) -> None:
    with pytest.raises(NexalwareError) as raised:
        audio.speak("Hello", model="fake/tts", engine=engine)

    assert raised.value.code == "invalid_request"


def test_list_models_includes_audio_models(engine: Engine) -> None:
    kinds = {m.kind for m in models.list_models(engine=engine)}

    assert {"chat", "transcription", "speech"} <= kinds


def test_voice_calls_carry_labels(engine: Engine) -> None:
    labels = Labels(user="caller-9")

    heard = audio.transcribe(
        b"OggS-x", media_type="audio/ogg", model="fake/whisper", labels=labels, engine=engine
    )
    spoken = audio.speak("Hi", model="fake/tts", voice="alloy", labels=labels, engine=engine)

    log = Path(".nexalware/engine.log").read_text().splitlines()
    for call_id in (heard.id, spoken.id):
        record = next(
            json.loads(line) for line in log if call_id in line and '"msg":"usage"' in line
        )
        assert record["user"] == "caller-9"


def test_speak_sends_the_first_preferred_voice(engine: Engine) -> None:
    spoken = audio.speak("Hi", model="fake/tts", voice=["alloy", "nova"], engine=engine)

    assert FakeOpenAI.last_body["voice"] == "alloy"
    assert spoken.voice == "alloy"


def test_rate_limit_says_how_long_to_wait(engine: Engine, caplog: pytest.LogCaptureFixture) -> None:
    with pytest.raises(NexalwareError) as first:
        audio.speak("slow down", model="fake/tts", voice="alloy", engine=engine)
    with pytest.raises(NexalwareError) as paused:
        audio.speak("Hi", model="fake/tts", voice="alloy", engine=engine)

    for raised in (first, paused):
        assert raised.value.code == "upstream_rate_limited"
        assert raised.value.retry_after is not None and 20 < raised.value.retry_after <= 30
        assert "try again in" in str(raised.value)
    assert str(paused.value) == (
        "The AI service this app uses is busy right now, so I had to stop. "
        "Please try again in about a minute."
    )
    assert "fake/tts" not in str(paused.value)
    assert "tts reached your fake plan's limit" in paused.value.for_developer
    assert paused.value.for_developer in caplog.text


def test_list_voices_names_each_model_and_its_default(engine: Engine) -> None:
    voices = audio.list_voices(engine=engine)

    diana = next(v for v in voices if v.name == "diana")
    assert diana.model == "groq/canopylabs/orpheus-v1-english"
    assert (diana.provider, diana.usable, diana.default) == ("groq", False, False)
    assert next(v for v in voices if v.model == diana.model).default
    assert audio.list_voices(usable_only=True, engine=engine) == []


def test_a_voice_pinned_to_a_model_is_sent_to_that_model(engine: Engine) -> None:
    pinned = Voice(name="shimmer", model="fake/tts-hd")

    spoken = audio.preview(pinned, engine=engine)

    assert (spoken.model, spoken.voice) == ("fake/tts-hd", "shimmer")
    assert FakeOpenAI.last_body["voice"] == "shimmer"
    assert FakeOpenAI.last_body["model"] == "tts-hd"


def test_old_engine_releases_are_detected() -> None:
    assert _outdated("0.1.0a2", "0.1.0a3")
    assert not _outdated("0.1.0a3", "0.1.0a3")
    assert not _outdated("0.1.0-dev", "0.1.0a3")
    assert not _outdated("", "0.1.0a3")


def test_voices_named_in_settings_are_listed_and_spoken(engine: Engine) -> None:
    named = audio.named_voices(engine=engine)

    assert [(v.name, v.model) for v in named["host"]] == [("shimmer", "fake/tts-hd"), ("nova", "")]
    spoken = audio.speak("Hi", voice="host", engine=engine)
    assert (spoken.model, spoken.voice) == ("fake/tts-hd", "shimmer")
