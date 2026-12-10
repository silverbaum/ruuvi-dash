import csv
import io
import re
import sqlite3
from datetime import UTC, datetime, timedelta

import pytest
from werkzeug.datastructures import MultiDict

from app.agent import AnalysisException, AnalysisOutput
from app.web import (
    AppConfig,
    create_app,
    downsample,
    parse_tag_names,
    parse_time_range,
    parse_update_interval,
)


def sample_gateway_payload(
    *,
    mac: str = "AA:BB:CC",
    temperature: float = 21.5,
    humidity: float = 48.0,
    pressure: float = 101325.0,
) -> dict:
    return {
        "data": {
            "gw_mac": "14:AB:53:BC:53",
            "tags": {
                mac: {
                    "id": mac,
                    "temperature": temperature,
                    "humidity": humidity,
                    "pressure": pressure,
                    "accelX": 0.0,
                    "accelY": 0.0,
                    "accelZ": 1000.0,
                }
            },
        }
    }


def make_test_app(
    tmp_path,
    *,
    password: str | None = "secret",
    update_interval: int = 0,
    tag_names: dict[str, str] | None = None,
    analyzer=None,
    secret_key: str | None = "test-secret-key",
):
    tmp_path.mkdir(parents=True, exist_ok=True)
    cfg = AppConfig(
        database_path=str(tmp_path / "test.db"),
        update_interval=update_interval,
        password=password,
        secret_key=secret_key,
        tag_names=tag_names or {},
        async_mode="threading",
    )
    default_analyzer = analyzer or (
        lambda _csv: AnalysisOutput(deviation=False, analysis="All normal.")
    )
    return create_app(cfg, analyzer=default_analyzer)


def test_downsample_bounds_length_and_preserves_endpoints():
    points = [(f"t{i}", float(i)) for i in range(1000)]
    thinned = downsample(points, 800)
    assert len(thinned) <= 800
    assert thinned[0] == points[0]
    assert thinned[-1] == points[-1]
    assert downsample(points, 2) == [points[0], points[-1]]
    assert downsample(points[:10], 10) == points[:10]


def test_config_parsers_validate_inputs():
    assert parse_tag_names(None) == {}
    assert parse_tag_names("") == {}
    assert parse_tag_names('{"AA:BB": "Sauna", "CC:DD": "  "}') == {"AA:BB": "Sauna"}

    with pytest.raises(ValueError):
        parse_tag_names("{not-json")
    with pytest.raises(ValueError):
        parse_tag_names('["not", "a", "dict"]')
    with pytest.raises(ValueError):
        parse_tag_names('{"AA:BB": 123}')

    assert parse_update_interval(None) == 10
    assert parse_update_interval("") == 10
    assert parse_update_interval("0") == 0
    with pytest.raises(ValueError):
        parse_update_interval("-1")
    with pytest.raises(ValueError):
        parse_update_interval("abc")


def test_parse_time_range_clamps_and_selects_axis_units():
    assert parse_time_range(MultiDict()).hours == 1
    assert parse_time_range(MultiDict()).label == "last hour"
    assert parse_time_range(MultiDict({"value": "0", "interval": "days"})).value == 1
    assert parse_time_range(MultiDict({"value": "-5", "interval": "days"})).value == 1
    assert (
        parse_time_range(MultiDict({"value": "999", "interval": "weeks"})).value == 520
    )
    assert (
        parse_time_range(MultiDict({"value": "2", "interval": "years"})).interval
        == "hours"
    )

    assert (
        parse_time_range(MultiDict({"value": "3", "interval": "hours"})).axis_unit
        == "minute"
    )
    assert (
        parse_time_range(MultiDict({"value": "4", "interval": "hours"})).axis_unit
        == "hour"
    )
    assert (
        parse_time_range(MultiDict({"value": "2", "interval": "days"})).axis_unit
        == "hour"
    )
    assert (
        parse_time_range(MultiDict({"value": "3", "interval": "days"})).axis_unit
        == "day"
    )


