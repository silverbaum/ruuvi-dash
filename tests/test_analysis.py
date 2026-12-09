import csv
import io
import random
from datetime import datetime, timedelta

import pytest

from app.analysis import (
    ANALYSIS_WINDOWS,
    DEFAULT_ANALYSIS_WINDOW,
    SHARP_CHANGE_WINDOW,
    TEMPERATURE,
    Series,
    Span,
    build_analysis_input,
    build_buckets_csv,
    build_comparison_csv,
    build_sharp_changes_csv,
    dew_point,
    format_span,
    resolve_analysis_window,
    sensor_labels,
    sharpest_changes,
    to_series,
)
from app.storage import HistoryPoint
from app.types import RuuviTag

START = datetime(2026, 12, 9, 6, 0)


def label_for(mac: str) -> str:
    return f"Sensor {mac}"


def csv_rows(text: str) -> list[dict[str, str]]:
    return list(csv.DictReader(io.StringIO(text)))


def temperatures(minutes_and_values: list[tuple[float, float]]) -> list[HistoryPoint]:
    return [
        (START + timedelta(minutes=minutes), value, 50.0, 100.0)
        for minutes, value in sorted(minutes_and_values)
    ]


def temperature_series(minutes_and_values: list[tuple[float, float]]) -> Series:
    return to_series(temperatures(minutes_and_values))[TEMPERATURE]


def test_windows_compare_against_a_non_overlapping_baseline():
    descriptions = {
        slug: window.description for slug, window in ANALYSIS_WINDOWS.items()
    }
    assert descriptions == {
        "hour": "Last hour compared with the same hour on the 3 previous days",
        "day": "Last day compared with the 6 days before it",
        "week": "Last week compared with the 3 weeks before it",
        "month": "Last month compared with the 4 weeks before it",
    }
    assert ANALYSIS_WINDOWS["hour"].baseline_spans == (
        Span(1, 72),
        Span(1, 48),
        Span(1, 24),
    )
    assert ANALYSIS_WINDOWS["day"].baseline_spans == (Span(6 * 24, 24),)
    assert ANALYSIS_WINDOWS["day"].lookback_hours == 7 * 24
    assert ANALYSIS_WINDOWS["week"].lookback_hours == 4 * 7 * 24
    assert ANALYSIS_WINDOWS["month"].lookback_hours == 8 * 7 * 24
    assert DEFAULT_ANALYSIS_WINDOW is ANALYSIS_WINDOWS["week"]
    assert {slug: window.trend_unit for slug, window in ANALYSIS_WINDOWS.items()} == {
        "hour": "hour",
        "day": "day",
        "week": "day",
        "month": "day",
    }
    assert resolve_analysis_window(None) is DEFAULT_ANALYSIS_WINDOW
    assert resolve_analysis_window("fortnight") is DEFAULT_ANALYSIS_WINDOW
    assert resolve_analysis_window("day") is ANALYSIS_WINDOWS["day"]


def test_format_span_uses_largest_whole_unit():
    assert format_span(1) == "1 hour"
    assert format_span(23) == "23 hours"
    assert format_span(24) == "1 day"
    assert format_span(144) == "6 days"
    assert format_span(168) == "1 week"
    assert format_span(504) == "3 weeks"


def test_dew_point_follows_magnus_formula_and_skips_missing_inputs():
    assert dew_point(20.0, 50.0) == pytest.approx(9.26, abs=0.01)
    assert dew_point(20.0, 100.0) == pytest.approx(20.0)
    assert dew_point(None, 50.0) is None
    assert dew_point(20.0, None) is None
    assert dew_point(20.0, 0.0) is None


def test_sharpest_changes_catch_a_quick_drop_but_not_slow_drift():
    drift = [(minute, 20.0 + minute / 60) for minute in range(0, 300, 5)]
    window_opened = [(300, 25.0), (305, 23.0), (310, 21.0), (315, 21.5)]
    recovery = [(315 + 15 * step, 21.5 + step) for step in range(1, 5)]
    series = temperature_series(drift + window_opened + recovery)

    rise, drop = sharpest_changes(series, SHARP_CHANGE_WINDOW)

    assert drop is not None
    assert drop.amount == pytest.approx(-4.0)
    assert drop.minutes == 10
    assert drop.end == START + timedelta(minutes=310)
    assert rise is not None
    assert rise.amount == pytest.approx(2.0)
    assert rise.minutes == 30

    rise, drop = sharpest_changes(temperature_series(drift), SHARP_CHANGE_WINDOW)
    assert rise is not None and rise.amount == pytest.approx(0.5)
    assert drop is None

    cooling = [(minute, 30.0 - minute / 60) for minute in range(0, 300, 5)]
    rise, drop = sharpest_changes(temperature_series(cooling), SHARP_CHANGE_WINDOW)
    assert drop is not None and drop.amount == pytest.approx(-0.5)
    assert drop.minutes == 30
    assert rise is None


