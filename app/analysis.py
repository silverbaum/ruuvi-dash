# SPDX-FileCopyrightText: 2025 Topias Silfverhuth
# SPDX-License-Identifier: MIT

import csv
import io
import math
import statistics
from collections import Counter, defaultdict, deque
from collections.abc import Callable, Iterable, Mapping, Sequence
from dataclasses import dataclass
from datetime import datetime, timedelta

from app.storage import HistoryPoint
from app.types import RuuviTag

SHARP_CHANGE_WINDOW = timedelta(minutes=30)
EPOCH = datetime(2000, 1, 1)
SECONDS_PER_HOUR = 3600
SHORT_TIME = "%m-%d %H:%M"
SPAN_UNITS = ((24 * 7, "week"), (24, "day"), (1, "hour"))
SAME_HOUR_DAYS = 3
MAGNUS_B = 17.62
MAGNUS_C = 243.12

type History = Mapping[str, Sequence[HistoryPoint]]
type LabelFor = Callable[[str], str]
type Cell = float | int | str


@dataclass(frozen=True, slots=True)
class Span:
    hours: int
    ending_hours_ago: int

    def bounds(self, now: datetime) -> tuple[datetime, datetime]:
        end = now - timedelta(hours=self.ending_hours_ago)
        return end - timedelta(hours=self.hours), end


@dataclass(frozen=True, slots=True)
class AnalysisWindow:
    slug: str
    label: str
    focus_hours: int
    baseline_label: str
    baseline_spans: tuple[Span, ...]
    focus_bucket_minutes: int
    baseline_bucket_minutes: int

    @property
    def lookback_hours(self) -> int:
        return max(span.hours + span.ending_hours_ago for span in self.baseline_spans)

    @property
    def description(self) -> str:
        return f"{self.label} compared with {self.baseline_label}"

    @property
    def trend_hours(self) -> int:
        return 1 if self.focus_hours < 24 else 24

    @property
    def trend_unit(self) -> str:
        return "hour" if self.trend_hours == 1 else "day"


@dataclass(frozen=True, slots=True)
class Metric:
    name: str
    digits: int


@dataclass(frozen=True, slots=True)
class Series:
    seconds: list[float]
    values: list[float]


@dataclass(frozen=True, slots=True)
class MetricStats:
    count: int
    mean: float
    low: float
    high: float
    sd: float
    trend: float | None


@dataclass(frozen=True, slots=True)
class Change:
    amount: float
    start: datetime
    end: datetime

    @property
    def minutes(self) -> int:
        return round((self.end - self.start).total_seconds() / 60)


TEMPERATURE = Metric("temperature_c", 1)
HUMIDITY = Metric("humidity_pct", 1)
PRESSURE = Metric("pressure_kpa", 2)
DEW_POINT = Metric("dew_point_c", 1)
MEASURED_METRICS = (TEMPERATURE, HUMIDITY, PRESSURE)
COMPARED_METRICS = (*MEASURED_METRICS, DEW_POINT)
NO_BUCKET: tuple[Cell, ...] = ("", "", "")

type SensorSeries = Mapping[Metric, Series]
type Period = Mapping[str, SensorSeries]


def format_span(hours: int) -> str:
    unit_hours, unit = next(
        (unit_hours, unit) for unit_hours, unit in SPAN_UNITS if hours % unit_hours == 0
    )
    count = hours // unit_hours
    return f"{count} {unit}" if count == 1 else f"{count} {unit}s"


def preceding_window(
    slug: str,
    label: str,
    focus_hours: int,
    lookback_hours: int,
    focus_bucket_minutes: int,
    baseline_bucket_minutes: int,
) -> AnalysisWindow:
    baseline_hours = lookback_hours - focus_hours
    return AnalysisWindow(
        slug,
        label,
        focus_hours,
        baseline_label=f"the {format_span(baseline_hours)} before it",
        baseline_spans=(Span(baseline_hours, focus_hours),),
        focus_bucket_minutes=focus_bucket_minutes,
        baseline_bucket_minutes=baseline_bucket_minutes,
    )


