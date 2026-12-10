# SPDX-FileCopyrightText: 2025 Topias Silfverhuth
# SPDX-License-Identifier: MIT

import math
import secrets
import sqlite3
from collections import defaultdict
from collections.abc import Iterator, Mapping
from contextlib import contextmanager
from datetime import datetime
from pathlib import Path

from app.types import RuuviTag

METRIC_COLUMNS = {
    "temperature": "temperature",
    "humidity": "humidity",
    "pressure": "pressure",
}

RETENTION_WINDOW = "-1 years"

type HistoryPoint = tuple[datetime, float | None, float | None, float | None]
SQLITE_TIMEOUT_SECONDS = 5.0


def parse_timestamp(raw: object) -> datetime | None:
    if not isinstance(raw, str):
        return None
    try:
        return datetime.fromisoformat(raw).replace(tzinfo=None)
    except ValueError:
        return None


def format_iso_timestamp(raw: object) -> str | None:
    parsed = parse_timestamp(raw)
    return None if parsed is None else parsed.strftime("%Y-%m-%dT%H:%M:%S")


def finite_or_none(raw: object) -> float | None:
    if raw is None:
        return None
    value = float(raw)
    return value if math.isfinite(value) else None


class ReadingStore:
    def __init__(self, database_path: str | Path) -> None:
        self.database_path = str(database_path)

    @contextmanager
    def _connection(self) -> Iterator[sqlite3.Connection]:
        conn = sqlite3.connect(self.database_path, timeout=SQLITE_TIMEOUT_SECONDS)
        try:
            conn.execute(f"PRAGMA busy_timeout = {int(SQLITE_TIMEOUT_SECONDS * 1000)}")
            with conn:
                yield conn
        finally:
            conn.close()

    def initialize(self) -> None:
        with self._connection() as conn:
            conn.execute("PRAGMA journal_mode = WAL")
            conn.execute(
                """
                CREATE TABLE IF NOT EXISTS data (
                    mac TEXT,
                    temperature FLOAT,
                    humidity FLOAT,
                    pressure FLOAT,
                    date TIMESTAMPTZ
                )
                """
            )
            conn.execute("CREATE INDEX IF NOT EXISTS idx_data_date ON data(date)")
            conn.execute(
                "CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value BLOB)"
            )

    def session_secret(self) -> bytes:
        with self._connection() as conn:
            conn.execute(
                "INSERT OR IGNORE INTO settings (key, value) VALUES ('secret_key', ?)",
                (secrets.token_bytes(32),),
            )
            row = conn.execute(
                "SELECT value FROM settings WHERE key = 'secret_key'"
            ).fetchone()
        return row[0]

    def record_readings(self, tags: Mapping[str, RuuviTag]) -> None:
        if not tags:
            return
        rows = [
            (mac, tag.temperature, tag.humidity, tag.pressure)
            for mac, tag in tags.items()
        ]
        with self._connection() as conn:
            conn.executemany(
                """
                INSERT INTO data (mac, temperature, humidity, pressure, date)
                VALUES (?, ?, ?, ?, datetime('now', 'localtime'))
                """,
                rows,
            )
            conn.execute(
                "DELETE FROM data WHERE date < datetime('now', 'localtime', ?)",
                (RETENTION_WINDOW,),
            )

    def fetch_metric_series(
        self, metric: str, hours: int
    ) -> dict[str, list[tuple[str, float]]]:
        column = METRIC_COLUMNS.get(metric)
        if column is None:
            raise ValueError(f"Unsupported metric: {metric}")
        if hours < 1:
            raise ValueError("hours must be positive")

        window = f"-{hours} hours"
        with self._connection() as conn:
            rows = conn.execute(
                f"""
                SELECT mac, {column}, date
                FROM data
                WHERE date > datetime('now', 'localtime', ?)
                ORDER BY mac, date
                """,
                (window,),
            ).fetchall()

        series: dict[str, list[tuple[str, float]]] = defaultdict(list)
        for mac, value, raw_date in rows:
            timestamp = format_iso_timestamp(raw_date)
            numeric_value = finite_or_none(value)
            if timestamp is None or numeric_value is None:
                continue
            series[str(mac)].append((timestamp, numeric_value))
        return dict(series)

    def fetch_history(
        self, hours: int, *, ending_hours_ago: int = 0
    ) -> dict[str, list[HistoryPoint]]:
        if hours < 1:
            raise ValueError("hours must be positive")
        if ending_hours_ago < 0:
            raise ValueError("ending_hours_ago must be non-negative")

        with self._connection() as conn:
            rows = conn.execute(
                """
                SELECT mac, date, temperature, humidity, pressure
                FROM data
                WHERE date > datetime('now', 'localtime', ?)
                  AND date <= datetime('now', 'localtime', ?)
                ORDER BY mac, date
                """,
                (f"-{ending_hours_ago + hours} hours", f"-{ending_hours_ago} hours"),
            ).fetchall()

        history: dict[str, list[HistoryPoint]] = defaultdict(list)
        for mac, raw_date, temperature, humidity, pressure in rows:
            at = parse_timestamp(raw_date)
            if at is None:
                continue
            history[str(mac)].append(
                (
                    at,
                    finite_or_none(temperature),
                    finite_or_none(humidity),
                    finite_or_none(pressure),
                )
            )
        return dict(history)

    def prune_older_than_weeks(self, weeks: int) -> int:
        if weeks < 0:
            raise ValueError("weeks must be non-negative")
        window = f"-{weeks * 7} days"
        with self._connection() as conn:
            cursor = conn.execute(
                "DELETE FROM data WHERE date < datetime('now', 'localtime', ?)",
                (window,),
            )
            return cursor.rowcount
