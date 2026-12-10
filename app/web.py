# SPDX-FileCopyrightText: 2025 Topias Silfverhuth
# SPDX-License-Identifier: MIT

import hmac
import json
import logging
import math
import secrets
import sqlite3
from collections import defaultdict
from collections.abc import Callable, Iterable, Mapping
from dataclasses import dataclass, field
from datetime import datetime, timedelta
from os import getenv
from time import monotonic

from flask import (
    Flask,
    Response,
    abort,
    flash,
    jsonify,
    redirect,
    render_template,
    request,
    session,
    url_for,
)
from flask_socketio import SocketIO
from pydantic import ValidationError
from werkzeug.datastructures import MultiDict

from app.agent import AnalysisException, AnalysisOutput, analyze_trends
from app.analysis import (
    ANALYSIS_WINDOWS,
    DEFAULT_ANALYSIS_WINDOW,
    Span,
    build_analysis_input,
    resolve_analysis_window,
)
from app.storage import HistoryPoint, ReadingStore
from app.types import GatewayHTTPrequest, RuuviTag

log = logging.getLogger(__name__)

DEFAULT_METRIC = "temperature"
DEFAULT_UPDATE_INTERVAL = 10
DEFAULT_LIVE_STALE_SECONDS = 600
MAX_RANGE_VALUE = 520
MAX_GRAPH_POINTS = 800

ADMIN_ENDPOINTS = frozenset({"admin", "admin_prune", "admin_tags", "admin_logout"})
ADMIN_SESSION_LIFETIME = timedelta(days=90)

INTERVAL_HOURS = {
    "hours": 1,
    "days": 24,
    "weeks": 24 * 7,
}


@dataclass(frozen=True, slots=True)
class MetricSpec:
    slug: str
    label: str
    unit: str


@dataclass(frozen=True, slots=True)
class RangePreset:
    value: int
    interval: str
    label: str


@dataclass(frozen=True, slots=True)
class TimeRange:
    value: int
    interval: str
    hours: int

    @property
    def label(self) -> str:
        if self.value == 1:
            return f"last {self.interval[:-1]}"
        return f"last {self.value} {self.interval}"

    @property
    def axis_unit(self) -> str:
        if self.hours <= 3:
            return "minute"
        if self.hours <= 48:
            return "hour"
        return "day"


METRICS = {
    "temperature": MetricSpec("temperature", "Temperature", "°C"),
    "humidity": MetricSpec("humidity", "Humidity", "%"),
    "pressure": MetricSpec("pressure", "Pressure", "kPa"),
}

RANGE_PRESETS = (
    RangePreset(1, "hours", "1 hour"),
    RangePreset(1, "days", "1 day"),
    RangePreset(1, "weeks", "1 week"),
    RangePreset(4, "weeks", "1 month"),
)


def parse_tag_names(raw: str | None) -> dict[str, str]:
    if not raw or not raw.strip():
        return {}
    try:
        parsed = json.loads(raw)
    except json.JSONDecodeError as exc:
        raise ValueError("TAG_NAMES must be valid JSON") from exc
    if not isinstance(parsed, dict) or not all(
        isinstance(key, str) and isinstance(value, str) for key, value in parsed.items()
    ):
        raise ValueError(
            "TAG_NAMES must be a JSON object mapping MAC addresses to string names"
        )
    return {
        key: stripped for key, value in parsed.items() if (stripped := value.strip())
    }


def parse_non_negative_int(raw: str | None, *, name: str, default: int) -> int:
    if not raw or not raw.strip():
        return default
    try:
        value = int(raw)
    except ValueError as exc:
        raise ValueError(f"{name} must be an integer") from exc
    if value < 0:
        raise ValueError(f"{name} must be non-negative")
    return value


def parse_update_interval(raw: str | None) -> int:
    return parse_non_negative_int(
        raw, name="RUUVIDASH_UPDATE_INTERVAL", default=DEFAULT_UPDATE_INTERVAL
    )