ANALYSIS_WINDOWS = {
    window.slug: window
    for window in (
        AnalysisWindow(
            "hour",
            "Last hour",
            1,
            baseline_label=f"the same hour on the {SAME_HOUR_DAYS} previous days",
            baseline_spans=tuple(
                Span(1, 24 * day) for day in range(SAME_HOUR_DAYS, 0, -1)
            ),
            focus_bucket_minutes=5,
            baseline_bucket_minutes=15,
        ),
        preceding_window("day", "Last day", 24, 24 * 7, 30, 6 * 60),
        preceding_window("week", "Last week", 24 * 7, 24 * 7 * 4, 3 * 60, 24 * 60),
        preceding_window("month", "Last month", 24 * 28, 24 * 56, 12 * 60, 24 * 60),
    )
}
DEFAULT_ANALYSIS_WINDOW = ANALYSIS_WINDOWS["week"]


def resolve_analysis_window(slug: str | None) -> AnalysisWindow:
    return ANALYSIS_WINDOWS.get(slug or "", DEFAULT_ANALYSIS_WINDOW)


def format_minutes(minutes: int) -> str:
    if minutes % 60:
        return f"{minutes}-minute"
    return f"{minutes // 60}-hour"


def dew_point(temperature: float | None, humidity: float | None) -> float | None:
    if temperature is None or humidity is None or humidity <= 0:
        return None
    gamma = math.log(humidity / 100) + MAGNUS_B * temperature / (MAGNUS_C + temperature)
    return MAGNUS_C * gamma / (MAGNUS_B - gamma)


def seconds_since_epoch(at: datetime) -> float:
    return (at - EPOCH).total_seconds()


def moment(seconds: float) -> datetime:
    return EPOCH + timedelta(seconds=seconds)


def series_of(seconds: Sequence[float], values: Sequence[float | None]) -> Series:
    return Series(
        [at for at, value in zip(seconds, values, strict=True) if value is not None],
        [value for value in values if value is not None],
    )


def to_series(points: Sequence[HistoryPoint]) -> SensorSeries:
    seconds = [seconds_since_epoch(point[0]) for point in points]
    temperatures = [point[1] for point in points]
    humidities = [point[2] for point in points]
    pressures = [point[3] for point in points]
    dew_points = [
        dew_point(temperature, humidity)
        for temperature, humidity in zip(temperatures, humidities, strict=True)
    ]
    columns = (temperatures, humidities, pressures, dew_points)
    return {
        metric: series_of(seconds, column)
        for metric, column in zip(COMPARED_METRICS, columns, strict=True)
    }


def series_for(period: Period, mac: str, metric: Metric) -> Series:
    return period[mac][metric] if mac in period else Series([], [])


def slope_per_second(
    seconds: Sequence[float], deviations: Sequence[float]
) -> float | None:
    mean_second = statistics.fmean(seconds)
    elapsed = [at - mean_second for at in seconds]
    spread = math.sumprod(elapsed, elapsed)
    if spread == 0:
        return None
    return math.sumprod(elapsed, deviations) / spread


def metric_stats(series: Series, trend_hours: int) -> MetricStats | None:
    values = series.values
    if not values:
        return None
    mean = statistics.fmean(values)
    deviations = [value - mean for value in values]
    slope = slope_per_second(series.seconds, deviations)
    return MetricStats(
        count=len(values),
        mean=mean,
        low=min(values),
        high=max(values),
        sd=math.sqrt(math.sumprod(deviations, deviations) / len(values)),
        trend=None if slope is None else slope * trend_hours * SECONDS_PER_HOUR,
    )


def as_change(series: Series, amount: float, start: int, end: int) -> Change | None:
    if amount == 0:
        return None
    return Change(amount, moment(series.seconds[start]), moment(series.seconds[end]))


def sharpest_changes(
    series: Series, window: timedelta
) -> tuple[Change | None, Change | None]:
    seconds, values = series.seconds, series.values
    span = window.total_seconds()
    lows: deque[int] = deque()
    highs: deque[int] = deque()
    rise = drop = (0.0, 0, 0)
    for index, (at, value) in enumerate(zip(seconds, values, strict=True)):
        earliest = at - span
        while lows and seconds[lows[0]] < earliest:
            lows.popleft()
        while highs and seconds[highs[0]] < earliest:
            highs.popleft()
        if lows and value - values[lows[0]] > rise[0]:
            rise = (value - values[lows[0]], lows[0], index)
        if highs and value - values[highs[0]] < drop[0]:
            drop = (value - values[highs[0]], highs[0], index)
        while lows and values[lows[-1]] >= value:
            lows.pop()
        lows.append(index)
        while highs and values[highs[-1]] <= value:
            highs.pop()
        highs.append(index)
    return as_change(series, *rise), as_change(series, *drop)


