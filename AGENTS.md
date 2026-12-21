# Ruuvi Dash v2

Go serves a Svelte 5 and TypeScript dashboard from one executable. SQLite is the durable source of truth. This worktree targets v2. Keep the gateway's decoded tag contract and POST /request path compatible.

## Workflow

- Run `mise install` for the Go, Node, just and sqlc versions pinned in mise.toml, then `just install`. Update mise.toml, the Dockerfile and CI together when changing toolchain versions.
- Use `just check`, `just test`, `just race` and `just generated` during development. Run `just verify` before release; it runs all four plus Playwright and a Docker restart test.
- `just build` compiles the frontend before embedding it in `bin/ruuvi`. `just run` serves on port 8000. Use a fresh database and port for experiments.
- Change the schema in ordered SQL files in migrations/. Append new migrations, preserving existing numbers. Edit queries.sql and run `just generate`; `just generated` checks that internal/db and web/src/api.d.ts still match SQL and openapi.json. Commit go.sum and web/package-lock.json with dependency changes.
- Keep production independent of Node, Python, external assets and CDNs. Keep SPDX headers. Use isolated temporary databases and stub HTTP transports for tests. Never call OpenAI or real price and weather feeds in tests.

## Code map

- main.go owns startup, HTTP routing, embedded assets and SSE notifications. store.go owns migrations, ingestion, latest state, retention and aggregated history; recording.go decides what to store. testdata/gateway.json and testdata/gateway-response.json capture the gateway contract.
- admin.go owns password and session checks, settings, sensor roles, backups and pruning. security.go owns trusted proxy and localhost checks, password throttling and outbound redirect policies. main.go applies the browser security headers and cross-origin checks.
- explore.go scans visible readings in measurement order for events, full-range statistics, aligned chart buckets and sampled playback frames. Keep actual acceleration vectors for playback and detect events before averaging.
- analysis.go, analysis_events.go, analysis_history.go, analysis_report.go, analysis_scope.go, analysis_stats.go and analysis_viz.go compute summaries, scoped reports and comparative windows and call the Responses API.
- energy.go owns energy settings, spot-price feeds, FMI forecasts, polling and the API handlers. meter.go validates and imports CSV/XLSX exports; model.go fits thermal models and builds snapshots; calibration.go, observations.go, outlook.go and timing.go provide station offsets, observed temperatures, projections and timing advice. testdata/elering.json, testdata/porssisahko.json and testdata/fmi.xml capture upstream shapes.
- web/src contains the four views, live refresh, charts, energy panels, analysis visualizations and shared styles. web/tests covers data helpers and browser behavior; web/src/api.d.ts mirrors openapi.json.

## Invariants

- Validate the entire packet. Pair the first valid gateway when none are configured and commit the batch atomically before HTTP success or SSE notification. Reject gateways not on the allowed list. Treat a null timestamp as a new arrival. Deduplicate stamped readings by sensor and measurement time. Preserve late arrivals without moving the latest reading backwards. Convert Pa to kPa once.
- Preserve the Flask success response for POST /request in testdata/gateway-response.json. Keep hidden tags out of the response. Gateway Authorization is opt-in and independent of admin sessions. Never log or persist the received credential.
- Use parameterized SQL and allowlist dynamic metrics. Never point v2 at the legacy database. Avoid in-memory state that determines durable behavior. SSE clients re-fetch committed snapshots after reconnect.
- Treat empty or whitespace-only passwords as disabled. Compare configured passwords exactly, including Unicode and spaces. Keep secure, HttpOnly, SameSite=Strict admin cookies and session-bound CSRF protection. Require the custom header for login. Use a form field for password-based analysis. Never expose database errors, credentials or upstream error bodies.
- Analysis runs on explicit request only. Keep the hour/day/week/four-week comparisons and UTC buckets, stale filtering, dew point, changes and extrema. Send summaries and fresh latest values only. Keep hidden sensors out of public views and reports.
- Keep energy private by default: `/api/energy` is public only when enabled and `public_visible`, and every `/api/admin/energy` route requires a session and CSRF. Send coordinates to FMI only when the weather forecast is explicitly enabled. Keep hidden sensors out of snapshots, projections, fits and reports.
- Validate every meter import: quarter alignment, 15- or 60-minute slots, plausible kWh and spot prices, no overlaps and no duplicate hashes. Commit import metadata and readings atomically; queue price backfill after the response and disable it in tests.
- Cap upstream responses at 1 MiB and meter uploads at 5 MiB. Never return upstream error bodies, credentials or database errors to clients.
- Keep desktop and mobile layouts usable. Verify time ranges, real SSE updates, reconnect, sign-in, sensor edits, backups and deletion confirmation through the browser. Preserve a clear distinction between opt-in demo data and live readings.

## Authentication and redirects