def parse_live_stale_seconds(raw: str | None) -> int:
    return parse_non_negative_int(
        raw, name="RUUVIDASH_LIVE_STALE_SECONDS", default=DEFAULT_LIVE_STALE_SECONDS
    )


@dataclass(slots=True)
class AppConfig:
    database_path: str = "ruuvidata.db"
    update_interval: int = DEFAULT_UPDATE_INTERVAL
    live_stale_seconds: int = DEFAULT_LIVE_STALE_SECONDS
    password: str | None = None
    secret_key: str | None = None
    tag_names: dict[str, str] = field(default_factory=dict)
    cors_allowed_origins: str = "*"
    async_mode: str = "gevent"

    def __post_init__(self) -> None:
        if self.password is not None and not self.password.strip():
            self.password = None

    @classmethod
    def from_env(cls) -> AppConfig:
        return cls(
            database_path=getenv("RUUVIDASH_DATABASE_PATH") or "ruuvidata.db",
            update_interval=parse_update_interval(getenv("RUUVIDASH_UPDATE_INTERVAL")),
            live_stale_seconds=parse_live_stale_seconds(
                getenv("RUUVIDASH_LIVE_STALE_SECONDS")
            ),
            password=getenv("RUUVIDASH_PASSWORD"),
            secret_key=getenv("RUUVIDASH_SECRET_KEY") or None,
            tag_names=parse_tag_names(getenv("TAG_NAMES")),
            cors_allowed_origins=getenv("RUUVIDASH_CORS_ORIGINS") or "*",
        )


def resolve_metric(slug: str) -> MetricSpec:
    return METRICS.get(slug, METRICS[DEFAULT_METRIC])


def parse_time_range(args: MultiDict[str, str]) -> TimeRange:
    raw_value = args.get("value", type=int)
    value = max(1, min(raw_value if raw_value is not None else 1, MAX_RANGE_VALUE))
    interval = args.get("interval", "hours", type=str)
    if interval not in INTERVAL_HOURS:
        interval = "hours"
    return TimeRange(
        value=value, interval=interval, hours=value * INTERVAL_HOURS[interval]
    )


def downsample[T](points: list[T], max_points: int) -> list[T]:
    if max_points < 2 or len(points) <= max_points:
        return points
    step = math.ceil((len(points) - 1) / (max_points - 1))
    thinned = points[::step]
    if thinned[-1] != points[-1]:
        thinned.append(points[-1])
    return thinned


def fetch_spans(
    store: ReadingStore, spans: Iterable[Span]
) -> dict[str, list[HistoryPoint]]:
    history: defaultdict[str, list[HistoryPoint]] = defaultdict(list)
    for span in spans:
        fetched = store.fetch_history(
            span.hours, ending_hours_ago=span.ending_hours_ago
        )
        for mac, points in fetched.items():
            history[mac].extend(points)
    return dict(history)


class UnknownGatewayError(Exception):
    pass


