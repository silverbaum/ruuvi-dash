# SPDX-FileCopyrightText: 2025 Topias Silfverhuth
# SPDX-License-Identifier: MIT

import hmac
import json
import logging
import secrets
import sqlite3
from datetime import timedelta
from os import getenv
from time import monotonic

import pandas as pd
from dotenv import load_dotenv
from flask import (
    Flask,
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

from app.types import GatewayHTTPrequest, RuuviTag

_ = load_dotenv()

from app.agent import AnalysisException, analyze_trends

app = Flask(__name__)
app.secret_key = getenv("RUUVIDASH_SECRET_KEY") or secrets.token_hex(32)
socketio = SocketIO(app, cors_allowed_origins="*", async_mode="gevent")

log = logging.getLogger(__name__)
logging.basicConfig(level=logging.DEBUG)

dbconn = sqlite3.connect(getenv("RUUVIDASH_DATABASE_PATH", "ruuvidata.db"))
cur = dbconn.cursor()
_ = cur.execute(
    "CREATE TABLE IF NOT EXISTS data(mac text, temperature float, humidity float, pressure float, date timestamptz)"
)
_ = cur.execute("CREATE TABLE IF NOT EXISTS settings(key text PRIMARY KEY, value blob)")
_ = cur.execute(
    "INSERT OR IGNORE INTO settings(key, value) VALUES ('secret_key', ?)",
    (secrets.token_bytes(32),),
)
dbconn.commit()
stored_secret: bytes = cur.execute(
    "SELECT value FROM settings WHERE key = 'secret_key'"
).fetchone()[0]

# Since the Ruuvi Gateway sends data very unpredictably
# This interval is just how many requests to skip before
# committing one to the database
UPDATE_INTERVAL: int = int(getenv("RUUVIDASH_UPDATE_INTERVAL", "10"))
ADMIN_PASSWORD: str | None = getenv("RUUVIDASH_PASSWORD")
ANALYSIS_PASSWORD: str | None = getenv("RUUVIDASH_PASSWORD")


def check_analysis_password() -> bool:
    """True if the request carries the correct analysis password.
    Locked out entirely (returns False) if RUUVIDASH_ANALYSIS_PASSWORD isn't set."""
    if not ANALYSIS_PASSWORD:
        return False
    supplied = request.headers.get("X-Analysis-Password", "")
    return hmac.compare_digest(supplied, ANALYSIS_PASSWORD)

# Mixing in the password means changing it signs out every existing session.
app.config.update(
    SECRET_KEY=hmac.digest(stored_secret, (ADMIN_PASSWORD or "").encode(), "sha256"),
    SESSION_COOKIE_NAME="__Host-ruuvidash-admin",
    SESSION_COOKIE_SECURE=True,
    SESSION_COOKIE_SAMESITE="Strict",
    PERMANENT_SESSION_LIFETIME=timedelta(days=90),
    SESSION_REFRESH_EACH_REQUEST=False,
)


updata_counter: int = 0

# Sensor display names, keyed by mac address so they don't depend on
# gateway report order. Missing entries fall back to f"tag {mac}".
tag_names: dict[str, str] = json.loads(getenv("TAG_NAMES", "{}"))
RTags: dict[str, RuuviTag] = {}
# Macs that delivered a new reading since the last database write. Only these
# get stored, so a tag that stops reporting (out of range, battery dead, taken
# away) isn't recorded over and over with its last known value.
fresh_tags: set[str] = set()
# Last gateway timestamp seen per tag, to spot the gateway resending an old reading.
last_tag_timestamp: dict[str, int] = {}
# time.monotonic() of each tag's last new reading, and how old one may be
# before the tag counts as gone for "live" purposes.
tag_last_seen: dict[str, float] = {}
LIVE_STALE_SECONDS: int = int(getenv("RUUVIDASH_LIVE_STALE_SECONDS", "600"))

gateway_mac: str | None = None

# Metric slug -> (heading, unit) used by the graph page.
METRICS = {
    "temperature": ("Temperature", "°C"),
    "humidity": ("Humidity", "%"),
    "pressure": ("Pressure", "kPa"),
}

# (value, interval, button label) for the graph page range selector.
PRESETS = [
    (1, "hours", "1 hour"),
    (1, "days", "1 day"),
    (1, "weeks", "1 week"),
    (4, "weeks", "1 month"),
]

# Upper bound on points drawn per sensor; longer ranges get thinned out.
MAX_POINTS = 800


def tag_label(mac: str) -> str:
    """Display name for a sensor, falling back to its mac address."""
    return tag_names.get(mac) or f"tag {mac}"


# How far back the AI analysis looks to establish each sensor's normal range.
ANALYSIS_DAYS: int = max(1, int(getenv("RUUVIDASH_ANALYSIS_DAYS", "30")))
# Hours of hourly-mean detail sent for the most recent period.
ANALYSIS_RECENT_HOURS = 48


def build_analysis_input(
    metrics: list[str], window_hours: int, focus: str | None = None
) -> str | None:
    """Summarize stored readings into a compact text for the AI analysis.

    The raw table holds a sample every few seconds, far too much to send.
    Instead this produces, per named sensor:
      - long-term min/mean/max per day (or per week for windows > 60 days),
      - hourly means for the last ANALYSIS_RECENT_HOURS hours,
      - the latest reading.
    Returns None when there's no data in the window."""
    cols = ", ".join(metrics)
    df = pd.read_sql(
        f"SELECT mac, {cols}, date FROM data "
        f"WHERE date > datetime('now', 'localtime', '-{int(window_hours)} hours') ORDER BY date;",
        dbconn,
    )
    if df.empty:
        return None

    df["date"] = pd.to_datetime(df["date"], errors="coerce")
    df = df.dropna(subset=["date"])
    df["sensor"] = df["mac"].map(tag_label)

    long_freq, long_label = ("D", "day") if window_hours <= 60 * 24 else ("W", "week_ending")
    window_days = round(window_hours / 24)

    sections: list[str] = []
    if focus:
        sections.append(f"Focus of this analysis: {focus}.")
    sections.append(
        f"Analysis window: last {window_days} days, "
        f"from {df['date'].min():%Y-%m-%d %H:%M} to {df['date'].max():%Y-%m-%d %H:%M} (local time)."
    )

    # Sensor legend with latest readings.
    latest = df.groupby("mac").tail(1)
    legend = ["mac,name,last_seen," + ",".join(metrics)]
    for row in latest.itertuples(index=False):
        mac = str(row.mac)
        name = tag_names.get(mac) or "(unnamed, location unknown)"
        values = ",".join(f"{getattr(row, m):.2f}" for m in metrics)
        legend.append(f"{mac},{name},{row.date:%Y-%m-%d %H:%M},{values}")
    sections.append("## Sensors and latest readings\n" + "\n".join(legend))

    # Long-term per-day / per-week statistics.
    grouped = df.set_index("date").groupby(
        ["sensor", pd.Grouper(freq=long_freq)]
    )
    stats = grouped[metrics].agg(["min", "mean", "max"]).round(1)
    stats.columns = [f"{m}_{s}" for m, s in stats.columns]
    stats["samples"] = grouped.size()
    stats = stats.dropna(how="all", subset=[c for c in stats.columns if c != "samples"])
    stats = stats.reset_index().rename(columns={"date": long_label})
    stats[long_label] = stats[long_label].dt.strftime("%Y-%m-%d")
    sections.append(
        f"## Long-term statistics per {'day' if long_freq == 'D' else 'week'}\n" + stats.to_csv(index=False).strip()
    )

    # Recent hourly means.
    cutoff = df["date"].max() - pd.Timedelta(hours=ANALYSIS_RECENT_HOURS)
    recent = (
        df[df["date"] > cutoff]
        .set_index("date")
        .groupby(["sensor", pd.Grouper(freq="h")])[metrics]
        .mean()
        .round(2)
        .dropna(how="all")
        .reset_index()
        .rename(columns={"date": "hour"})
    )
    recent["hour"] = recent["hour"].dt.strftime("%Y-%m-%d %H:00")
    sections.append(
        f"## Hourly means, last {ANALYSIS_RECENT_HOURS} hours\n"
        + recent.to_csv(index=False).strip()
    )

    return "\n\n".join(sections)


def update_database():
    try:
        for mac in sorted(fresh_tags):
            tag = RTags[mac]
            cur.execute(
                "INSERT INTO data(mac, temperature, humidity, pressure, date) VALUES (?, ?, ?, ?, datetime('now', 'localtime'));",
                (mac, tag.temperature, tag.humidity, tag.pressure),
            )
        stale = sorted(set(RTags) - fresh_tags)
        if stale:
            log.info(" No new readings since last write, not storing: %s", ", ".join(stale))
        fresh_tags.clear()
        cur.execute(
            "DELETE FROM data WHERE date < datetime('now', 'localtime', '-1 years');"
        )
        dbconn.commit()
        log.info(" Inserted data into db")
    except Exception as e:
        log.error(" Data collection failed: %s" % e)


def update_data(data: dict[str, RuuviTag]) -> dict[str, dict[str, float | str]]:
    global RTags
    global updata_counter

    for mac, tag in data.items():
        if tag.timestamp is not None:
            if last_tag_timestamp.get(mac) == tag.timestamp:
                continue  # gateway resent a reading we already have
            last_tag_timestamp[mac] = tag.timestamp
        fresh_tags.add(mac)
        tag_last_seen[mac] = monotonic()
        RTags[mac] = RuuviTag(
            id=tag.id,
            temperature=tag.temperature or 0.0,
            humidity=tag.humidity or 0.0,
            pressure=(tag.pressure / 1000.0) or 0.0,
        )

    packets = {mac: tag.model_dump() for (mac, tag) in RTags.items()}

    updata_counter += 1
    if updata_counter > UPDATE_INTERVAL:
        update_database()
        updata_counter = 0
    socketio.emit("data_update", packets)
    return packets


"""ROUTES"""


@app.route("/graph/<item>")
def graph(item):
    try:
        if item not in METRICS:
            item = "temperature"
        metric_label, unit = METRICS[item]

        interval = request.args.get("interval", "hours", type=str)
        if interval not in ("hours", "days", "weeks"):
            interval = "hours"

        timevalue = request.args.get("value", 6 if interval == "hours" else 1, type=int)
        timevalue = max(1, min(timevalue or 1, 520))

        log.debug(f"item: {item}, timevalue: {timevalue}, interval: {interval}")


        time = timevalue
        if interval == "weeks":
            time = time * 24 * 7
        elif interval == "days":
            time = time * 24

        df = pd.read_sql(
            f"SELECT * FROM data where date > datetime('now', 'localtime', '-{time} hours');",
            dbconn,
            index_col=None,
        ).groupby("mac")

        # Initialize lists to store all data
        all_values = []
        all_tags = []

        for tag_mac, group in df:
            # ISO timestamps so the chart can lay points out on a real time axis.
            dates = (
                pd.to_datetime(group.date, errors="coerce")
                .dt.strftime("%Y-%m-%dT%H:%M:%S")
                .tolist()
            )
            values = list(zip(dates, group[item].tolist()))

            # Thin dense ranges: drawing a month of samples is unreadable and slow.
            if len(values) > MAX_POINTS:
                step = len(values) // MAX_POINTS + 1
                thinned = values[::step]
                if thinned[-1] != values[-1]:
                    thinned.append(values[-1])
                values = thinned

            all_values.append(values)
            all_tags.append(tag_label(str(tag_mac)))

        presets = [
            {
                "value": v,
                "interval": i,
                "label": label,
                "active": v == timevalue and i == interval,
            }
            for v, i, label in PRESETS
        ]
        range_label = (
            f"last {interval[:-1]}"
            if timevalue == 1
            else f"last {timevalue} {interval}"
        )

        # Tick granularity: clock times only make sense over a couple of days.
        if time <= 3:
            time_unit = "minute"
        elif time <= 48:
            time_unit = "hour"
        else:
            time_unit = "day"

        return render_template(
            "graph.html",
            all_values=all_values,
            all_tags=all_tags,
            active=item,
            metric_label=metric_label,
            unit=unit,
            value=timevalue,
            interval=interval,
            presets=presets,
            range_label=range_label,
            time_unit=time_unit,
            point_count=sum(len(v) for v in all_values),
            analysis_days=ANALYSIS_DAYS,
        )
    except Exception as e:
        log.error(e)
        return jsonify({"status": "error", "message": str(e)}), 500


@app.route("/graph")
@app.route("/graph/")
def graph_redirect():
    return graph("temperature")


@app.route("/analyze/<item>", methods=["POST"])
def analyze_graph(item):
    """
    Runs an on-demand AI analysis over the currently displayed graph range.
    Only invoked when the user explicitly requests it from the graph page.
    """
    if not check_analysis_password():
        return jsonify({"status": "error", "message": "Invalid password"}), 401
    try:
        if item not in METRICS:
            item = "temperature"

        timevalue = request.args.get("value", 1, type=int)
        timevalue = max(1, min(timevalue or 1, 520))
        interval = request.args.get("interval", "hours", type=str)
        if interval not in ("hours", "days", "weeks"):
            interval = "hours"

        time = timevalue
        if interval == "weeks":
            time = time * 24 * 7
        elif interval == "days":
            time = time * 24

        # Always look back at least ANALYSIS_DAYS so the model can tell
        # whether the displayed range is normal for each location.
        range_label = (
            f"the last {interval[:-1]}"
            if timevalue == 1
            else f"the last {timevalue} {interval}"
        )
        data = build_analysis_input(
            [item],
            max(time, ANALYSIS_DAYS * 24),
            focus=f"{item} over {range_label}, compared to the longer-term baseline",
        )
        if data is None:
            return jsonify(
                {"status": "error", "message": "No data available for this range"}
            ), 400

        result = analyze_trends(data)
        return jsonify({"status": "success", "data": result.model_dump()}), 200
    except AnalysisException as e:
        log.error(e)
        return jsonify({"status": "error", "message": str(e)}), 502
    except Exception as e:
        log.error(e)
        return jsonify({"status": "error", "message": str(e)}), 500


@app.route("/analyze/live", methods=["POST"])
def analyze_live():
    """
    Runs an on-demand AI analysis over the current live readings.
    Only invoked when the user explicitly requests it from the dashboard.
    """
    if not check_analysis_password():
        return jsonify({"status": "error", "message": "Invalid password"}), 401
    try:
        now = monotonic()
        live_tags = {
            mac: tag
            for mac, tag in RTags.items()
            if now - tag_last_seen.get(mac, float("-inf")) <= LIVE_STALE_SECONDS
        }
        if not live_tags:
            return jsonify(
                {"status": "error", "message": "No live readings available"}
            ), 400

        rows = [
            f"{mac},{tag_label(mac)},{tag.temperature},{tag.humidity},{tag.pressure}"
            for mac, tag in live_tags.items()
        ]
        live = "## Live readings right now\nmac,name,temperature,humidity,pressure\n" + "\n".join(rows)
        history = build_analysis_input(
            list(METRICS),
            ANALYSIS_DAYS * 24,
            focus="the current live readings, compared to the longer-term baseline",
        )

        result = analyze_trends(live if history is None else f"{history}\n\n{live}")
        return jsonify({"status": "success", "data": result.model_dump()}), 200
    except AnalysisException as e:
        log.error(e)
        return jsonify({"status": "error", "message": str(e)}), 502
    except Exception as e:
        log.error(e)
        return jsonify({"status": "error", "message": str(e)}), 500


@app.after_request
def protect_admin_response(response):
    if request.endpoint == "admin":
        response.cache_control.no_store = True
        response.headers["Referrer-Policy"] = "no-referrer"
        response.headers["Content-Security-Policy"] = (
            "frame-ancestors 'none'; form-action 'self'; base-uri 'none'"
        )
    return response


@app.route("/supersecretadmin", methods=["GET", "POST"])
def admin():
    if not ADMIN_PASSWORD or not ADMIN_PASSWORD.strip():
        abort(404)

    if request.method != "POST":
        if "csrf_token" not in session:
            session["csrf_token"] = secrets.token_urlsafe(32)
        if not session.get("admin"):
            return render_template("admin_login.html", active="admin")
        session.modified = True
        return render_template(
            "admin.html", active="admin", tags=RTags, tag_names=tag_names
        )

    token = session.get("csrf_token")
    submitted_token = request.form.get("csrf_token", "")
    if not token or not secrets.compare_digest(
        token.encode(), submitted_token.encode()
    ):
        abort(403)

    action = request.form.get("action")
    if action == "login":
        password = request.form.get("password", "")
        if not secrets.compare_digest(password.encode(), ADMIN_PASSWORD.encode()):
            return render_template(
                "admin_login.html", active="admin", error="Incorrect password."
            ), 401
        session.clear()
        session.permanent = True
        session["admin"] = True
        session["csrf_token"] = secrets.token_urlsafe(32)
    elif not session.get("admin"):
        abort(403)
    elif action == "logout":
        session.clear()
    elif action == "rename":
        for mac in RTags:
            name = request.form.get(f"tag:{mac}", "").strip()
            if name:
                tag_names[mac] = name
        flash("Sensor names saved.")
    elif action == "prune":
        try:
            weeks = int(request.form.get("weeks", ""))
            cutoff = f"-{weeks * 7} days"
        except ValueError:
            abort(400, "Enter a whole number of weeks.")
        if weeks < 0:
            abort(400, "Enter zero or more weeks.")
        with dbconn:
            dbconn.execute(
                "DELETE FROM data WHERE date < datetime('now', 'localtime', ?)",
                (cutoff,),
            )
        log.info("Pruned readings older than %d weeks", weeks)
        flash("Old readings removed.")
    else:
        abort(400)
    return redirect(url_for("admin"), code=303)


@app.route("/")
@app.route("/dashboard")
def dashboard():
    data = {mac: tag.model_dump() for (mac, tag) in RTags.items()}
    return render_template(
        "dashboard.html",
        data=data,
        tag_names=tag_names,
        active="dashboard",
        analysis_days=ANALYSIS_DAYS,
    )


@app.route("/request", methods=["POST"])
def request_data():
    """
    Receives gateway data in json and sends processed data to clients through websocket
    """
    global gateway_mac
    try:
        json = request.get_json()
        print(json, "\n\n")
        gateway_req: GatewayHTTPrequest = GatewayHTTPrequest(data=json["data"])
        if gateway_mac is None:
            gateway_mac = gateway_req.data.gw_mac
        else:
            if gateway_req.data.gw_mac != gateway_mac:
                raise AnalysisException("Invalid request")
        tags: dict[str, RuuviTag] = gateway_req.data.tags
        packets = update_data(tags)

        return jsonify({"status": "success", "data": packets}), 200
    except Exception as e:
        log.error(e)
        return jsonify({"status": "error", "message": str(e)}), 400


if __name__ == "__main__":
    socketio.run(app, host="0.0.0.0", port=5000)

# command for gunicorn(for docker place in dockerfile CMD[]):
# gunicorn --worker-class geventwebsocket.gunicorn.workers.GeventWebSocketWorker --workers 1 --bind 0.0.0.0:5000 app.app:app