def test_request_endpoint_validates_normalizes_persists_and_emits(tmp_path):
    app, socketio = make_test_app(tmp_path, update_interval=1)
    client = app.test_client()
    ws_client = socketio.test_client(app)

    assert client.post("/request", data="not json").status_code == 400
    assert client.post("/request", json={"bad": "shape"}).status_code == 400
    assert (
        client.post(
            "/request",
            data='{"data":{"gw_mac":"1","tags":{"A":{"id":"A","temperature":NaN,"humidity":1,"pressure":1}}}}',
            content_type="application/json",
        ).status_code
        == 400
    )

    first = client.post("/request", json=sample_gateway_payload(pressure=101325.0))
    assert first.status_code == 200
    body = first.get_json()
    assert body["status"] == "success"
    assert body["data"]["AA:BB:CC"]["pressure"] == pytest.approx(101.325)

    received = ws_client.get_received()
    assert any(event["name"] == "data_update" for event in received)

    state = app.extensions["dashboard_state"]
    assert state.store.fetch_metric_series("temperature", hours=1) == {}

    second = client.post("/request", json=sample_gateway_payload(temperature=22.0))
    assert second.status_code == 200
    series = state.store.fetch_metric_series("temperature", hours=1)
    assert [v for _, v in series["AA:BB:CC"]] == [22.0]


def test_request_endpoint_survives_database_failure(tmp_path, monkeypatch):
    app, _ = make_test_app(tmp_path, update_interval=0)
    state = app.extensions["dashboard_state"]

    def broken_record(_tags):
        raise sqlite3.OperationalError("disk full")

    monkeypatch.setattr(state.store, "record_readings", broken_record)

    res = app.test_client().post("/request", json=sample_gateway_payload())
    assert res.status_code == 200
    assert "AA:BB:CC" in state.readings


def test_dashboard_and_graph_render_with_sensor_names(tmp_path):
    app, _ = make_test_app(
        tmp_path,
        update_interval=0,
        tag_names={"AA:BB:CC": "Sauna"},
    )
    client = app.test_client()

    empty_dash = client.get("/")
    assert empty_dash.status_code == 200
    assert b"No sensors reporting yet" in empty_dash.data

    empty_graph = client.get("/graph/unknown_metric")
    assert empty_graph.status_code == 200
    assert b"Temperature" in empty_graph.data
    assert b"No temperature history" in empty_graph.data

    client.post(
        "/request", json=sample_gateway_payload(mac="AA:BB:CC", temperature=68.5)
    )

    dash = client.get("/dashboard")
    assert dash.status_code == 200
    assert b"Sauna" in dash.data

    graph = client.get("/graph/temperature?value=1&interval=hours")
    assert graph.status_code == 200
    assert b"Sauna" in graph.data
    assert b"AA:BB:CC" in graph.data


def parse_analysis_sections(text: str) -> dict[str, list[dict[str, str]]]:
    sections = {}
    for block in text.strip().split("\n\n"):
        title, _, body = block.partition("\n")
        sections[title] = list(csv.DictReader(io.StringIO(body)))
    return sections


def insert_history(db_path, rows: list[tuple[float | str, ...]]) -> None:
    conn = sqlite3.connect(db_path)
    try:
        with conn:
            conn.executemany(
                "INSERT INTO data (mac, temperature, humidity, pressure, date) VALUES ('AA:BB', ?, ?, ?, datetime('now', 'localtime', ?, ?))",
                [row if len(row) == 5 else (*row, "+0 minutes") for row in rows],
            )
    finally:
        conn.close()


def client_analyze(app, window: str):
    return app.test_client().post(
        f"/analyze?window={window}", data={"password": "secret"}
    )


