"""Rota with Scrapy: a proxy per request through meta["proxy"].

Scrapy keeps one HTTPS tunnel open per proxy username and sends every https
request for that username through it, so those share one exit IP. Plain http
requests are not tunnelled: Rota picks a proxy for each one, as the rotation
case shows. Country and session need a residential gateway in your pools.

Needs: Python 3.11+, scrapy==2.20.0 (pip install scrapy==2.20.0)
Run:   ROTA_USER=alice ROTA_PASS=secret python scrapy_spider.py
"""
import os
import secrets
from urllib.parse import quote

import scrapy
from scrapy.crawler import CrawlerProcess

USER = os.environ["ROTA_USER"]
PASS = os.environ["ROTA_PASS"]
PROXY = os.environ.get("ROTA_PROXY", "localhost:8000")
ECHO = "https://api.ipify.org?format=json"
ECHO_HTTP = "http://api.ipify.org?format=json"  # no tunnel, so every request rotates


def proxy_url(target: str = "") -> str:
    return f"http://{quote(USER + target, safe='')}:{quote(PASS, safe='')}@{PROXY}"


class IPSpider(scrapy.Spider):
    name = "rota_ip"

    async def start(self):  # Scrapy 2.13+ entry point
        session = "s" + secrets.token_hex(4)
        cases = [
            ("rotation", "", ECHO_HTTP),
            ("rotation", "", ECHO_HTTP),
            ("country us", "-country-us", ECHO),
            (f"sticky {session}", f"-session-{session}-ttl-10m", ECHO),
            (f"sticky {session}", f"-session-{session}-ttl-10m", ECHO),
        ]
        for i, (label, target, url) in enumerate(cases):
            # dont_filter: the same URL is fetched on purpose; priority keeps the order.
            yield scrapy.Request(url, meta={"proxy": proxy_url(target), "label": label}, dont_filter=True, priority=-i)

    def parse(self, response):
        print(response.meta["label"] + ":", response.json()["ip"])


if __name__ == "__main__":
    process = CrawlerProcess({"LOG_LEVEL": "WARNING", "CONCURRENT_REQUESTS": 1})
    process.crawl(IPSpider)
    process.start()