class DashboardState:
    def __init__(
        self,
        config: AppConfig,
        store: ReadingStore,
        clock: Callable[[], float] = monotonic,
    ) -> None:
        self.config = config
        self.store = store
        self.clock = clock
        self.readings: dict[str, RuuviTag] = {}
        self.tag_names: dict[str, str] = dict(config.tag_names)
        self.updates_since_persist = 0
        self.last_updated_at: datetime | None = None
        self.gateway_mac: str | None = None
        # Only sensors with a new reading since the last write are stored, so a
        # sensor that stops reporting isn't recorded again with its last value.
        self.fresh_macs: set[str] = set()
        self.last_gateway_timestamp: dict[str, int] = {}
        self.last_seen_at: dict[str, float] = {}

    def label_for(self, mac: str) -> str:
        return self.tag_names.get(mac) or f"tag {mac}"

    def known_macs(self) -> list[str]:
        return sorted(set(self.readings) | set(self.tag_names))

    def verify_password(self, candidate: str) -> bool:
        if not self.config.password:
            return False
        return hmac.compare_digest(candidate.encode(), self.config.password.encode())

    def serialized_readings(self) -> dict[str, dict[str, float | str | None]]:
        return {
            mac: tag.model_dump(exclude={"timestamp"})
            for mac, tag in self.readings.items()
        }

    def live_readings(self) -> dict[str, RuuviTag]:
        cutoff = self.clock() - self.config.live_stale_seconds
        return {
            mac: tag
            for mac, tag in self.readings.items()
            if self.last_seen_at.get(mac, -math.inf) >= cutoff
        }

    def check_gateway(self, gw_mac: str) -> None:
        if self.gateway_mac is None:
            self.gateway_mac = gw_mac
        elif not hmac.compare_digest(gw_mac.encode(), self.gateway_mac.encode()):
            raise UnknownGatewayError(gw_mac)

    def is_resent(self, mac: str, tag: RuuviTag) -> bool:
        if tag.timestamp is None:
            return False
        if self.last_gateway_timestamp.get(mac) == tag.timestamp:
            return True
        self.last_gateway_timestamp[mac] = tag.timestamp
        return False

    def record_gateway_update(
        self, tags: Mapping[str, RuuviTag]
    ) -> dict[str, dict[str, float | str | None]]:
        for mac, tag in tags.items():
            if self.is_resent(mac, tag):
                continue
            self.readings[mac] = tag.with_pressure_kpa()
            self.fresh_macs.add(mac)
            self.last_seen_at[mac] = self.clock()
        if tags:
            self.last_updated_at = datetime.now().astimezone()

        self.updates_since_persist += 1
        if self.updates_since_persist > self.config.update_interval:
            self.updates_since_persist = 0
            self.persist_fresh_readings()

        return self.serialized_readings()

    def persist_fresh_readings(self) -> None:
        fresh = {mac: self.readings[mac] for mac in sorted(self.fresh_macs)}
        if stale := sorted(set(self.readings) - self.fresh_macs):
            log.info(
                "No new readings since last write, not storing: %s", ", ".join(stale)
            )
        try:
            self.store.record_readings(fresh)
        except sqlite3.Error:
            log.exception("Failed to persist sensor readings")
            return
        self.fresh_macs.clear()
        log.info("Persisted %d sensor readings", len(fresh))