def test_analyze_compares_focus_period_against_preceding_baseline(tmp_path):
    captured_inputs: list[str] = []

    def fake_analyzer(analysis_input: str) -> AnalysisOutput:
        captured_inputs.append(analysis_input)
        return AnalysisOutput(deviation=True, analysis="Warmer than usual.")

    app, _ = make_test_app(
        tmp_path,
        password="secret",
        update_interval=0,
        tag_names={"AA:BB": 'Room, "North"'},
        analyzer=fake_analyzer,
    )
    client = app.test_client()
    password = {"password": "secret"}

    assert client.post("/analyze").status_code == 401
    wrong = client.post("/analyze", data={"password": "wrong"})
    assert wrong.status_code == 401
    assert client.post("/analyze", data=password).status_code == 400
    assert captured_inputs == []

    client.post(
        "/request",
        json=sample_gateway_payload(mac="AA:BB", temperature=23.0, pressure=100000.0),
    )
    insert_history(
        tmp_path / "test.db",
        [(23.0, 40.0, 100.0, f"-{3 * i} minutes") for i in range(1, 401)]
        + [(20.0, 50.0, 101.0, f"-{2 * 24 * 60 + 10 * i} minutes") for i in range(400)]
        + [(99.0, 99.0, 99.0, "-10 days")],
    )

    response = client.post("/analyze?window=day", data=password)
    assert response.status_code == 200
    assert response.get_json()["data"] == {
        "deviation": True,
        "analysis": "Warmer than usual.",
    }

    sections = parse_analysis_sections(captured_inputs[-1])
    assert sections["Latest reading per sensor:"] == [
        {
            "mac": "AA:BB",
            "sensor": 'Room, "North"',
            "temperature_c": "23.0",
            "humidity_pct": "48.0",
            "pressure_kpa": "100.0",
            "dew_point_c": "11.4",
        }
    ]

    comparison = {
        row["metric"]: row
        for row in sections["Focus vs. baseline, computed from every stored sample:"]
    }
    assert comparison["temperature_c"] == {
        "sensor": 'Room, "North"',
        "metric": "temperature_c",
        "focus_n": "401",
        "focus_mean": "23.0",
        "focus_min": "23.0",
        "focus_max": "23.0",
        "focus_sd": "0.0",
        "focus_trend_per_day": "0.0",
        "baseline_n": "400",
        "baseline_mean": "20.0",
        "baseline_min": "20.0",
        "baseline_max": "20.0",
        "baseline_sd": "0.0",
        "mean_change": "3.0",
        "change_in_baseline_sd": "",
    }
    assert comparison["pressure_kpa"]["mean_change"] == "-1.0"
    assert comparison["humidity_pct"]["focus_max"] == "48.0"

    sharp = {
        row["metric"]: row
        for row in sections[
            "Sharpest change within 30 minutes, from every stored sample:"
        ]
    }
    assert sharp["humidity_pct"]["focus_max_rise"] == "8.0"
    assert sharp["humidity_pct"]["rise_minutes"] == "3"
    assert sharp["temperature_c"]["focus_max_drop"] == ""

    focus_buckets = sections["Focus period in 30-minute buckets:"]
    baseline_buckets = sections["Baseline in 6-hour buckets:"]
    assert 40 <= len(focus_buckets) <= 42
    assert 11 <= len(baseline_buckets) <= 13
    assert {row["temperature_c_mean"] for row in focus_buckets} == {"23.0"}
    assert {row["temperature_c_max"] for row in baseline_buckets} == {"20.0"}
    assert "99.0" not in captured_inputs[-1]

    for query in ("", "?window=bogus"):
        assert client.post(f"/analyze{query}", data=password).status_code == 200
        sections = parse_analysis_sections(captured_inputs[-1])
        assert "Focus period in 3-hour buckets:" in sections
        temperature = next(
            row
            for row in sections[
                "Focus vs. baseline, computed from every stored sample:"
            ]
            if row["metric"] == "temperature_c"
        )
        assert temperature["baseline_max"] == "99.0"
        assert "focus_trend_per_day" in temperature


