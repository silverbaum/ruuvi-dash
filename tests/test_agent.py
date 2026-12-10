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


def capture_call(monkeypatch, **env):
    for name in (
        "OPENAI_MODEL",
        "RUUVIDASH_AI_MODEL",
        "RUUVIDASH_AI_REASONING_EFFORT",
        "RUUVIDASH_SITE_DESCRIPTION",
    ):
        monkeypatch.delenv(name, raising=False)
    for name, value in env.items():
        monkeypatch.setenv(name, value)
    expected = AnalysisOutput(deviation=False, analysis="ok")
    client, responses = make_client(
        lambda **_: SimpleNamespace(error=None, output_parsed=expected)
    )
    analyze_trends("data", client=client)
    return responses.calls[0]


def test_legacy_model_setting_is_used_when_openai_model_is_unset(monkeypatch):
    assert (
        capture_call(monkeypatch, RUUVIDASH_AI_MODEL="legacy-model")["model"]
        == "legacy-model"
    )
    both = capture_call(
        monkeypatch, RUUVIDASH_AI_MODEL="legacy-model", OPENAI_MODEL="new-model"
    )
    assert both["model"] == "new-model"
    assert capture_call(monkeypatch)["model"] == "gpt-5.6-luna"


def test_reasoning_effort_defaults_low_and_is_configurable(monkeypatch):
    assert capture_call(monkeypatch)["reasoning"] == {"effort": "low"}
    assert capture_call(monkeypatch, RUUVIDASH_AI_REASONING_EFFORT="high")[
        "reasoning"
    ] == {"effort": "high"}


def test_instructions_describe_the_site_and_sensor_names(monkeypatch):
    call = capture_call(monkeypatch, RUUVIDASH_SITE_DESCRIPTION="a cottage in Lapland")
    assert "comparison table" in call["instructions"]
    assert "located in a cottage in Lapland." in call["instructions"]
    assert '"ulkoilma" = outdoor air' in call["instructions"]
    default = capture_call(monkeypatch)
    assert (
        "located in a building with indoor and outdoor sensors."
        in default["instructions"]
    )