def test_sharpest_changes_match_brute_force_on_irregular_series():
    generator = random.Random(7)
    minutes = 0.0
    readings = []
    for _ in range(400):
        minutes += generator.choice([0.5, 2, 2, 2, 11, 40])
        readings.append((minutes, round(generator.gauss(20, 3), 1)))

    rise, drop = sharpest_changes(temperature_series(readings), SHARP_CHANGE_WINDOW)

    window_minutes = SHARP_CHANGE_WINDOW / timedelta(minutes=1)
    differences = [
        later - earlier
        for index, (end, later) in enumerate(readings)
        for start, earlier in readings[:index]
        if end - start <= window_minutes
    ]
    assert rise is not None and drop is not None
    assert rise.amount == pytest.approx(max(differences))
    assert drop.amount == pytest.approx(min(differences))
    assert rise.end - rise.start <= SHARP_CHANGE_WINDOW
    assert drop.end - drop.start <= SHARP_CHANGE_WINDOW


def test_buckets_align_to_clock_boundaries():
    period = {"A": to_series(temperatures([(287, 21.0)]))}
    starts = {
        minutes: csv_rows(build_buckets_csv(period, {"A": "A"}, minutes))[0]["start"]
        for minutes in (30, 180, 1440)
    }
    assert starts == {30: "12-09 10:30", 180: "12-09 09:00", 1440: "12-09 00:00"}


def test_buckets_keep_a_short_spike_in_min_and_max():
    steady = [(minute, 21.0) for minute in range(0, 180, 2) if minute not in (90, 92)]
    spike = [(90, 26.0), (92, 26.0)]
    points = [
        *temperatures(steady + spike),
        (START + timedelta(hours=3), 22.0, None, None),
    ]

    rows = csv_rows(build_buckets_csv({"A": to_series(points)}, {"A": "Kitchen"}, 180))

    assert [row["start"] for row in rows] == ["12-09 06:00", "12-09 09:00"]
    assert rows[0]["sensor"] == "Kitchen"
    assert rows[0]["temperature_c_max"] == "26.0"
    assert rows[0]["temperature_c_min"] == "21.0"
    assert rows[0]["temperature_c_mean"] == "21.1"
    assert rows[1]["humidity_pct_mean"] == ""
    assert rows[1]["temperature_c_mean"] == "22.0"


def test_comparison_reports_spread_trend_and_change_in_baseline_units():
    window = ANALYSIS_WINDOWS["week"]
    focus = {
        "A": to_series(
            [(START + timedelta(days=day), 20.0 + day, 50.0, None) for day in range(3)]
        )
    }
    baseline = {
        "A": to_series(
            [
                (START - timedelta(days=10), 17.0, 50.0, 101.0),
                (START - timedelta(days=9), 19.0, 50.0, 101.0),
            ]
        ),
        "B": to_series([(START - timedelta(days=9), 5.0, 80.0, 100.5)]),
    }
    labels = {"A": "Sensor A", "B": "Sensor B"}

    rows = csv_rows(build_comparison_csv(window, focus, baseline, labels))

    by_key = {(row["sensor"], row["metric"]): row for row in rows}
    temperature = by_key[("Sensor A", "temperature_c")]
    assert temperature == {
        "sensor": "Sensor A",
        "metric": "temperature_c",
        "focus_n": "3",
        "focus_mean": "21.0",
        "focus_min": "20.0",
        "focus_max": "22.0",
        "focus_sd": "0.82",
        "focus_trend_per_day": "1.0",
        "baseline_n": "2",
        "baseline_mean": "18.0",
        "baseline_min": "17.0",
        "baseline_max": "19.0",
        "baseline_sd": "1.0",
        "mean_change": "3.0",
        "change_in_baseline_sd": "3.0",
    }
    assert by_key[("Sensor A", "humidity_pct")]["change_in_baseline_sd"] == ""
    dew = by_key[("Sensor A", "dew_point_c")]
    assert (dew["focus_n"], dew["focus_mean"], dew["baseline_mean"]) == (
        "3",
        "10.2",
        "7.4",
    )
    pressure = by_key[("Sensor A", "pressure_kpa")]
    assert (pressure["focus_n"], pressure["focus_mean"]) == ("0", "")
    assert pressure["baseline_mean"] == "101.0"
    assert pressure["mean_change"] == ""
    only_baseline = by_key[("Sensor B", "temperature_c")]
    assert (only_baseline["focus_n"], only_baseline["baseline_mean"]) == ("0", "5.0")
    assert len(rows) == 8


