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

## Connect a Ruuvi Gateway

The gateway can post decoded JSON to `/request` over HTTP or HTTPS from any IP, including a changing public IP. Dashboard sign-in and trusted proxy settings are independent of gateway uploads.

1. Open the gateway's [HTTP settings](https://docs.ruuvi.com/ruuvi-gateway-firmware/gateway-html-pages/cloud-options/backend-http-s) and enable forwarding to your own server.
2. Enter the endpoint, for example `http://<server-ip>:5000/request` or `https://dashboard.example.com/request`. For an existing HTTP gateway, keep its port mapping and forward the POST directly without a redirect.
3. Enable **decoded JSON** and save. Sensors appear in **Overview** when the first readings arrive.

Ruuvi Dash pairs the first valid gateway if the allowed list is empty. Set `RUUVIDASH_GATEWAY` before first startup or manage and name gateways in **Settings → Gateways**. With two or more visible sites, Overview gets a tab for each. **Removing a gateway and saving permanently deletes its sensors, their readings, associated reports and site energy data.** Download a backup first.

The site switcher filters the display. Anyone who can reach the public dashboard APIs can read all visible sites’ sensors and history. All gateways share one upload credential. A sender with that credential can claim any allowed MAC and potentially take over sensors after their owner goes quiet. With authentication disabled, the MAC alone is enough. Use separate deployments and restrict dashboard access if sites must be private from each other.

Leave `RUUVIDASH_GATEWAY_AUTHORIZATION` blank if the gateway sends no credential. When configured, the full `Authorization` header must match exactly, for example `Bearer your-token`. Use HTTPS to protect readings and credentials.

The default listener is local. To keep the dashboard private while accepting external HTTP uploads, have a reverse proxy forward only `POST /request` on the gateway port to `127.0.0.1:8000`. Publishing the app directly with `RUUVIDASH_PORT=5000` in Compose or `RUUVIDASH_ADDR=:5000` for the native binary also exposes the dashboard and public APIs on that port.

## Build from source

Install [mise](https://mise.jdx.dev/), then run these commands from the repository root.

```sh
mise install
just install
just run
```

`just build` produces a standalone executable at `bin/ruuvi`. Export configuration variables in your shell because the executable doesn't load `.env`.

[Energy, event and meter file reference](docs/reference.md) · [API reference](openapi.json) · [systemd service](deploy/ruuvi-dash.service) · [Build and test commands](justfile)