def test_hour_analysis_compares_with_same_clock_hour_on_previous_days(tmp_path):
    captured_inputs: list[str] = []

    def fake_analyzer(analysis_input: str) -> AnalysisOutput:
        captured_inputs.append(analysis_input)
        return AnalysisOutput(deviation=False, analysis="Usual for this hour.")

    app, _ = make_test_app(tmp_path, analyzer=fake_analyzer)
    insert_history(
        tmp_path / "test.db",
        [
            (23.0, 40.0, 100.0, "-10 minutes"),
            (19.0, 50.0, 101.0, "-72 hours", "-10 minutes"),
            (20.0, 50.0, 101.0, "-48 hours", "-50 minutes"),
            (21.0, 50.0, 101.0, "-24 hours", "-30 minutes"),
            (99.0, 99.0, 99.0, "-12 hours", "+0 minutes"),
            (99.0, 99.0, 99.0, "-24 hours", "+30 minutes"),
            (99.0, 99.0, 99.0, "-24 hours", "-70 minutes"),
            (99.0, 99.0, 99.0, "-96 hours", "-30 minutes"),
        ],
    )

    response = client_analyze(app, "hour")

    assert response.status_code == 200
    text = captured_inputs[-1]
    assert "Baseline: the same hour on the 3 previous days: " in text
    assert "99.0" not in text
    sections = parse_analysis_sections(text)
    temperature = next(
        row
        for row in sections["Focus vs. baseline, computed from every stored sample:"]
        if row["metric"] == "temperature_c"
    )
    assert (temperature["focus_n"], temperature["focus_mean"]) == ("1", "23.0")
    assert (temperature["baseline_n"], temperature["baseline_mean"]) == ("3", "20.0")
    assert (temperature["baseline_min"], temperature["baseline_max"]) == (
        "19.0",
        "21.0",
    )
    baseline_buckets = sections["Baseline in 15-minute buckets:"]
    assert [row["temperature_c_mean"] for row in baseline_buckets] == [
        "19.0",
        "20.0",
        "21.0",
    ]


def test_analyze_uses_admin_session_instead_of_password(tmp_path):
    captured_inputs: list[str] = []

    def fake_analyzer(analysis_input: str) -> AnalysisOutput:
        captured_inputs.append(analysis_input)
        return AnalysisOutput(deviation=False, analysis="Calm.")

    app, _ = make_test_app(tmp_path, analyzer=fake_analyzer)
    anonymous = app.test_client()
    anonymous.post("/request", json=sample_gateway_payload())

    anonymous_dash = anonymous.get("/").get_data(as_text=True)
    assert 'id="insight"' in anonymous_dash
    assert "data-csrf-token" not in anonymous_dash
    assert re.search(r'<input[^>]*id="insight-password"(?![^>]*hidden)', anonymous_dash)
    assert anonymous.get_cookie(ADMIN_COOKIE) is None

    admin = app.test_client()
    admin_login(admin)
    admin_dash = admin.get("/").get_data(as_text=True)
    csrf = re.search(r'data-csrf-token="([^"]+)"', admin_dash)[1]
    assert re.search(r'<input[^>]*id="insight-password"[^>]*hidden', admin_dash)

    assert admin.post("/analyze", headers={"X-CSRF-Token": csrf}).status_code == 200
    assert captured_inputs
    assert admin.post("/analyze").status_code == 401
    assert admin.post("/analyze", headers={"X-CSRF-Token": "forged"}).status_code == 401
    assert anonymous.post("/analyze", headers={"X-CSRF-Token": csrf}).status_code == 401


def test_graph_pages_no_longer_offer_analysis(tmp_path):
    app, _ = make_test_app(tmp_path)
    client = app.test_client()
    client.post("/request", json=sample_gateway_payload())

    graph = client.get("/graph/temperature")
    assert b"insight" not in graph.data
    password = {"password": "secret"}
    assert client.post("/analyze/temperature", data=password).status_code == 404


def test_analyze_locked_out_without_password_and_maps_errors(tmp_path):
    locked_app, _ = make_test_app(tmp_path / "locked", password=None)
    assert b'id="insight"' not in locked_app.test_client().get("/").data
    assert (
        locked_app.test_client().post("/analyze", data={"password": ""}).status_code
        == 401
    )

    failing_app, _ = make_test_app(
        tmp_path / "fail",
        password="secret",
        analyzer=lambda _: (_ for _ in ()).throw(AnalysisException("upstream down")),
    )
    fc = failing_app.test_client()
    fc.post("/request", json=sample_gateway_payload())
    res_502 = fc.post("/analyze", data={"password": "secret"})
    assert res_502.status_code == 502
    assert res_502.get_json()["message"] == "upstream down"

    buggy_app, _ = make_test_app(
        tmp_path / "bug",
        password="secret",
        analyzer=lambda _: (_ for _ in ()).throw(RuntimeError("secret internal path")),
    )
    bc = buggy_app.test_client()
    bc.post("/request", json=sample_gateway_payload())
    res_500 = bc.post("/analyze", data={"password": "secret"})
    assert res_500.status_code == 500
    assert "secret internal path" not in res_500.get_json()["message"]


