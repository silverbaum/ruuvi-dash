from types import SimpleNamespace

import pytest

from app.agent import AnalysisException, AnalysisOutput, analyze_trends, get_client


class FakeResponses:
    def __init__(self, handler):
        self.handler = handler
        self.calls = []

    def parse(self, **kwargs):
        self.calls.append(kwargs)
        return self.handler(**kwargs)


def make_client(handler):
    responses = FakeResponses(handler)
    return SimpleNamespace(responses=responses), responses


def test_analyze_trends_raises_when_api_key_missing_and_recovers(monkeypatch):
    monkeypatch.delenv("OPENAI_API_KEY", raising=False)
    assert get_client() is None
    with pytest.raises(AnalysisException, match="not configured"):
        analyze_trends("mac,temperature\nAA:BB,21.0\n")

    monkeypatch.setenv("OPENAI_API_KEY", "sk-test-recovery")
    assert get_client() is not None


def test_analyze_trends_returns_parsed_output_and_respects_model_env(monkeypatch):
    monkeypatch.setenv("OPENAI_MODEL", "custom-weather-model")
    expected = AnalysisOutput(deviation=False, analysis="Steady conditions.")
    client, responses = make_client(
        lambda **_: SimpleNamespace(error=None, output_parsed=expected)
    )

    result = analyze_trends("mac,temperature\nAA:BB,21.0\n", client=client)

    assert result == expected
    assert responses.calls[0]["model"] == "custom-weather-model"
    assert responses.calls[0]["input"] == [
        {"role": "user", "content": "mac,temperature\nAA:BB,21.0\n"}
    ]
    assert responses.calls[0]["text_format"] is AnalysisOutput


def test_analyze_trends_translates_api_errors():
    client, _ = make_client(lambda **_: (_ for _ in ()).throw(RuntimeError("timeout")))
    with pytest.raises(AnalysisException, match="timeout"):
        analyze_trends("data", client=client)

    error_client, _ = make_client(
        lambda **_: SimpleNamespace(
            error=SimpleNamespace(message="rate limited"), output_parsed=None
        )
    )
    with pytest.raises(AnalysisException, match="rate limited"):
        analyze_trends("data", client=error_client)

    unparsed_client, _ = make_client(
        lambda **_: SimpleNamespace(error=None, output_parsed=None)
    )
    with pytest.raises(AnalysisException, match="parse"):
        analyze_trends("data", client=unparsed_client)
