import sqlite3

import pytest

from app.storage import ReadingStore, format_iso_timestamp
from app.types import RuuviTag


def insert_raw_row(
    db_path,
    mac: str,
    temperature: float | None,
    humidity: float | None,
    pressure: float | None,
    date_expr: str,
) -> None:
    conn = sqlite3.connect(db_path)
    try:
        with conn:
            conn.execute(
                f"INSERT INTO data (mac, temperature, humidity, pressure, date) VALUES (?, ?, ?, ?, {date_expr})",
                (mac, temperature, humidity, pressure),
            )
    finally:
        conn.close()


def test_record_and_fetch_metric_series_orders_and_filters(tmp_path):
    db_path = tmp_path / "readings.db"
    store = ReadingStore(db_path)
    store.initialize()

    insert_raw_row(
        db_path,
        "AA:BB",
        18.0,
        40.0,
        101.2,
        "datetime('now', 'localtime', '-30 minutes')",
    )
    insert_raw_row(
        db_path,
        "AA:BB",
        16.0,
        42.0,
        101.0,
        "datetime('now', 'localtime', '-45 minutes')",
    )
    insert_raw_row(
        db_path, "AA:BB", 10.0, 50.0, 100.0, "datetime('now', 'localtime', '-5 hours')"
    )
    insert_raw_row(
        db_path,
        "AA:BB",
        None,
        40.0,
        101.0,
        "datetime('now', 'localtime', '-10 minutes')",
    )
    insert_raw_row(
        db_path,
        "AA:BB",
        float("inf"),
        40.0,
        101.0,
        "datetime('now', 'localtime', '-8 minutes')",
    )
    insert_raw_row(db_path, "AA:BB", 20.0, 40.0, 101.0, "'not-a-date'")

    store.record_readings(
        {"BB:CC": RuuviTag(id="BB:CC", temperature=22.5, humidity=55.0, pressure=101.3)}
    )

    series = store.fetch_metric_series("temperature", hours=2)

    assert set(series.keys()) == {"AA:BB", "BB:CC"}
    assert [val for _, val in series["AA:BB"]] == [16.0, 18.0]
    assert [val for _, val in series["BB:CC"]] == [22.5]
    timestamps = [ts for ts, _ in series["AA:BB"]]
    assert timestamps[0] < timestamps[1]
    assert all("T" in ts for ts in timestamps)


def test_fetch_history_returns_all_metrics_and_blanks_bad_values(tmp_path):
    db_path = tmp_path / "readings.db"
    store = ReadingStore(db_path)
    store.initialize()

    insert_raw_row(
        db_path,
        "AA:BB",
        18.0,
        40.0,
        101.2,
        "datetime('now', 'localtime', '-30 minutes')",
    )
    insert_raw_row(
        db_path,
        "AA:BB",
        float("inf"),
        None,
        101.1,
        "datetime('now', 'localtime', '-10 minutes')",
    )
    insert_raw_row(
        db_path, "AA:BB", 10.0, 50.0, 100.0, "datetime('now', 'localtime', '-5 hours')"
    )
    insert_raw_row(db_path, "AA:BB", 20.0, 40.0, 101.0, "'not-a-date'")

    history = store.fetch_history(hours=1)

    assert list(history) == ["AA:BB"]
    points = history["AA:BB"]
    assert [point[1:] for point in points] == [(18.0, 40.0, 101.2), (None, None, 101.1)]
    assert points[0][0] < points[1][0]
    with pytest.raises(ValueError):
        store.fetch_history(hours=0)


def test_fetch_history_window_can_end_in_the_past(tmp_path):
    db_path = tmp_path / "readings.db"
    store = ReadingStore(db_path)
    store.initialize()
    for temperature, age in (
        (1.0, "-30 minutes"),
        (2.0, "-3 hours"),
        (3.0, "-30 hours"),
    ):
        insert_raw_row(
            db_path,
            "AA:BB",
            temperature,
            40.0,
            100.0,
            f"datetime('now', 'localtime', '{age}')",
        )

    earlier = store.fetch_history(hours=24, ending_hours_ago=1)
    recent = store.fetch_history(hours=1)

    assert [point[1] for point in earlier["AA:BB"]] == [2.0]
    assert [point[1] for point in recent["AA:BB"]] == [1.0]
    with pytest.raises(ValueError):
        store.fetch_history(hours=1, ending_hours_ago=-1)


def test_record_readings_prunes_rows_older_than_one_year(tmp_path):
    db_path = tmp_path / "retention.db"
    store = ReadingStore(db_path)
    store.initialize()

    insert_raw_row(
        db_path, "AA:BB", 5.0, 40.0, 100.0, "datetime('now', 'localtime', '-400 days')"
    )
    insert_raw_row(
        db_path, "AA:BB", 15.0, 40.0, 100.0, "datetime('now', 'localtime', '-10 days')"
    )

    store.record_readings(
        {"AA:BB": RuuviTag(id="AA:BB", temperature=21.0, humidity=45.0, pressure=101.0)}
    )

    series = store.fetch_metric_series("temperature", hours=24 * 500)
    assert [val for _, val in series["AA:BB"]] == [15.0, 21.0]


def test_prune_older_than_weeks_returns_deleted_count(tmp_path):
    db_path = tmp_path / "prune.db"
    store = ReadingStore(db_path)
    store.initialize()

    insert_raw_row(
        db_path, "AA:BB", 10.0, 40.0, 100.0, "datetime('now', 'localtime', '-20 days')"
    )
    insert_raw_row(
        db_path, "AA:BB", 11.0, 40.0, 100.0, "datetime('now', 'localtime', '-15 days')"
    )
    insert_raw_row(
        db_path, "AA:BB", 12.0, 40.0, 100.0, "datetime('now', 'localtime', '-3 days')"
    )

    deleted = store.prune_older_than_weeks(2)
    assert deleted == 2

    remaining = store.fetch_metric_series("temperature", hours=24 * 30)
    assert [val for _, val in remaining["AA:BB"]] == [12.0]


def test_store_rejects_invalid_arguments(tmp_path):
    store = ReadingStore(tmp_path / "invalid.db")
    store.initialize()

    with pytest.raises(ValueError):
        store.fetch_metric_series("wind_speed", hours=1)
    with pytest.raises(ValueError):
        store.fetch_metric_series("temperature", hours=0)
    with pytest.raises(ValueError):
        store.prune_older_than_weeks(-1)


def test_format_iso_timestamp_handles_valid_and_invalid_inputs():
    assert format_iso_timestamp("2026-08-18 14:05:09") == "2026-08-18T14:05:09"
    assert format_iso_timestamp("2026-08-18T14:05:09+03:00") == "2026-08-18T14:05:09"
    assert format_iso_timestamp("garbage") is None
    assert format_iso_timestamp(None) is None