ADMIN = "/supersecretadmin"
ADMIN_COOKIE = "__Host-ruuvidash-admin"


def admin_csrf_token(client) -> str:
    page = client.get(ADMIN).get_data(as_text=True)
    return re.search(r'name="csrf_token" value="([^"]+)"', page)[1]


def admin_login(client, password: str = "secret") -> str:
    response = client.post(
        ADMIN, data={"pass": password, "csrf_token": admin_csrf_token(client)}
    )
    assert response.status_code == 303
    return admin_csrf_token(client)


def test_admin_and_analysis_disabled_without_password(tmp_path):
    for index, password in enumerate((None, "", "   ")):
        app, _ = make_test_app(tmp_path / str(index), password=password)
        client = app.test_client()
        client.post("/request", json=sample_gateway_payload())
        assert client.get(ADMIN).status_code == 404
        assert client.post(ADMIN, data={"pass": password or ""}).status_code == 404
        assert client.post(f"{ADMIN}/prune", data={"weeks": "0"}).status_code == 404
        assert client.post("/analyze", data={"password": password}).status_code == 401
        assert 'id="insight"' not in client.get("/").get_data(as_text=True)


def test_env_password_is_used_exactly_and_blank_disables_admin(monkeypatch):
    monkeypatch.setenv("RUUVIDASH_PASSWORD", "   ")
    assert AppConfig.from_env().password is None
    monkeypatch.setenv("RUUVIDASH_PASSWORD", " tést password ")
    assert AppConfig.from_env().password == " tést password "


def test_non_latin1_password_unlocks_admin_and_analysis(tmp_path):
    password = "sälasana € 🔑"
    app, _ = make_test_app(tmp_path, password=password)
    client = app.test_client()
    client.post("/request", json=sample_gateway_payload())

    assert client.post("/analyze", data={"password": password}).status_code == 200
    assert client.post("/analyze", data={"password": "sälasana"}).status_code == 401
    token = admin_login(client, password)
    assert b"Prune history" in client.get(ADMIN).data
    assert client.post("/analyze", headers={"X-CSRF-Token": token}).status_code == 200


def test_anonymous_get_with_credentials_in_query_changes_nothing(tmp_path):
    app, _ = make_test_app(tmp_path, update_interval=0)
    client = app.test_client()
    client.post("/request", json=sample_gateway_payload(mac="AA:BB"))

    response = client.get(f"{ADMIN}?pass=secret&weeks=0&tag:AA:BB=Changed")

    assert response.status_code == 200
    assert b"Prune history" not in response.data
    assert b"Prune history" not in client.get(ADMIN).data
    state = app.extensions["dashboard_state"]
    assert state.tag_names == {}
    assert len(state.store.fetch_metric_series("temperature", hours=1)["AA:BB"]) == 1


def test_admin_posts_require_session_csrf_token(tmp_path):
    app, _ = make_test_app(tmp_path)
    client = app.test_client()
    other_token = admin_csrf_token(app.test_client())

    assert client.post(ADMIN, data={"pass": "secret"}).status_code == 403
    assert (
        client.post(
            ADMIN, data={"pass": "secret", "csrf_token": other_token}
        ).status_code
        == 403
    )

    token = admin_login(client)
    for invalid_token in ("", "invalid", other_token):
        response = client.post(
            f"{ADMIN}/prune", data={"weeks": "0", "csrf_token": invalid_token}
        )
        assert response.status_code == 403
    assert client.post(f"{ADMIN}/logout").status_code == 403
    assert (
        client.post(
            f"{ADMIN}/prune", data={"weeks": "abc", "csrf_token": token}
        ).status_code
        == 303
    )


