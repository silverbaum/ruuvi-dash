# AGENTS.md

Ruuvi Dash is a Python 3.14 Flask + Flask-SocketIO web app that ingests decoded Ruuvi Gateway telemetry, streams live readings over WebSockets, stores history in SQLite, renders interactive time-series graphs, and runs on-demand AI trend analysis via the OpenAI Responses API.

## Commands

Dependencies are managed with `uv` (`requires-python = ">=3.14"`).

```bash
# Install runtime + dev dependencies
uv sync

# Run test suite
uv run pytest -v

# Verify gunicorn production entrypoint and gevent worker config
uv run gunicorn --check-config \
  --worker-class geventwebsocket.gunicorn.workers.GeventWebSocketWorker \
  --workers 1 --bind 127.0.0.1:8000 app.app:app

# Run locally (production-like)
uv run gunicorn --worker-class geventwebsocket.gunicorn.workers.GeventWebSocketWorker \
  --workers 1 --bind 127.0.0.1:8000 app.app:app

# Send sample gateway readings to a running server
uv run example_data.py
```

When editing `pyproject.toml`, update `uv.lock` (`uv lock` / `uv sync`) — `Dockerfile` runs `uv sync --locked --no-dev`. Security minimums for transitive packages live in `[tool.uv] constraint-dependencies`; raise them there when fixing advisories instead of adding direct dependencies, and never lower them.

## Project Layout

- `app/app.py` — Process entrypoint (`load_dotenv()`, logging setup, `app, socketio = create_app()`). Must continue exposing `app.app:app` for gunicorn and Docker.
- `app/web.py` — `AppConfig`, `DashboardState`, pure helpers (`parse_time_range`, graph `downsample`), and `create_app()` with all Flask routes. No import-time I/O.
- `app/analysis.py` — AI analysis windows (`ANALYSIS_WINDOWS`, focus vs. baseline with bucket sizes), per-metric statistics, sharpest-change detection, time buckets, and the CSV prompt builder (`build_analysis_input`).
- `app/storage.py` — `ReadingStore` wrapping SQLite (WAL mode, `idx_data_date` index, `settings` table holding the session secret, per-operation connections, parameterized queries, 1-year retention pruning).
- `app/agent.py` — OpenAI Responses API client and `analyze_trends()` structured output (`AnalysisOutput`, `AnalysisException`).
- `app/types.py` — Pydantic boundary models (`RuuviTag`, `GatewayData`, `GatewayHTTPrequest`) using `FiniteFloat`.
- `app/templates/` — Jinja templates (`base.html`, `dashboard.html`, `graph.html`, `admin.html`).
- `app/static/` — Shared CSS (`app.css`), chrome + dashboard AI analysis panel + color hashing (`ui.js`), favicon (`favicon.svg`).
- `tests/` — Pytest suite (`test_storage.py`, `test_agent.py`, `test_analysis.py`, `test_web.py`).
- `compose.yaml` — Docker Compose service with a persistent `/data` volume for SQLite.

## Architecture & Invariants

- **Single worker only:** Latest readings (`DashboardState.readings`) and runtime sensor renames (`DashboardState.tag_names`) live in process memory. Keep `--workers 1` with `GeventWebSocketWorker`.
- **Pressure unit conversion:** Ruuvi Gateway posts `pressure` in Pascals; `RuuviTag.with_pressure_kpa()` divides by `1000.0` before storing in memory, writing to SQLite, or emitting Socket.IO `data_update`. Preserve the `data_update` payload shape (`{mac: reading_dict}`) and existing SQLite `data` table columns (`mac`, `temperature`, `humidity`, `pressure`, `date`).
- **SQLite under gevent:** Never hold a shared global connection or cursor across requests. Perform all DB access through `ReadingStore`, keep queries parameterized, and validate metric columns against `METRIC_COLUMNS`.
- **Auth & HTTP semantics:**
  - A single `RUUVIDASH_PASSWORD` protects both `/supersecretadmin` and `POST /analyze`. An unset or whitespace-only password disables admin routes (`404`) and rejects analysis requests (`401`); otherwise the password is compared exactly with `hmac.compare_digest` on UTF-8 bytes, surrounding spaces included.
  - Admin sessions use the `__Host-ruuvidash-admin` cookie (`Secure`, `HttpOnly`, `SameSite=Strict`) lasting 90 days from the last admin page visit. The signing key is HMAC(`RUUVIDASH_SECRET_KEY` or the secret persisted in the SQLite `settings` table, password), so sign-ins survive restarts and a password change signs everyone out.
  - Every admin form `POST` must carry the session `csrf_token` (rendered via `{{ csrf_token() }}`); `POST /analyze` accepts either a signed-in admin session plus the session token in an `X-CSRF-Token` header, or the password in a `password` form field. Never move the password into a header: browsers cannot send non-Latin-1 header values.
  - All state-changing admin routes (`/supersecretadmin/prune`, `/supersecretadmin/tags`, `/supersecretadmin/logout`) must remain `POST`-only with Post-Redirect-Get (`303`).
  - Keep `/request` resilient to transient DB failures so live Socket.IO updates still deliver.
  - `/request` accepts data only from the first gateway MAC (`gw_mac`) seen since startup and answers `403` to any other.