def bucket_summaries(
    series: Series, width: float, digits: int
) -> dict[int, list[Cell]]:
    groups: defaultdict[int, list[float]] = defaultdict(list)
    for at, value in zip(series.seconds, series.values, strict=True):
        groups[int(at // width)].append(value)
    return {
        index: [
            rounded(statistics.fmean(values), digits),
            rounded(min(values), digits),
            rounded(max(values), digits),
        ]
        for index, values in groups.items()
    }


def rounded(value: float | None, digits: int) -> Cell:
    return "" if value is None else round(value, digits)


def sensor_labels(macs: Iterable[str], label_for: LabelFor) -> dict[str, str]:
    labels = {mac: label_for(mac) for mac in macs}
    counts = Counter(labels.values())
    return {
        mac: label if counts[label] == 1 else f"{label} ({mac})"
        for mac, label in labels.items()
    }


def write_csv(header: Iterable[str], rows: Iterable[Iterable[Cell]]) -> str:
    buffer = io.StringIO()
    writer = csv.writer(buffer, lineterminator="\n")
    writer.writerow(header)
    writer.writerows(rows)
    return buffer.getvalue()


def build_live_csv(readings: Mapping[str, RuuviTag], labels: Mapping[str, str]) -> str:
    return write_csv(
        ["mac", "sensor", *(metric.name for metric in COMPARED_METRICS)],
        (
            [
                mac,
                labels[mac],
                tag.temperature if tag.temperature is not None else "",
                tag.humidity if tag.humidity is not None else "",
                tag.pressure if tag.pressure is not None else "",
                rounded(dew_point(tag.temperature, tag.humidity), DEW_POINT.digits),
            ]
            for mac, tag in sorted(readings.items())
        ),
    )


def stats_cells(stats: MetricStats | None, digits: int, with_trend: bool) -> list[Cell]:
    width = 6 if with_trend else 5
    if stats is None:
        return [0, *[""] * (width - 1)]
    cells: list[Cell] = [
        stats.count,
        rounded(stats.mean, digits),
        rounded(stats.low, digits),
        rounded(stats.high, digits),
        rounded(stats.sd, digits + 1),
    ]
    if with_trend:
        cells.append(rounded(stats.trend, digits + 1))
    return cells


def change_cells(
    focus: MetricStats | None, baseline: MetricStats | None, digits: int
) -> list[Cell]:
    if focus is None or baseline is None:
        return ["", ""]
    change = focus.mean - baseline.mean
    in_sd = change / baseline.sd if baseline.sd > 0 else None
    return [rounded(change, digits), rounded(in_sd, 1)]


def build_comparison_csv(
    window: AnalysisWindow,
    focus: Period,
    baseline: Period,
    labels: Mapping[str, str],
) -> str:
    rows = []
    for mac in sorted(set(focus) | set(baseline)):
        for metric in COMPARED_METRICS:
            focus_stats = metric_stats(
                series_for(focus, mac, metric), window.trend_hours
            )
            baseline_stats = metric_stats(
                series_for(baseline, mac, metric), window.trend_hours
            )
            rows.append(
                [
                    labels[mac],
                    metric.name,
                    *stats_cells(focus_stats, metric.digits, with_trend=True),
                    *stats_cells(baseline_stats, metric.digits, with_trend=False),
                    *change_cells(focus_stats, baseline_stats, metric.digits),
                ]
            )
    return write_csv(
        [
            "sensor",
            "metric",
            "focus_n",
            "focus_mean",
            "focus_min",
            "focus_max",
            "focus_sd",
            f"focus_trend_per_{window.trend_unit}",
            "baseline_n",
            "baseline_mean",
            "baseline_min",
            "baseline_max",
            "baseline_sd",
            "mean_change",
            "change_in_baseline_sd",
        ],
        rows,
    )


def change_detail(change: Change | None, digits: int) -> list[Cell]:
    if change is None:
        return ["", "", ""]
    return [
        rounded(change.amount, digits),
        change.minutes,
        change.end.strftime(SHORT_TIME),
    ]


def build_sharp_changes_csv(
    focus: Period,
    baseline: Period,
    labels: Mapping[str, str],
) -> str:
    rows = []
    for mac in sorted(focus):
        for metric in MEASURED_METRICS:
            focus_rise, focus_drop = sharpest_changes(
                focus[mac][metric], SHARP_CHANGE_WINDOW
            )
            baseline_rise, baseline_drop = sharpest_changes(
                series_for(baseline, mac, metric), SHARP_CHANGE_WINDOW
            )
            rows.append(
                [
                    labels[mac],
                    metric.name,
                    *change_detail(focus_rise, metric.digits),
                    *change_detail(focus_drop, metric.digits),
                    rounded(
                        baseline_rise.amount if baseline_rise else None, metric.digits
                    ),
                    rounded(
                        baseline_drop.amount if baseline_drop else None, metric.digits
                    ),
                ]
            )
    return write_csv(
        [
            "sensor",
            "metric",
            "focus_max_rise",
            "rise_minutes",
            "rise_ended",
            "focus_max_drop",
            "drop_minutes",
            "drop_ended",
            "baseline_max_rise",
            "baseline_max_drop",
        ],
        rows,
    )


def build_buckets_csv(period: Period, labels: Mapping[str, str], minutes: int) -> str:
    width = minutes * 60
    rows = []
    for mac in sorted(period):
        summaries = [
            bucket_summaries(period[mac][metric], width, metric.digits)
            for metric in MEASURED_METRICS
        ]
        for index in sorted(set().union(*summaries)):
            rows.append(
                [
                    moment(index * width).strftime(SHORT_TIME),
                    labels[mac],
                    *(
                        cell
                        for summary in summaries
                        for cell in summary.get(index, NO_BUCKET)
                    ),
                ]
            )
    return write_csv(
        [
            "start",
            "sensor",
            *(
                f"{metric.name}_{stat}"
                for metric in MEASURED_METRICS
                for stat in ("mean", "min", "max")
            ),
        ],
        rows,
    )


def build_analysis_input(
    window: AnalysisWindow,
    readings: Mapping[str, RuuviTag],
    focus_points: History,
    baseline_points: History,
    label_for: LabelFor,
    now: datetime,
) -> str:
    focus = {mac: to_series(points) for mac, points in focus_points.items()}
    baseline = {mac: to_series(points) for mac, points in baseline_points.items()}
    labels = sensor_labels(set(readings) | set(focus) | set(baseline), label_for)
    focus_start = now - timedelta(hours=window.focus_hours)
    baseline_ranges = "; ".join(
        f"{start:{SHORT_TIME}} to {end:{SHORT_TIME}}"
        for start, end in (span.bounds(now) for span in window.baseline_spans)
    )
    header = (
        f"Now: {now:%Y-%m-%d %H:%M} local time. "
        f"Focus period: {window.label.lower()}, from {focus_start:{SHORT_TIME}}. "
        f"Baseline: {window.baseline_label}: {baseline_ranges}.\n"
    )
    sections = [header]
    if readings:
        sections.append(
            "Latest reading per sensor:\n" + build_live_csv(readings, labels)
        )
    if focus or baseline:
        sections.append(
            "Focus vs. baseline, computed from every stored sample:\n"
            + build_comparison_csv(window, focus, baseline, labels)
        )
    if focus:
        sections.append(
            f"Sharpest change within {SHARP_CHANGE_WINDOW.seconds // 60} minutes, "
            "from every stored sample:\n"
            + build_sharp_changes_csv(focus, baseline, labels)
        )
        sections.append(
            f"Focus period in {format_minutes(window.focus_bucket_minutes)} buckets:\n"
            + build_buckets_csv(focus, labels, window.focus_bucket_minutes)
        )
    if baseline:
        sections.append(
            f"Baseline in {format_minutes(window.baseline_bucket_minutes)} buckets:\n"
            + build_buckets_csv(baseline, labels, window.baseline_bucket_minutes)
        )
    return "\n".join(sections)