def test_admin_sign_in_lasts_ninety_days_and_survives_restart(tmp_path):
    app, _ = make_test_app(tmp_path, secret_key=None)
    client = app.test_client()
    admin_login(client)

    cookie = client.get_cookie(ADMIN_COOKIE)
    assert cookie.secure
    assert cookie.http_only
    assert cookie.same_site == "Strict"
    lifetime = cookie.expires - datetime.now(UTC)
    assert timedelta(days=89) < lifetime <= timedelta(days=90)

    restarted, _ = make_test_app(tmp_path, secret_key=None)
    restarted_client = restarted.test_client()
    restarted_client.set_cookie(ADMIN_COOKIE, cookie.value)
    assert b"Prune history" in restarted_client.get(ADMIN).data

    rotated, _ = make_test_app(tmp_path, secret_key=None, password="changed")
    rotated_client = rotated.test_client()
    rotated_client.set_cookie(ADMIN_COOKIE, cookie.value)
    assert b"Prune history" not in rotated_client.get(ADMIN).data


def test_admin_auth_and_post_only_mutations(tmp_path):
    app, _ = make_test_app(tmp_path, password="secret", update_interval=0)
    client = app.test_client()
    client.post("/request", json=sample_gateway_payload(mac="AA:BB"))
    token = admin_csrf_token(client)

    wrong = client.post(ADMIN, data={"pass": "wrong", "csrf_token": token})
    assert wrong.status_code == 401
    assert b"Incorrect password." in wrong.data
    assert (
        client.post(
            f"{ADMIN}/prune", data={"weeks": "0", "csrf_token": token}
        ).status_code
        == 401
    )
    assert (
        client.post(
            f"{ADMIN}/tags", data={"tag:AA:BB": "Hack", "csrf_token": token}
        ).status_code
        == 401
    )

    login_token = admin_login(client)
    assert login_token != token

    get_attempt = client.get(f"{ADMIN}?weeks=0&tag:AA:BB=FromGet")
    assert get_attempt.status_code == 200
    assert get_attempt.cache_control.no_store
    assert "frame-ancestors 'none'" in get_attempt.headers["Content-Security-Policy"]
    state = app.extensions["dashboard_state"]
    assert state.tag_names == {}
    assert len(state.store.fetch_metric_series("temperature", hours=1)["AA:BB"]) == 1

    rename = client.post(
        f"{ADMIN}/tags",
        data={"tag:AA:BB": " Kitchen ", "csrf_token": login_token},
        follow_redirects=True,
    )
    assert rename.status_code == 200
    assert state.tag_names["AA:BB"] == "Kitchen"
    assert b"Sensor names updated." in rename.data

    blank_rename = client.post(
        f"{ADMIN}/tags",
        data={"tag:AA:BB": "   ", "csrf_token": login_token},
        follow_redirects=True,
    )
    assert blank_rename.status_code == 200
    assert state.tag_names["AA:BB"] == "Kitchen"

    invalid_prune = client.post(
        f"{ADMIN}/prune",
        data={"weeks": "-2", "csrf_token": login_token},
        follow_redirects=True,
    )
    assert invalid_prune.status_code == 200
    assert b"non-negative" in invalid_prune.data

    conn = sqlite3.connect(tmp_path / "test.db")
    try:
        with conn:
            conn.execute(
                "INSERT INTO data (mac, temperature, humidity, pressure, date) VALUES ('AA:BB', 1.0, 1.0, 100.0, datetime('now', 'localtime', '-20 days'))"
            )
    finally:
        conn.close()

    prune = client.post(
        f"{ADMIN}/prune",
        data={"weeks": "1", "csrf_token": login_token},
        follow_redirects=True,
    )
    assert prune.status_code == 200
    assert b"Removed 1 reading older than 1 week." in prune.data

    logout = client.post(f"{ADMIN}/logout", data={"csrf_token": login_token})
    assert logout.status_code == 303
    assert b"Prune history" not in client.get(ADMIN).data
    assert (
        client.post(
            f"{ADMIN}/prune", data={"weeks": "0", "csrf_token": login_token}
        ).status_code
        == 403
    )


def stamped_payload(
    mac: str,
    timestamp: int,
    *,
    gw_mac: str = "14:AB:53:BC:53",
    temperature: float = 21.5,
) -> dict:
    payload = sample_gateway_payload(mac=mac, temperature=temperature)
    payload["data"]["gw_mac"] = gw_mac
    payload["data"]["tags"][mac]["timestamp"] = timestamp
    return payload


def stored_temperatures(app) -> dict[str, list[float]]:
    series = app.extensions["dashboard_state"].store.fetch_metric_series(
        "temperature", hours=1
    )
    return {mac: [value for _, value in points] for mac, points in series.items()}


