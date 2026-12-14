# Ruuvi Dash

A self-hosted dashboard for Ruuvi sensors. Track live readings, compare time periods, and replay movement in 3D. Ruuvi Dash stores readings locally in SQLite.

![Overview with four sensors and a 24-hour temperature chart](docs/desktop.png)

<details>
<summary>See how Explore shows a change in sensor orientation</summary>

![Explore with an orientation change marked across five synchronized charts](docs/explore.png)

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

1. Open the gateway's [HTTP settings](https://docs.ruuvi.com/ruuvi-gateway-firmware/gateway-html-pages/cloud-options/backend-http-s) and enable forwarding to your own server.
2. Enter the URL shown under **Waiting for sensors**. If it contains `localhost`, use the server's LAN address instead, for example `http://192.168.1.50:8000/request`.
3. Enable **decoded JSON** and save. Sensors appear in **Overview** when the first readings arrive.

Ruuvi Dash pairs with the first gateway that sends a valid packet. Use **Settings → Gateways** to add more gateways or check when the last packet arrived.

To authenticate uploads, use HTTPS. Set `RUUVIDASH_GATEWAY_AUTHORIZATION` in `.env` to the gateway's full `Authorization` header value, for example `Bearer your-token`. Run `docker compose up -d` after editing `.env`.

## Manage your data

- Ruuvi Dash saves every reading by default. To reduce storage, open **Settings → Recording** and choose **On change** or increase the fixed interval.
- **Settings → Download backup** saves a SQLite snapshot with readings, settings, and the session signing secret. Keep it private.
- **AI analysis** requires `OPENAI_API_KEY` and the dashboard password. Selecting **Analyze** sends OpenAI the site description, visible sensor names and IDs, fresh readings, and summaries. Raw history stays local.
- **Settings → Energy** is private by default. Assign sensor roles and import meter history. Optional FMI weather sends your coordinates to FMI and fills gaps in outdoor readings. After the history loads, fit and activate a model, then add planned stays for the weekly forecast.

## Build from source

Install [mise](https://mise.jdx.dev/), then run these commands from the repository root.

```sh
mise install
just install
just run
```

`just build` produces a standalone executable at `bin/ruuvi`. Export configuration variables in your shell because the executable doesn't load `.env`.

[API reference](openapi.json) · [systemd service](deploy/ruuvi-dash.service) · [Build and test commands](justfile)