- **Storing readings:** Each DB write stores only sensors with a new reading since the last successful write (`DashboardState.fresh_macs`), so a sensor that stops reporting is not recorded again with its last value. A reading the gateway resends with the same per-tag `timestamp` is ignored. The `timestamp` field is left out of the `data_update` payload.
  - Never expose raw internal exception strings on `500` responses; log full tracebacks with `log.exception`.
- **AI analysis constraints:** Analysis is strictly on-demand (never triggered automatically on page load or data ingestion) and lives only in the dashboard's collapsed "AI analysis" disclosure, placed directly under the page header so it stays visible on phones regardless of sensor count (hidden when `RUUVIDASH_PASSWORD` is unset). Keep its mobile controls at 44px tap height with 16px inputs so iOS Safari does not zoom on focus. Sensors not heard from within `RUUVIDASH_LIVE_STALE_SECONDS` are left out of the latest readings sent to the model. It covers temperature, humidity, pressure and derived dew point together and is comparative: `POST /analyze?window=hour|day|week|month` (default `week`) compares a focus period with a non-overlapping baseline (`AnalysisWindow.baseline_spans`). The last hour is compared with the same clock hour on the 3 previous days (`SAME_HOUR_DAYS`) so the daily cycle cancels out; longer windows use the period right before them: day→the 6 days before, week→the 3 weeks before, month (4 weeks)→the 4 weeks before. Never send raw samples to OpenAI; everything is computed in Python from every stored sample and formatted with `csv.writer`: the latest reading per sensor, a comparison table (n, mean, min, max, standard deviation, trend, mean change and change in baseline standard deviations), the sharpest rise and drop within `SHARP_CHANGE_WINDOW` per sensor and metric, and clock-aligned mean/min/max time buckets per period (focus 5 min/30 min/3 h/12 h, baseline 15 min/6 h/1 d/1 d). Buckets must keep min and max so short events survive aggregation. The build runs on the single gevent worker, so keep it linear and float-based (about 0.5 s for a month of 5 sensors).
- **Frontend & Hotwire Turbo:**
  - `graph.html` loads Turbo; `/dashboard` links keep `data-turbo="false"` because the dashboard owns a Socket.IO connection.
  - `ui.js` binds theme, sidebar, and the AI analysis panel on `DOMContentLoaded` and `turbo:load` guarded by `dataset.bound`.
  - Any window/document listeners added inside `graph.html` must be cleaned up on `turbo:before-cache` and `turbo:before-render` so listeners do not leak across navigations.
  - Keep dashboard card stripes and graph series colors aligned by using `window.seriesIndex(mac)` and `window.seriesVars`.
  - In collapsed rail mode, hide `.status-label` (not `.status span`) so `.status-dot` stays visible.

## Environment Variables

| Variable | Default | Purpose |
| --- | --- | --- |
| `RUUVIDASH_DATABASE_PATH` | `ruuvidata.db` | SQLite database file path |
| `RUUVIDASH_UPDATE_INTERVAL` | `10` | Requests skipped between DB writes (`0` writes every request) |
| `RUUVIDASH_PASSWORD` | unset (locked) | Shared password for `/supersecretadmin` and `/analyze` |
| `RUUVIDASH_SECRET_KEY` | random 32 bytes persisted in SQLite | Base secret for the Flask session signing key |
| `TAG_NAMES` | `{}` | JSON object mapping MAC addresses to display names |
| `RUUVIDASH_CORS_ORIGINS` | `*` | Socket.IO `cors_allowed_origins` |
| `RUUVIDASH_LOG_LEVEL` | `INFO` | Python root log level |
| `RUUVIDASH_DEBUG` | unset (`false`) | Set to `1` only for local dev via `python -m app.app` |
| `OPENAI_API_KEY` | unset | Required for `/analyze` |
| `OPENAI_MODEL` | `gpt-5.6-luna` | OpenAI model used by `analyze_trends` |
| `RUUVIDASH_AI_MODEL` | unset | Older name for the model, used when `OPENAI_MODEL` is unset |
| `RUUVIDASH_AI_REASONING_EFFORT` | `low` | Reasoning effort sent with each analysis request |
| `RUUVIDASH_SITE_DESCRIPTION` | `a building with indoor and outdoor sensors` | Where the sensors are, so the model can judge what is normal |
| `RUUVIDASH_LIVE_STALE_SECONDS` | `600` | How long since its last new reading a sensor still counts as live for analysis |
| `RUUVIDASH_URL` | `http://127.0.0.1:8000/request` | Target URL for `example_data.py` |

## Coding & Testing Conventions

- Prefer clear names, flat control flow, small focused functions, and explicit type annotations over explanatory comments; keep existing SPDX license headers.
- Keep dependencies minimal — do not reintroduce `pandas` or `numpy` for simple SQLite/CSV work.
- Test routes and state by constructing isolated apps with `create_app(AppConfig(database_path=str(tmp_path / "test.db"), async_mode="threading", ...), analyzer=...)` rather than importing `app.app` or calling the live OpenAI API.
- Avoid writing tests that only verify mock setup; assert observable HTTP status codes, JSON/HTML responses, DB state, and Socket.IO events.