def create_app(
    config: AppConfig | None = None,
    *,
    analyzer: Callable[[str], AnalysisOutput] = analyze_trends,
) -> tuple[Flask, SocketIO]:
    cfg = config if config is not None else AppConfig.from_env()
    store = ReadingStore(cfg.database_path)
    store.initialize()
    state = DashboardState(cfg, store)

    base_secret = cfg.secret_key.encode() if cfg.secret_key else store.session_secret()

    flask_app = Flask(__name__)
    flask_app.config.update(
        # Mixing in the password means changing it signs out every existing session.
        SECRET_KEY=hmac.digest(base_secret, (cfg.password or "").encode(), "sha256"),
        SESSION_COOKIE_NAME="__Host-ruuvidash-admin",
        SESSION_COOKIE_HTTPONLY=True,
        SESSION_COOKIE_SECURE=True,
        SESSION_COOKIE_SAMESITE="Strict",
        PERMANENT_SESSION_LIFETIME=ADMIN_SESSION_LIFETIME,
        SESSION_REFRESH_EACH_REQUEST=False,
    )
    socketio = SocketIO(
        flask_app,
        cors_allowed_origins=cfg.cors_allowed_origins,
        async_mode=cfg.async_mode,
    )
    flask_app.extensions["dashboard_state"] = state
    flask_app.extensions["socketio"] = socketio

    def is_admin_authenticated() -> bool:
        return bool(cfg.password) and session.get("admin_authenticated") is True

    def csrf_token() -> str:
        if "csrf_token" not in session:
            session["csrf_token"] = secrets.token_urlsafe(32)
        return session["csrf_token"]

    def has_valid_csrf_token(submitted: str) -> bool:
        expected = session.get("csrf_token")
        return bool(expected) and hmac.compare_digest(
            expected.encode(), submitted.encode()
        )

    flask_app.jinja_env.globals["csrf_token"] = csrf_token

    @flask_app.before_request
    def guard_admin_requests() -> None:
        if request.endpoint not in ADMIN_ENDPOINTS:
            return
        if not cfg.password:
            abort(404)
        if request.method == "POST" and not has_valid_csrf_token(
            request.form.get("csrf_token", "")
        ):
            abort(403)

    @flask_app.after_request
    def protect_admin_response(response: Response) -> Response:
        if request.endpoint in ADMIN_ENDPOINTS:
            response.cache_control.no_store = True
            response.headers["Referrer-Policy"] = "no-referrer"
            response.headers["Content-Security-Policy"] = (
                "frame-ancestors 'none'; form-action 'self'; base-uri 'none'"
            )
        return response

    def is_analysis_authorized() -> bool:
        if is_admin_authenticated() and has_valid_csrf_token(
            request.headers.get("X-CSRF-Token", "")
        ):
            return True
        return state.verify_password(request.form.get("password", ""))

    def unauthenticated_admin_response() -> tuple[str, int]:
        return (
            render_template("admin.html", active="admin", authenticated=False),
            401,
        )

    def run_analysis(csv_data: str) -> tuple[Response, int]:
        try:
            result = analyzer(csv_data)
            return jsonify({"status": "success", "data": result.model_dump()}), 200
        except AnalysisException as exc:
            log.warning("AI analysis failed: %s", exc)
            return jsonify({"status": "error", "message": str(exc)}), 502
        except Exception:
            log.exception("Unexpected error during AI analysis")
            return jsonify({"status": "error", "message": "Internal server error"}), 500

    @flask_app.route("/")
    @flask_app.route("/dashboard")
    def dashboard() -> str:
        last_updated = (
            state.last_updated_at.isoformat() if state.last_updated_at else None
        )
        return render_template(
            "dashboard.html",
            data=state.serialized_readings(),
            tag_names=state.tag_names,
            last_updated=last_updated,
            analysis_enabled=bool(cfg.password),
            analysis_windows=ANALYSIS_WINDOWS.values(),
            analysis_default=DEFAULT_ANALYSIS_WINDOW,
            analysis_csrf_token=csrf_token() if is_admin_authenticated() else None,
            active="dashboard",
        )

    @flask_app.route("/graph")
    @flask_app.route("/graph/")
    @flask_app.route("/graph/<item>")
    def graph(item: str = DEFAULT_METRIC) -> str | tuple[Response, int]:
        metric = resolve_metric(item)
        time_range = parse_time_range(request.args)
        try:
            raw_series = store.fetch_metric_series(metric.slug, time_range.hours)
        except sqlite3.Error:
            log.exception("Failed to read metric history for %s", metric.slug)
            return jsonify({"status": "error", "message": "Database error"}), 500

        series = [
            {
                "mac": mac,
                "label": state.label_for(mac),
                "points": downsample(points, MAX_GRAPH_POINTS),
            }
            for mac, points in sorted(raw_series.items())
        ]
        presets = [
            {
                "value": preset.value,
                "interval": preset.interval,
                "label": preset.label,
                "active": (
                    preset.value == time_range.value
                    and preset.interval == time_range.interval
                ),
            }
            for preset in RANGE_PRESETS
        ]

        return render_template(
            "graph.html",
            series=series,
            active=metric.slug,
            metric_label=metric.label,
            unit=metric.unit,
            value=time_range.value,
            interval=time_range.interval,
            presets=presets,
            range_label=time_range.label,
            time_unit=time_range.axis_unit,
            point_count=sum(len(entry["points"]) for entry in series),
        )

    @flask_app.route("/analyze", methods=["POST"])
    def analyze() -> tuple[Response, int]:
        if not is_analysis_authorized():
            return jsonify({"status": "error", "message": "Invalid password"}), 401

        window = resolve_analysis_window(request.args.get("window"))
        try:
            focus = store.fetch_history(window.focus_hours)
            baseline = fetch_spans(store, window.baseline_spans)
        except sqlite3.Error:
            log.exception("Failed to read history for analysis")
            return jsonify({"status": "error", "message": "Database error"}), 500

        live = state.live_readings()
        if not live and not focus and not baseline:
            return (
                jsonify({"status": "error", "message": "No readings to analyze yet"}),
                400,
            )

        analysis_input = build_analysis_input(
            window, live, focus, baseline, state.label_for, datetime.now()
        )
        return run_analysis(analysis_input)

    @flask_app.route("/supersecretadmin", methods=["GET", "POST"])
    def admin() -> str | Response | tuple[str, int]:
        if request.method == "POST":
            passwd = request.form.get("pass", "", type=str)
            if state.verify_password(passwd):
                session.clear()
                session.permanent = True
                session["admin_authenticated"] = True
                return redirect(url_for("admin"), code=303)
            return (
                render_template(
                    "admin.html",
                    active="admin",
                    authenticated=False,
                    login_error=True,
                ),
                401,
            )

        if not is_admin_authenticated():
            return render_template("admin.html", active="admin", authenticated=False)

        session.modified = True
        return render_template(
            "admin.html",
            active="admin",
            authenticated=True,
            macs=state.known_macs(),
            tag_names=state.tag_names,
        )

    @flask_app.route("/supersecretadmin/prune", methods=["POST"])
    def admin_prune() -> Response | tuple[str, int]:
        if not is_admin_authenticated():
            return unauthenticated_admin_response()

        weeks = request.form.get("weeks", type=int)
        if weeks is None or weeks < 0:
            flash("Enter a non-negative number of weeks.", "error")
            return redirect(url_for("admin"), code=303)

        try:
            deleted = store.prune_older_than_weeks(weeks)
        except sqlite3.Error:
            log.exception("Failed to prune readings older than %d weeks", weeks)
            flash("Failed to delete old readings.", "error")
            return redirect(url_for("admin"), code=303)

        log.info("Deleted %d readings older than %d weeks", deleted, weeks)
        reading_word = "reading" if deleted == 1 else "readings"
        week_word = "week" if weeks == 1 else "weeks"
        flash(
            f"Removed {deleted} {reading_word} older than {weeks} {week_word}.",
            "success",
        )
        return redirect(url_for("admin"), code=303)

    @flask_app.route("/supersecretadmin/tags", methods=["POST"])
    def admin_tags() -> Response | tuple[str, int]:
        if not is_admin_authenticated():
            return unauthenticated_admin_response()

        updated = 0
        for mac in state.known_macs():
            name = request.form.get(f"tag:{mac}", "", type=str).strip()
            if name and state.tag_names.get(mac) != name:
                state.tag_names[mac] = name
                updated += 1

        message = "Sensor names updated." if updated else "No sensor names changed."
        flash(message, "success")
        return redirect(url_for("admin"), code=303)

    @flask_app.route("/supersecretadmin/logout", methods=["POST"])
    def admin_logout() -> Response:
        session.clear()
        return redirect(url_for("admin"), code=303)

    @flask_app.route("/request", methods=["POST"])
    def request_data() -> tuple[Response, int]:
        payload = request.get_json(silent=True)
        if not isinstance(payload, dict):
            return jsonify({"status": "error", "message": "Invalid JSON payload"}), 400

        log.debug("Received gateway payload: %s", payload)
        try:
            gateway_req = GatewayHTTPrequest.model_validate(payload)
        except ValidationError as exc:
            return jsonify({"status": "error", "message": str(exc)}), 400

        try:
            state.check_gateway(gateway_req.data.gw_mac)
        except UnknownGatewayError:
            log.warning(
                "Rejected data from unknown gateway %s", gateway_req.data.gw_mac
            )
            return jsonify({"status": "error", "message": "Unknown gateway"}), 403

        packets = state.record_gateway_update(gateway_req.data.tags)
        socketio.emit("data_update", packets)
        return jsonify({"status": "success", "data": packets}), 200

    return flask_app, socketio
