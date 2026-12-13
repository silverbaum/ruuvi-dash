# Ruuvi Dash v2

Go serves a Svelte 5 and TypeScript dashboard from one executable. SQLite is the durable source of truth. This worktree targets v2. Keep the gateway's decoded tag contract and POST /request path compatible.

## Workflow

- Run `mise install` for the Go, Node, just and sqlc versions pinned in mise.toml, then `just install`. Update mise.toml, the Dockerfile and CI together when changing toolchain versions.
- Use `just check`, `just test` and `just race` during development. Run `just verify` before release. It includes Playwright and a Docker restart test.
- `just build` compiles the frontend before embedding it in `bin/ruuvi`. `just run` serves on port 8000. Use a fresh database and port for experiments.
- Change the schema in ordered SQL files in migrations/. Append new migrations, preserving existing numbers. Edit queries.sql and run `just generate`. Keep generated internal/db and web/src/api.d.ts in sync with SQL and openapi.json. Commit go.sum and web/package-lock.json with dependency changes.
- Keep production independent of Node, Python, external assets and CDNs. Keep SPDX headers. Use isolated temporary databases and stub HTTP transports for tests. Never call OpenAI in tests.

## Code map

- main.go owns startup, HTTP routing, embedded assets and SSE notifications.
- store.go owns migrations, ingestion, latest state, retention and aggregated history. testdata/gateway.json captures the gateway contract.
- admin.go owns password and session checks, settings, backups and pruning.
- explore.go scans visible readings in measurement order for events, full-range statistics, aligned chart buckets and sampled playback frames. Keep actual acceleration vectors for playback and detect events before averaging.
- analysis.go computes summaries and comparative windows and calls the Responses API.
- web/src contains the three views, live refresh, chart, analysis and shared styles. web/tests covers data helpers and browser behavior.

## Invariants

- Validate the entire packet. Pair the first valid gateway when none are configured and commit the batch atomically before HTTP success or SSE notification. Reject gateways not on the allowed list. Treat a null timestamp as a new arrival. Deduplicate stamped readings by sensor and measurement time. Preserve late arrivals without moving the latest reading backwards. Convert Pa to kPa once.
- Preserve the Flask success response for POST /request in testdata/gateway-response.json. Keep hidden tags out of the response. Gateway Authorization is opt-in and independent of admin sessions. Never log or persist the received credential.
- Use parameterized SQL and allowlist dynamic metrics. Never point v2 at the legacy database. Avoid in-memory state that determines durable behavior. SSE clients re-fetch committed snapshots after reconnect.
- Treat empty or whitespace-only passwords as disabled. Compare configured passwords exactly, including Unicode and spaces. Keep secure, HttpOnly, SameSite=Strict admin cookies and session-bound CSRF protection. Require the custom header for login. Use a form field for password-based analysis. Never expose database errors, credentials or upstream error bodies.
- Analysis runs on explicit request only. Keep the hour/day/week/four-week comparisons and UTC buckets, stale filtering, dew point, changes and extrema. Send summaries and fresh latest values only. Keep hidden sensors out of public views and reports.
- Keep desktop and mobile layouts usable. Verify time ranges, real SSE updates, reconnect, sign-in, sensor edits, backups and deletion confirmation through the browser. Preserve a clear distinction between opt-in demo data and live readings.

## Future expansion

- Add range-specific AI analysis in Explore. Let the user select an interval and visible sensors on the synchronized charts, review the scope and explicitly request an analysis of that interval. Reuse authentication, hidden-sensor filtering and summary-only reporting. Selecting a range, inspecting an event or playing history must never trigger an AI request.
