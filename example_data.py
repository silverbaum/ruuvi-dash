#!/usr/bin/env -S uv run --script

# /// script
# dependencies = ["requests>=2.33.1", "urllib3>=2.8.0"]
# ///

import os
from random import randint

import requests

URL = os.getenv("RUUVIDASH_URL", "http://127.0.0.1:8000/request")

payload = {
    "data": {
        "gw_mac": "14:AB:53:BC:53",
        "tags": {
            "12:AB:34": {
                "id": "12:AB:34",
                "temperature": randint(-10, -5),
                "humidity": randint(25, 80),
                "pressure": randint(80000, 100000),
                "accelX": randint(-1000, 1000),
                "accelY": randint(-1000, 1000),
                "accelZ": randint(-1000, 1000),
            },
            "34:BC:45": {
                "id": "34:BC:45",
                "temperature": randint(10, 25),
                "humidity": randint(30, 70),
                "pressure": randint(70000, 100000),
                "accelX": randint(-1000, 1000),
                "accelY": randint(-1000, 1000),
                "accelZ": randint(-1000, 1000),
            },
            "42:DB:74": {
                "id": "42:DB:74",
                "temperature": randint(0, 10),
                "humidity": randint(25, 80),
                "pressure": randint(60000, 100000),
                "accelX": randint(-1000, 1000),
                "accelY": randint(-1000, 1000),
                "accelZ": randint(-1000, 1000),
            },
        },
    }
}

response = requests.post(URL, json=payload, timeout=10)
response.raise_for_status()
print(response.json())