def test_only_sensors_with_new_readings_are_stored(tmp_path):
    app, socketio = make_test_app(tmp_path, update_interval=0)
    client = app.test_client()
    ws_client = socketio.test_client(app)

    client.post("/request", json=stamped_payload("AA", 100, temperature=20.0))
    client.post("/request", json=stamped_payload("BB", 100, temperature=30.0))
    resent = client.post("/request", json=stamped_payload("AA", 100, temperature=99.0))
    client.post("/request", json=stamped_payload("AA", 101, temperature=21.0))

    assert resent.status_code == 200
    assert stored_temperatures(app) == {"AA": [20.0, 21.0], "BB": [30.0]}
    assert "timestamp" not in resent.get_json()["data"]["AA"]
    updates = [e for e in ws_client.get_received() if e["name"] == "data_update"]
    assert updates and all(
        "timestamp" not in reading for reading in updates[-1]["args"][0].values()
    )


def test_readings_without_gateway_timestamp_always_count_as_new(tmp_path):
    app, _ = make_test_app(tmp_path, update_interval=0)
    client = app.test_client()

    client.post("/request", json=sample_gateway_payload(temperature=20.0))
    client.post("/request", json=sample_gateway_payload(temperature=20.0))

    assert stored_temperatures(app) == {"AA:BB:CC": [20.0, 20.0]}


def test_failed_write_keeps_readings_for_the_next_write(tmp_path, monkeypatch):
    app, _ = make_test_app(tmp_path, update_interval=0)
    client = app.test_client()
    store = app.extensions["dashboard_state"].store
    working_record = store.record_readings

    def broken_record(_tags):
        raise sqlite3.OperationalError("database is locked")

    monkeypatch.setattr(store, "record_readings", broken_record)
    client.post("/request", json=stamped_payload("AA", 100, temperature=20.0))
    monkeypatch.setattr(store, "record_readings", working_record)
    client.post("/request", json=stamped_payload("AA", 100, temperature=20.0))

    assert stored_temperatures(app) == {"AA": [20.0]}


def test_requests_from_a_second_gateway_are_rejected(tmp_path):
    app, _ = make_test_app(tmp_path, update_interval=0)
    client = app.test_client()

    assert (
        client.post(
            "/request", json=stamped_payload("AA", 1, gw_mac="GW:1")
        ).status_code
        == 200
    )
    rejected = client.post("/request", json=stamped_payload("BB", 1, gw_mac="GW:2"))

    assert rejected.status_code == 403
    assert "BB" not in app.extensions["dashboard_state"].readings
    assert stored_temperatures(app) == {"AA": [21.5]}


def test_analysis_leaves_out_sensors_not_heard_from_recently(tmp_path):
    captured_inputs: list[str] = []

    def fake_analyzer(analysis_input: str) -> AnalysisOutput:
        captured_inputs.append(analysis_input)
        return AnalysisOutput(deviation=False, analysis="All normal.")

    app, _ = make_test_app(tmp_path, update_interval=1_000, analyzer=fake_analyzer)
    state = app.extensions["dashboard_state"]
    now = [1_000.0]
    state.clock = lambda: now[0]
    client = app.test_client()

    client.post("/request", json=stamped_payload("GONE:00", 1))
    now[0] += state.config.live_stale_seconds + 1
    client.post("/request", json=stamped_payload("HERE:00", 1))

    assert set(state.live_readings()) == {"HERE:00"}
    assert client.post("/analyze", data={"password": "secret"}).status_code == 200
    assert "HERE:00" in captured_inputs[0]
    assert "GONE:00" not in captured_inputs[0]


def test_live_stale_seconds_parses_from_env(monkeypatch):
    monkeypatch.setenv("RUUVIDASH_LIVE_STALE_SECONDS", "120")
    assert AppConfig.from_env().live_stale_seconds == 120
    monkeypatch.delenv("RUUVIDASH_LIVE_STALE_SECONDS")
    assert AppConfig.from_env().live_stale_seconds == 600
    monkeypatch.setenv("RUUVIDASH_LIVE_STALE_SECONDS", "-5")
    with pytest.raises(ValueError, match="non-negative"):
        AppConfig.from_env()
