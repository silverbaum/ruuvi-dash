# SPDX-FileCopyrightText: 2025 Topias Silfverhuth
# SPDX-License-Identifier: MIT

import logging
from os import getenv

from dotenv import load_dotenv

from app.web import create_app

load_dotenv()

logging.basicConfig(
    level=getattr(
        logging, (getenv("RUUVIDASH_LOG_LEVEL") or "INFO").upper(), logging.INFO
    )
)

app, socketio = create_app()

if __name__ == "__main__":
    socketio.run(
        app,
        debug=getenv("RUUVIDASH_DEBUG") == "1",
        host="0.0.0.0",
        port=5000,
    )
