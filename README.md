# Ruuvi Dash

A self-hosted dashboard for Ruuvi sensors. Track live readings, compare time periods, and replay movement in 3D. Ruuvi Dash stores readings locally in SQLite.

![Overview with four sensors and a 24-hour temperature chart](docs/desktop.png)

<details>
<summary>See how Explore shows a change in sensor orientation</summary>

![Explore with an orientation change marked across synchronized charts](docs/explore.png)

</details>

## Start with Docker Compose

From the repository root, copy the [example configuration](.env.example).

```sh
cp .env.example .env
```

Set `RUUVIDASH_PASSWORD` in `.env` to enable **Settings**. Anyone who can reach the dashboard can view readings and history. Use HTTPS for remote sign-in.

```sh
docker compose up -d --build
```

Open [localhost:8000](http://localhost:8000). To try the dashboard without a gateway, select **View demo**. Demo readings stay in your browser.

## Secure remote access

The native server and Docker Compose bind to `127.0.0.1:8000` by default. Check existing overrides when upgrading. An old `RUUVIDASH_PORT=8000` still publishes to all interfaces. When upgrading an existing Compose network, run `docker compose down` without `-v` before starting the new version so Docker recreates the network and keeps the data volume. Set `RUUVIDASH_BRIDGE_PREFIX` if the default `172.30.225.0/28` overlaps another network.

For remote access, terminate TLS at a reverse proxy. Restrict access to the dashboard at the proxy if you want to keep readings private.

1. Keep the backend port on loopback. Have the proxy preserve the public Host and overwrite `X-Forwarded-Proto` with the actual protocol. Redirect HTTP page visits to HTTPS at the proxy. Use HTTPS URLs directly for all credential submissions.
2. Set `RUUVIDASH_TRUSTED_PROXY` to the proxy's exact IP as seen by the app. A proxy on the same host normally uses `127.0.0.1` for the native binary or `172.30.225.1` for the default Compose bridge. Leave this blank without a proxy.
3. Restart the service and sign in over HTTPS. HTTPS responses set HSTS for one year. Keep the certificate valid and HTTPS available.

Login and password-based analysis share a temporary cooldown after five failed attempts from the same peer. Clients behind a proxy share its limit. After 50 failures across all peers in a minute, password checks pause for the rest of that minute. Signed-in sessions continue to work.

The session migration requires one new sign-in. Sessions still last 90 days and renew when Settings loads. Signing out revokes that session and clears open tabs on the same origin. Restoring a backup also restores session records from that point in time. Rotate `RUUVIDASH_SECRET_KEY` after a restore to invalidate those sessions.

## Connect a Ruuvi Gateway

The gateway can post decoded JSON to `/request` over HTTP or HTTPS from any IP, including a changing public IP. Dashboard sign-in and trusted proxy settings are independent of gateway uploads.

1. Open the gateway's [HTTP settings](https://docs.ruuvi.com/ruuvi-gateway-firmware/gateway-html-pages/cloud-options/backend-http-s) and enable forwarding to your own server.
2. Enter the endpoint, for example `http://<server-ip>:5000/request` or `https://dashboard.example.com/request`. For an existing HTTP gateway, keep its port mapping and forward the POST directly without a redirect.
3. Enable **decoded JSON** and save. Sensors appear in **Overview** when the first readings arrive.

Ruuvi Dash pairs the first valid gateway if the allowed list is empty. Set `RUUVIDASH_GATEWAY` before first startup or manage and name gateways in **Settings → Gateways**. With two or more, Overview gets a tab for each. A MAC address alone cannot authenticate a sender.

Leave `RUUVIDASH_GATEWAY_AUTHORIZATION` blank if the gateway sends no credential. When configured, the full `Authorization` header must match exactly, for example `Bearer your-token`. Use HTTPS to protect readings and credentials.

The default listener is local. To keep the dashboard private while accepting external HTTP uploads, have a reverse proxy forward only `POST /request` on the gateway port to `127.0.0.1:8000`. Publishing the app directly with `RUUVIDASH_PORT=5000` in Compose or `RUUVIDASH_ADDR=:5000` for the native binary also exposes the dashboard and public APIs on that port.

## Manage your data

- Ruuvi Dash saves every reading by default. To reduce storage, open **Settings → Sensors** and, under **Recording**, choose **On change** or increase the fixed interval.
- **Settings → Data → Download backup** saves a SQLite snapshot with readings, settings, and the session signing secret. Keep it private.
- **AI analysis** requires `OPENAI_API_KEY` and the dashboard password. Selecting **Analyze** sends OpenAI the site description, visible sensor names and IDs, fresh readings, and summaries. Raw history stays local.
- **Settings → Energy** is private by default. The outdoor and indoor sensors are picked automatically from their names and history, and you can choose them there instead. Import meter history. Optional FMI weather sends your coordinates to FMI and fills gaps in outdoor readings. After the history loads, fit a model and select **Use**, then add stays for the weekly forecast.
- The [reference](docs/reference.md) explains the energy figures, event rules, and meter file format.

## Build from source

Install [mise](https://mise.jdx.dev/), then run these commands from the repository root.

```sh
mise install
just install
just run
```

`just build` produces a standalone executable at `bin/ruuvi`. Export configuration variables in your shell because the executable doesn't load `.env`.

[API reference](openapi.json) · [systemd service](deploy/ruuvi-dash.service) · [Build and test commands](justfile)
