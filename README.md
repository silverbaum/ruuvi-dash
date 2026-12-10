Ruuvi Dash is a small flask web application designed to accept and store weather data from the Ruuvi Gateway and display it on a dashboard.

- Accepts JSON data from Ruuvi Gateway (currently only accepts decoded data)
- Dashboard updates in real time with web sockets
- Graphing of data from sqlite database

##

### To run:

First install required modules:

```
uv sync
```

Then run with gunicorn:

```
gunicorn --worker-class geventwebsocket.gunicorn.workers.GeventWebSocketWorker --workers 1 --bind localhost:8000 app.app:app
```
alternatively, to run with docker:
```
docker build -t ruuvidash .
docker run -d -p 8000:8000 ruuvidash
```

Then in your Ruuvi Gateway settings, choose custom and set the URL of where you're hosting ruuvi-dash.
For example:
www.ruuvidash.xyz/request

### Enable the admin page

Set `RUUVIDASH_PASSWORD` to a strong, unique password before starting the app.
Docker Compose reads this variable from your environment or the project's `.env` file.
For `docker run`, export the variable and add `-e RUUVIDASH_PASSWORD` before the image name.
The same password unlocks AI analysis on the dashboard; signed-in admins don't need to enter it again.
An unset or blank password disables the admin page and AI analysis.

Serve the app over HTTPS and open `/supersecretadmin` to sign in and manage readings and sensor names.
The browser needs HTTPS for the secure session cookie when accessing a remote host.
Sign-ins last 90 days from the last admin page visit and survive app restarts.
Changing `RUUVIDASH_PASSWORD` signs out every existing session.