- Require HTTPS or direct localhost for login, analysis passwords and admin sessions. Hide both password forms in insecure browser contexts. Local HTTP requires a loopback host, a loopback or configured local bridge peer and no forwarding headers. Keep the cross-origin write check with the single `POST /request` exception.
- Share password throttling across `POST /api/login`, `POST /analyze` and `POST /api/analyze/preview`. Five failures per peer start progressive delays. Fifty failures across peers in one minute pause password checks for the rest of that minute. Return 429 with `Retry-After`. Clients behind one proxy share its limit. Keep valid session requests independent of password throttling.
- Migration 013 stores session token hashes and expiration in SQLite. Require both a valid signed `__Host-ruuvidash-admin` cookie and a live record. Preserve the 90-day lifetime and renewal on `GET /api/admin`. Revoke the current session on logout. Renewal must never recreate a revoked or expired session. Upgrading from pre-013 requires signing in again. Restoring a backup can revive old sessions, so rotate `RUUVIDASH_SECRET_KEY` after a restore.
- Keep private reports, drafts, Explore links and energy data out of signed-out views. Clear them on session loss or replacement, notify other tabs on logout and revalidate restored pages. Test Back navigation and cross-tab logout in Playwright.
- Use `dashboardFetch` for browser API requests, including imports and deletes. Require same-origin requests and reject redirects. Reject all OpenAI redirects. Allow only bounded, same-host HTTPS redirects without userinfo for energy feeds. Preserve CSP, framing, permissions, referrer, content-type and resource policies, no-store outside assets and one-year HSTS on HTTPS.

## Deployment and manual gateway HTTPS migration

- Keep `README.md`, `.env.example` and `compose.yaml` aligned. Native `RUUVIDASH_ADDR` and Compose host publication `RUUVIDASH_PORT` default to `127.0.0.1:8000`. The container listens on `:8000`. Check existing overrides and port forwarding before upgrading. Preserve the SQLite volume when recreating the Compose network. Compose supplies `RUUVIDASH_LOCAL_BRIDGE` from `RUUVIDASH_BRIDGE_PREFIX` (default subnet `172.30.225.0/28`).
- Terminate dashboard TLS at the reverse proxy. Preserve Host, overwrite `X-Forwarded-Proto` with the actual protocol and set `RUUVIDASH_TRUSTED_PROXY` to the exact immediate proxy IP seen by the app. A host proxy typically appears as `172.30.225.1` under default Compose or `127.0.0.1` with the native binary. Leave it blank without a proxy. Restrict access at the proxy if readings and history should be private.
- Keep the existing gateway at `http://<server-ip>:5000/request` working from changing public IPs. Forward only `POST /request` on that port when possible. Preserve HTTP and HTTPS, direct and proxied requests, with no source IP restriction, automatic redirect, deadline or separate application listener. Test against both gateway fixtures. Gateway transport is independent of admin HTTPS policy.
- Leave `RUUVIDASH_GATEWAY_AUTHORIZATION` blank while the gateway sends no credential. Confirm the paired MAC under Settings → Gateways. A MAC can be imitated and HTTP exposes readings. Avoid sending a secret over HTTP.
- Cut over manually when the certificate file can be installed on the gateway. Configure the HTTPS proxy to forward `POST /request` and the Authorization header. Validate the server certificate for the dashboard hostname, switch the gateway to `https://<dashboard-host>/request` and use a separate random Bearer token. Enter the raw token on the gateway and the exact full header value `Bearer <token>` on the server. Coordinate the change because the server checks a single value on all upload paths. Keep secrets out of Git and logs.
- Verify successful responses, advancing gateway timestamps, fresh readings, SSE and history continuity before closing public port 5000 and removing its forwarding rule. Keep the backend on loopback behind the host proxy. Do not schedule the transition or disable HTTP based on elapsed time.

## Energy forecast assumptions

- Two constants in outlook.go set how wide the forecast ranges are. The glossary in web/src/EnergySettings.svelte quotes both, so change them together. The dashboard does not measure its own forecast error, by design: keep these as documented estimates rather than adding forecast archiving or training.
- The model's share of the range comes from a replay with observed weather, and the combined range has no measured coverage, so the UI calls it a scenario range and claims no odds. Without fitted bands there is no 7-day outlook. A metered day shows its total without a range.
- `weatherErrorC` is the 80% error of a daily mean outdoor forecast: 2.5 + 0.7 × (lead days − 1) °C, so ±2.5 °C tomorrow and ±6 °C six days ahead. It sits between two references:
  - FMI reports about 90% of next-day temperature forecasts within ±2.5 °C nationally and 80–85% in its least accurate region. The constant uses the lower figure so it holds anywhere FMI forecasts. FMI publishes no figures for longer leads and no archive of its past point forecasts.
  - Raw-model errors, measured once with the Open-Meteo Previous Runs API (`previous-runs-api.open-meteo.com/v1/forecast`, hourly `temperature_2m_previous_dayN`) against FMI hourly observations at one public FMI station over one winter (December to February), daily means. 80% of days fell within about ±5 °C one day ahead, ±6–6.6 °C three days ahead and ±8.3–8.7 °C six days ahead for ECMWF IFS and MET Norway's Nordic model. Most of it was a 2.5–4 °C warm bias during cold, calm temperature inversions, which FMI's edited forecast largely corrects. MET Norway's Nordic model is HARMONIE-AROME, the family FMI's Harmonie belongs to. MET Norway's quarterly verification reports and ECMWF's yearly "Application and verification of ECMWF products" reports describe winter biases but give no usable lead-time curve.
- `winterSpread` allows ±20% for a colder or milder winter in the month and season projections. FMI station history goes back decades through `fmi::observations::weather::daily::simple` (parameter `tday`, by `fmisid`): heating degree days for the same calendar span across years give the spread, and FMI's 1991–2020 climate normals could replace the one or two years of station data used as "normal" weather.

## Future expansion

- Add range-specific AI analysis in Explore. Let the user select an interval and visible sensors on the synchronized charts, review the scope and explicitly request an analysis of that interval. Reuse authentication, hidden-sensor filtering and summary-only reporting. Selecting a range, inspecting an event or playing history must never trigger an AI request.