def test_sharp_change_table_sets_focus_events_against_baseline_extremes():
    focus = {"A": to_series(temperatures([(0, 22.0), (10, 18.5), (20, 19.0)]))}
    baseline = {"A": to_series(temperatures([(-600, 20.0), (-590, 21.0)]))}

    rows = csv_rows(build_sharp_changes_csv(focus, baseline, {"A": "Hall"}))

    temperature = next(row for row in rows if row["metric"] == "temperature_c")
    assert temperature == {
        "sensor": "Hall",
        "metric": "temperature_c",
        "focus_max_rise": "0.5",
        "rise_minutes": "10",
        "rise_ended": "12-09 06:20",
        "focus_max_drop": "-3.5",
        "drop_minutes": "10",
        "drop_ended": "12-09 06:10",
        "baseline_max_rise": "1.0",
        "baseline_max_drop": "",
    }
    pressure = next(row for row in rows if row["metric"] == "pressure_kpa")
    assert pressure["focus_max_rise"] == pressure["focus_max_drop"] == ""


def test_sensor_labels_disambiguate_duplicate_names_with_mac():
    names = {"A": "Room", "B": "Room", "C": "Attic"}
    assert sensor_labels(["A", "B", "C"], names.__getitem__) == {
        "A": "Room (A)",
        "B": "Room (B)",
        "C": "Attic",
    }


def test_analysis_input_states_periods_and_leaves_out_empty_sections():
    window = ANALYSIS_WINDOWS["day"]
    now = datetime(2026, 12, 9, 12, 30)
    readings = {"A": RuuviTag(id="A", temperature=21.0, humidity=45.0, pressure=100.9)}
    focus = {"A": [(datetime(2026, 12, 9, 10), 21.0, 45.0, 100.9)]}

    text = build_analysis_input(window, readings, focus, {}, label_for, now)

    titles = [block.partition("\n")[0] for block in text.strip().split("\n\n")]
    assert titles == [
        (
            "Now: 2026-12-09 12:30 local time. Focus period: last day, from "
            "12-08 12:30. Baseline: the 6 days before it: 12-02 12:30 "
            "to 12-08 12:30."
        ),
        "Latest reading per sensor:",
        "Focus vs. baseline, computed from every stored sample:",
        "Sharpest change within 30 minutes, from every stored sample:",
        "Focus period in 30-minute buckets:",
    ]
    live = csv_rows(text.split("\n\n")[1].partition("\n")[2])
    assert live == [
        {
            "mac": "A",
            "sensor": "Sensor A",
            "temperature_c": "21.0",
            "humidity_pct": "45.0",
            "pressure_kpa": "100.9",
            "dew_point_c": "8.6",
        }
    ]

    baseline = {"A": [(datetime(2026, 12, 5, 10), 19.0, 50.0, 101.0)]}
    hour_header = build_analysis_input(
        ANALYSIS_WINDOWS["hour"], readings, {}, {}, label_for, now
    ).partition("\n")[0]
    assert hour_header == (
        "Now: 2026-12-09 12:30 local time. Focus period: last hour, from "
        "12-09 11:30. Baseline: the same hour on the 3 previous days: "
        "12-06 11:30 to 12-06 12:30; 12-07 11:30 to 12-07 12:30; "
        "12-08 11:30 to 12-08 12:30."
    )

    titles = [
        block.partition("\n")[0]
        for block in build_analysis_input(
            ANALYSIS_WINDOWS["week"], {}, {}, baseline, label_for, now
        )
        .strip()
        .split("\n\n")
    ]
    assert titles[1:] == [
        "Focus vs. baseline, computed from every stored sample:",
        "Baseline in 24-hour buckets:",
    ]
