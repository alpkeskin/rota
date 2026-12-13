"""Rota with Playwright: a real browser for JavaScript-heavy sites, on one sticky IP.

Needs: Python 3.10+, playwright==1.66.0
       (pip install playwright==1.66.0 && playwright install chromium)
Run:   ROTA_USER=alice ROTA_PASS=secret python playwright.py
"""
import os
import secrets

from playwright.sync_api import sync_playwright

USER = os.environ["ROTA_USER"]
PASS = os.environ["ROTA_PASS"]
PROXY = os.environ.get("ROTA_PROXY", "localhost:8000")

# One session id keeps every page of this browser on the same exit IP.
session = "s" + secrets.token_hex(4)
proxy = {"server": f"http://{PROXY}", "username": f"{USER}-country-us-session-{session}-ttl-10m", "password": PASS}

with sync_playwright() as p:
    browser = p.chromium.launch(proxy=proxy)
    page = browser.new_page()
    for _ in range(2):
        page.goto("https://api.ipify.org?format=json")
        print(f"Sticky session {session}:", page.inner_text("body"))
    browser.close()
