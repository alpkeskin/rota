"""Rota with httpx: rotation, a country, and a sticky session.

Needs: Python 3.10+, httpx==0.29.0 (pip install httpx==0.29.0)
Run:   ROTA_USER=alice ROTA_PASS=secret python python_httpx.py
"""
import os
import secrets
from urllib.parse import quote

import httpx

USER = os.environ["ROTA_USER"]
PASS = os.environ["ROTA_PASS"]
PROXY = os.environ.get("ROTA_PROXY", "localhost:8000")
ECHO = "https://api.ipify.org?format=json"


def proxy_url(target: str = "") -> str:
    # The target rides in the username; quote() keeps passwords with @ or : intact.
    return f"http://{quote(USER + target, safe='')}:{quote(PASS, safe='')}@{PROXY}"


def ip(target: str = "") -> str:
    with httpx.Client(proxy=proxy_url(target), timeout=30) as client:
        return client.get(ECHO).json()["ip"]


print("Rotation:", ip(), ip())
print("Country us:", ip("-country-us"))
session = "s" + secrets.token_hex(4)
print(f"Sticky session {session}:", ip(f"-session-{session}-ttl-10m"), ip(f"-session-{session}-ttl-10m"))
