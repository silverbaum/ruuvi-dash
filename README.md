# Ruuvi Dash v2

Ruuvi Dash records decoded Ruuvi Gateway readings in SQLite and serves a live dashboard from one Go executable. The Svelte frontend, fonts, icons and database migrations are embedded at build time.

![Overview with four demo sensors and a 24-hour temperature chart](docs/desktop.png)

## Run with Docker Compose

Copy `.env.example` to `.env` and set `RUUVIDASH_PASSWORD` to a unique password if you want to enable Settings. Add `OPENAI_API_KEY` only if you want on-demand AI comparisons. Keep the file private.

```sh
docker compose up -d --build
curl -fsS http://localhost:8000/healthz
```

Open [the dashboard](http://localhost:8000). **View demo** displays generated readings in your browser and leaves the database and gateway pairing untouched. Exit demo to see real data. A remote browser needs HTTPS to sign in. Use a reverse proxy that streams `/api/events` without buffering.

Compose uses project `ruuvi-dash-v2` and a dedicated `ruuvi-v2` volume. Set `RUUVIDASH_PORT=8001` to try it alongside v1. Keep the original application, database and volume intact while testing. V2 starts with an empty database and refuses to open a v1 database containing the old `data` table. There is no automatic v1 history import.

## Run without Docker

`just build` produces `bin/ruuvi`, a static executable with the dashboard and migrations embedded. It needs nothing else at runtime. Node is only needed on the machine that builds it. To build for another machine, such as a Raspberry Pi, run `npm --prefix web run build` once and then `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o bin/ruuvi .`.

The executable reads configuration from environment variables only, not from `.env`. It listens on `RUUVIDASH_ADDR` (default `:8000`) and creates `ruuvi-v2.db` in the working directory unless `RUUVIDASH_DATABASE_PATH` is set. `RUUVIDASH_PORT` applies to Compose only.

```sh
RUUVIDASH_PASSWORD='…' RUUVIDASH_DATABASE_PATH=/srv/ruuvi/ruuvi-v2.db ./bin/ruuvi
```

### systemd

[deploy/ruuvi-dash.service](deploy/ruuvi-dash.service) runs the executable as an unprivileged dynamic user with a sandbox. The database lives in `/var/lib/ruuvi-dash` and settings in `/etc/ruuvi-dash/env`, which uses the same format as `.env.example`. Quote values containing spaces.

```sh
sudo install -m 0755 bin/ruuvi /usr/local/bin/ruuvi
sudo install -d -m 0700 /etc/ruuvi-dash
sudo install -m 0600 .env.example /etc/ruuvi-dash/env
sudoedit /etc/ruuvi-dash/env
sudo install -m 0644 deploy/ruuvi-dash.service /etc/systemd/system/ruuvi-dash.service
sudo systemctl daemon-reload
sudo systemctl enable --now ruuvi-dash
curl -fsS http://localhost:8000/healthz
journalctl -u ruuvi-dash -f
```

Add `RUUVIDASH_ADDR=127.0.0.1:8000` to the environment file when a reverse proxy on the same host terminates HTTPS. To upgrade, install the new executable and run `sudo systemctl restart ruuvi-dash`. Migrations run on startup.

## Connect a gateway

Configure decoded JSON forwarding to `http://<server>:8000/request` or the corresponding HTTPS address. Keep the same host, port and path when switching over from v1. Set `RUUVIDASH_GATEWAY` on first startup to one or more comma-separated gateway MACs (case-insensitive). Otherwise the first valid batch sets the initial allowed gateway. Add or remove gateways in **Settings → Gateways**; clearing the list turns automatic pairing back on. A MAC address identifies a gateway but does not authenticate it. Restrict write access to your network or to the gateway at the proxy.

Example payload for `POST /request` with `Content-Type: application/json`

```json
{
  "data": {
    "gw_mac": "14:AB:53:BC:53",
    "tags": {
      "12:AB:34": {
        "id": "12:AB:34",
        "temperature": 21.5,
        "humidity": 48,
        "pressure": 101325,
        "accelX": 0.004,
        "accelY": -0.072,
        "accelZ": 0.996
      }
    }
  }
}
```

Each tag needs an ID, temperature in °C, relative humidity in percent and pressure in Pa. Optional fields include `accelX`, `accelY`, `accelZ` and `timestamp` in Unix seconds. Pressure is converted to kPa once. A request may contain up to 2 MiB. The [compatibility fixture](testdata/gateway.json) includes a historical timestamp, so use it only in an isolated test installation.

Acceleration defaults to **g**, matching [Ruuvi’s decoded gateway examples](https://docs.ruuvi.com/ruuvi-gateway-firmware/data-formats/http-get-history-with-timestamps-and-decoding). If your forwarder sends milligravity units like the compatibility fixture (1000 for 1 g), set `RUUVIDASH_ACCEL_UNIT=mg` before ingesting data. The server divides those inputs by 1000 once. Changing this setting affects new packets only.

SQLite stores each signed axis in g with its reading. Missing and null axes stay null, including on readings collected before the upgrade. The dashboard shows available axes and computes the magnitude including gravity as `sqrt(X² + Y² + Z²)` when all three are present. A stationary tag typically reads around 1 g.

- HTTP 200 confirms the transaction committed. The response matches the Flask success format in [the recorded response](testdata/gateway-response.json). The `data` object maps each visible tag key to its latest retained reading, including tags absent from the current batch. Pressure is in kPa, the three acceleration fields are null and there is no timestamp. The dashboard reads real acceleration from SQLite.
- The gateway may resend timestamped readings. An existing tag and timestamp pair counts as a duplicate while retained, including when two gateways hear the same tag. Untimestamped readings use arrival time. By default, each arrival stores a separate sample.
- By default, late measurements appear in history without displacing more recent readings. Invalid batches, including timestamps below zero or more than five minutes ahead of the server, return 400. A gateway not on the allowed list returns 403. A storage failure returns a server error and rolls back the batch.
- The dashboard reloads the committed snapshot on stream connection, reconnection and change notifications. **Live** indicates the connection to the server. Sensor freshness uses measurement time.

### Gateway compatibility and cutover

The Flask example sender on `main` read `RUUVIDASH_API_KEY` and sent it in `Authorization`. Neither Flask receiver checked that variable. V2 accepts requests with or without the header by default. Once one or more gateways are listed, it accepts only those `data.gw_mac` addresses (matched case-insensitively), even after a restart. The main Flask branch accepted any gateway. The later analysis branch paired the first one until restart.

1. Keep the existing public URL, TLS certificate chain, proxy access controls, request body and headers intact. Keep v1 running with its own volume. Start v2 on a different internal port with a fresh volume and a new admin password. Keep that port private.
2. If you already know the `gw_mac` addresses from trusted packets, seed `RUUVIDASH_GATEWAY` (comma-separated) **before the first start**. For an existing v2 database manage them in **Settings → Gateways**. Otherwise restrict the route to the intended sender before first pairing. Even a valid packet with an empty tag map can pair the receiver. Never post sample data to production.
3. Leave `RUUVIDASH_GATEWAY_AUTHORIZATION` empty until you know the exact header reaching the app. **Settings → Gateways** reports per gateway whether its last accepted packet carried an Authorization header. Only this yes/no flag is saved. A proxy may consume that header itself. Keep any existing proxy authentication in place.
4. Where possible, mirror a few real uploads at the trusted proxy to an isolated v2 instance while v1 still answers the gateway. Check the v2 HTTP status, gateway MAC, last packet time, per-tag timestamps, retained counts and readings. Keep credentials and request bodies out of logs. Expect retries with identical timestamps to leave counts unchanged. Check that stationary acceleration magnitude is around 1 g when available.
5. Switch only the proxy upstream once you have seen several good reporting intervals. Check fresh measurements again. If requests fail or readings stop, route traffic back to v1. Keep both databases intact. Readings sent only to v2 are not copied back to v1.

For optional application authentication, set `RUUVIDASH_GATEWAY_AUTHORIZATION` to the **entire** expected header value and restart v2. [Ruuvi custom HTTP authentication](https://docs.ruuvi.com/ruuvi-gateway-firmware/gateway-html-pages/cloud-options/backend-http-s) can send a raw key or a value prefixed with `Bearer `, `Token ` or `Basic `. Use HTTPS for credentials. A missing, duplicate or wrong header returns 403 before pairing when the check is enabled. A correct header cannot override the allowed MAC. The gateway credential is independent of the dashboard password and OpenAI key.

V2 retains the latest measurement across restarts and ignores duplicate stamped readings. A late packet cannot move the returned snapshot backwards. Hidden tags are excluded. Bad input returns a generic JSON error without echoing the packet. Storage errors return 500 so a failed write is never acknowledged. The two Flask implementations differed on some of these cases.

## Use the dashboard

**Overview** shows sensor status, temperature, humidity, dew point, pressure and 24-hour temperature sparklines. The temperature change compares the current reading to the first available bucket in the last day. Dew point uses the same calculation as AI reports. It is unavailable at zero humidity. A separate **Acceleration** panel below **Side by side** shows the latest magnitude and signed axes for tags reporting acceleration. The bars extend left for negative values and right for positive values. Tap a card or select a sensor from the sidebar to focus on it in **Explore**. The sidebar can collapse on desktop. Ruuvi Dash remembers the sidebar and theme on this device.

**3D view** loads when you open it in the Acceleration panel. Pick a sensor, then drag or use the arrow keys to orbit the model. **Tag tilt** estimates the angle of the sensor’s +Z axis from vertical, assuming the tag is stationary. The model uses a reference heading because acceleration alone cannot determine heading. Tilt is shown only between 0.85 and 1.15 g. Motion can still affect estimates inside that range. **Vector** plots the measured acceleration in the tag’s own coordinates, including gravity. Both views need all three axes and follow live updates.

### Sensor lifecycle

Overview uses each tag’s latest measurement time. The cards, sidebar, chart and acceleration panel follow the selected tab. The defaults are adjustable in **Settings → Sensor lifecycle**.

| Time since last measurement | Where the tag appears |
| --- | --- |
| Up to 10 minutes | Live readings |
| Over 10 minutes and under 24 hours | Live readings with a dimmed card and the age of the last reading |
| 24 hours to under 7 days | Inactive sensors |
| 7 days or more | Archived in Settings, with retained history in Explore |

The **Inactive sensors** tab appears only when it has tags. Select an inactive card to open Explore around its last measurement. A fresh reading from the same tag restores its name and position automatically. **Always show** keeps a tag on Live readings even when it goes quiet. Hiding a tag overrides that option.

### Explore

The sidebar and chart legend list tags with readings in the selected or comparison period, including archived tags. Select a metric for the main chart, toggle sensors in the legend and choose a preset or a custom interval of up to 366 days. Times use the browser’s local zone. Hover or tap any linked chart to line up temperature, humidity, dew point, pressure and acceleration. Select **Single chart** to focus on one metric. The charts use up to 480 time buckets per sensor. Averages include only readings that supplied the metric. Magnitude and dew point are calculated per reading before averaging. **Side by side** shows the range, mean and sample count.

![Explore timeline with a bedroom sensor orientation change selected across five synchronized charts](docs/explore.png)

**Events** checks readings in measurement order before averaging. Filter by type, then select an event or its diamond on the timeline to pin the time. The rules flag possible changes and do not establish their cause.

| Event | Rule |
| --- | --- |
| Temperature drop | At least 2 °C within 10 minutes |
| Humidity spike | At least 10 percentage points within 10 minutes |
| Possible movement | Magnitude enters a range below 0.8 g or above 1.2 g |
| Orientation change | The angle between consecutive measured vectors changes by at least 25° while both magnitudes are between 0.85 and 1.15 g |
| Reporting gap | Silence exceeds the configured freshness interval, with a 10-minute fallback for a zero interval |

A gap resets change detection. Each tag has a five-minute cooldown per change type. Gaps are always reported. The feed retains the most recent 200 events per tag for the requested interval and indicates when earlier events were omitted. Narrow the date range to inspect them. Detection runs locally on demand, so a late reading can change the results.

**Compare** overlays a dashed reference period on each chart. Choose the preceding period, today against yesterday, the week since Monday against last week, or a custom reference. The calendar options compare up to the same local time. Each period spans the plot width, so different durations align by relative progress. The comparison shows current and reference values and their difference for the selected metric’s mean, minimum, maximum and population standard deviation.

**Acceleration playback** appears at the bottom. Select a sensor and open **3D view** to play, pause, step or scrub through recorded poses. Selecting an event or a point on a chart seeks the nearest available frame. **Clear marker** removes the timeline selection while keeping playback at its current position. **Latest frame** jumps to the end of the selected period and follows new frames as they arrive. Playback uses the last complete three-axis reading in each bucket and preserves extra frames around detected movements. It advances at the chosen number of frames per second, skipping gaps without inventing readings. Check the timestamp for elapsed time.

### Administration and analysis

**Settings** lists every registered tag, including hidden and archived tags. Filter by status or choose **All** to reorder. Each entry shows its first measurement date, last measurement in local time and number of retained readings. **View history** opens Explore for a visible tag. Settings also manages names, visibility, gateway pairing, retention, freshness and AI options.

Archiving only changes visibility. Retention can remove readings while preserving the first and last measurement times. Upgrading an existing v2 database initializes these times from its remaining readings. **Forget sensor** is available only after all of a tag’s readings are gone. It removes the tag’s settings and measurement times after confirmation. A returning forgotten tag registers as new.

A hidden sensor still records readings. It stays out of public views and AI reports. A shorter retention period removes older measurements during automatic cleanup at startup and hourly. Manual pruning shows a count and requires confirmation. A cutoff of zero days can erase all history.

### AI analysis

On **Overview**, open **AI analysis**, choose a period and select **Analyze**. Sign in or enter the password in the form. Opening the panel or changing the period makes no AI request.

The report starts with a short summary. Expand a finding to see the measurements behind it, the model's confidence in the observation, and any possible explanation or suggested check. The model can return up to four findings or none. It looks for recent changes over an hour, day and night patterns over a day, recurring events over a week, and sustained shifts over four weeks. Explanations are hypotheses.

**Data coverage** shows how much of each period has usable data, the longest uncovered stretch in the selected period and whether the latest reading was fresh. The server weights averages, standard deviations and trends by time so bursts of frequent readings have less influence. Each reading represents conditions until the next sample or the configured freshness limit, whichever comes first. With a zero freshness setting, weighting uses a ten-minute limit. Gaps contribute no weight. Extrema and sharp changes within 30 minutes still use individual observations.

The server sends the site description, visible sensor names and IDs, fresh latest values, recording mode and interval, coverage and aggregate comparisons to the OpenAI Responses API. Metrics include temperature, relative humidity, pressure and dew point. No raw history is sent. The browser supplies its time zone for local timestamps, which may differ from the sensor location. Comparison windows and buckets stay aligned to UTC.

| Focus | Baseline |
| --- | --- |
| Hour | Same hour on each of the previous three days |
| Day | Six preceding days |
| Week | Three preceding weeks |
| Four weeks | Four preceding weeks |

## Configuration

| Variable | Effect |
| --- | --- |
| `RUUVIDASH_ADDR` | Native executable bind address, default `:8000` |
| `RUUVIDASH_PORT` | Compose host port, default 8000 |
| `RUUVIDASH_DATABASE_PATH` | Native default `ruuvi-v2.db`. Compose uses `/data/ruuvi-v2.db` |
| `RUUVIDASH_PASSWORD` | Unset or blank disables admin and analysis. Surrounding whitespace is significant |
| `RUUVIDASH_SECRET_KEY` | Optional session signing secret. Defaults to a random secret stored in SQLite |
| `OPENAI_API_KEY` | Required for analysis. Kept in the server environment |
| `RUUVIDASH_ACCEL_UNIT` | Incoming acceleration unit, `g` (default) or `mg` |
| `RUUVIDASH_GATEWAY` | Initial comma-separated allowed gateway MACs (case-insensitive), otherwise pair on first valid packet |
| `RUUVIDASH_GATEWAY_AUTHORIZATION` | Optional exact Authorization header value for POST /request, checked on every upload when set |
| `RUUVIDASH_RECORD_INTERVAL_SECONDS` | Initial recording interval in seconds per sensor. Default `0` keeps every reading |
| `RUUVIDASH_LIVE_STALE_SECONDS` | Initial freshness interval, default 600 |
| `OPENAI_MODEL` | Initial model, default `gpt-5.6-luna`. Choose a model available to your account |
| `RUUVIDASH_AI_REASONING_EFFORT` | Initial effort, default `low` |
| `RUUVIDASH_SITE_DESCRIPTION` | Initial description for the AI report |

Initial values seed a new database. Edit them in Settings after startup. Changing the password invalidates existing sessions. Settings visits renew the 90-day secure cookie. The dashboard and visible history are public to anyone who can reach the server.

### Reduce history storage

At the bottom of **Settings**, choose a **Recording** mode and select **Save changes**. The next gateway packet uses the new settings. Each sensor has its own sampling history.

**On change** saves the first reading and then compares each incoming reading to the last saved sample. Small changes accumulate. Any one of these configurable defaults triggers a new sample.

- Temperature changes by at least 0.1 °C in either direction.
- Relative humidity changes by at least 0.5 percentage points.
- Pressure changes by at least 0.05 kPa (50 Pa).
- The acceleration vector changes by at least 0.2 g, including changes in direction. An axis appearing or disappearing also saves a sample.
- At least 300 seconds have passed since the last saved sample. The server waits for the next reading if the sensor is offline.

**Fixed interval** is the default. Use `0` to keep every reading or `60` for at least one minute between saved samples. Late readings can fill gaps if they respect the interval on both sides. In On change mode, late readings are compared with the preceding saved sample, or the next one if they predate the retained history.

SQLite keeps one replaceable live reading per sensor between samples. It appears in charts and counts until the next update. Sampling preserves existing history and limits future growth. Short events below the thresholds can disappear from playback. Periods of rapid change may contribute more samples to averages.

`RUUVIDASH_RECORD_INTERVAL_SECONDS` in the environment or Compose `.env` sets the initial fixed interval. The server reads it once on database creation or when upgrading a database that lacks the setting. After that, SQLite stores the mode, both intervals and all thresholds.

## Back up and restore

Use **Settings → Download backup** for a consistent SQLite snapshot. Protect it like the live database. It includes the session signing secret, settings, pairing and telemetry. Passwords and API keys stay outside the database.

To restore, stop the server. Keep an untouched copy of the previous data directory including any WAL and SHM files. Place the snapshot in a fresh directory as `ruuvi-v2.db` and start the executable with `RUUVIDASH_DATABASE_PATH` pointing there. For Compose, mount that directory at `/data` in place of the named volume and grant the container user (UID 10001) write access. Verify the readings before retiring the old directory. Never combine a snapshot with another database's WAL files.

## Develop and verify

`mise.toml` pins Go, Node, just and sqlc. Run `mise install` to get them, or install Go 1.26 or newer, Node 26, just and sqlc 1.30.0 yourself. Full verification also needs a C compiler for Go race tests, Chromium dependencies, curl, Docker and Compose.

```sh
mise install
just install
just verify
just run
```

`just build` produces `bin/ruuvi`. Run it directly with environment variables exported in the shell. Native runs do not read Compose's `.env` file. For hot reload, run `npm --prefix web run dev` with a server on port 8000. The Vite proxy forwards API, analysis and gateway traffic.

| Command | Scope |
| --- | --- |
| `just check` | Go formatting, vet, Svelte diagnostics, strict TypeScript and Prettier |
| `just test` | Go and TypeScript tests |
| `just race` | Go race detector |
| `just generate` | Regenerate sqlc queries and TypeScript API types |
| `just generated` | Detect generated-code drift without editing the checkout |
| `just e2e` | Build and test the embedded app with Playwright and a temporary database |
| `just smoke` | Build, ingest, restart and verify persistence in a temporary container |
| `just verify` | Run the standard checks, tests and builds, including the Docker restart check |

#### Optional live analysis test

`just analysis-live PATH_TO_BACKUP` makes **one billable OpenAI request**. It runs separately from `just test`, `just race`, `just verify` and CI. Provide a standalone v2 SQLite backup with recording settings (schema 8 or later) and set `OPENAI_API_KEY` in the ignored `.env.local` file. The test also reads `OPENAI_MODEL` and `RUUVIDASH_AI_REASONING_EFFORT` from that file.

The test reads the backup in read-only mode, copies visible measurements into a temporary database with anonymous sensor labels, and shifts timestamps so the last reading is current. It checks all four report windows locally, then submits the hourly comparison through the application using Europe/Helsinki time. It excludes original names, IDs and site text. Only use readings you are comfortable sending as summaries and fresh latest values.

See [OpenAPI](openapi.json) for the HTTP contract. CI runs verification on pushes and pull requests. The manual workflow can publish a verified image to GHCR under `next` and a commit tag. It leaves `latest` untouched.
