"""Sends the same requests through five proxies, first directly, then through Rota.

Two of the proxies die on the way, at the same request in both runs. The proxies
and the site are real servers inside this container; the site does the counting.
"""

import http.client
import json
import socket
import threading
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

REQUESTS, DIE_AT = 100, 41
HOST = socket.gethostbyname(socket.gethostname())
SITE = f"{HOST}:9000"
PORTS = [9001, 9002, 9003, 9004, 9005]
served = set()


class Site(BaseHTTPRequestHandler):
    def do_GET(self):
        served.add(self.path)
        self.send_response(200)
        self.send_header("Content-Length", "2")
        self.end_headers()
        self.wfile.write(b"ok")

    def log_message(self, *args):
        pass


class Proxy(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.server.hangs_up:
            self.close_connection = True
            return
        site = http.client.HTTPConnection(SITE, timeout=5)
        site.request("GET", self.path.removeprefix(f"http://{SITE}"))
        body = site.getresponse().read()
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


class Server(ThreadingHTTPServer):
    daemon_threads = True
    hangs_up = False


def serve(port, handler):
    server = Server(("0.0.0.0", port), handler)
    threading.Thread(target=server.serve_forever, args=(0.05,), daemon=True).start()
    return server


def run(name, proxy_for):
    """proxy_for(i) names the proxy for request i. Returns how many requests the site answered."""
    proxies = [serve(p, Proxy) for p in PORTS]
    served.clear()
    done = 0
    for i in range(1, REQUESTS + 1):
        if i == DIE_AT:
            proxies[1].hangs_up = True  # takes the request, then closes without an answer
            proxies[3].shutdown()  # refuses connections
            proxies[3].server_close()
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({"http": f"http://{proxy_for(i)}"}))
        try:
            with opener.open(f"http://{SITE}/{name}/{i}", timeout=30) as reply:
                done += reply.read() == b"ok"
        except OSError:
            pass
        except http.client.HTTPException:
            pass
    for p in (proxies[0], proxies[1], proxies[2], proxies[4]):
        p.shutdown()
        p.server_close()
    assert done == len(served), f"client saw {done} answers, the site served {len(served)}"
    return done


def rota(method, path, body=None, token=""):
    request = urllib.request.Request(
        f"http://rota:8001/api/v1{path}",
        json.dumps(body).encode() if body is not None else None,
        {"Content-Type": "application/json", "Authorization": f"Bearer {token}"},
        method=method,
    )
    with urllib.request.urlopen(request, timeout=30) as reply:
        return json.load(reply)


def main():
    serve(9000, Site)
    token = rota("POST", "/auth/login", {"username": "admin", "password": "demo-password"})["token"]
    added = rota("POST", "/proxies/bulk", {"proxies": [{"address": f"{HOST}:{p}", "protocol": "http"} for p in PORTS]}, token)
    assert added["created"] == len(PORTS), added
    settings = rota("GET", "/settings", token=token)
    settings["rotation"]["method"] = "roundrobin"
    rota("PUT", "/settings", settings, token)  # saving also loads the new proxies

    print(f"\n{REQUESTS} requests, 5 proxies. Two proxies die at request {DIE_AT}.\n")
    results = []
    for label, name, proxy_for in (
        ("Straight to the proxies, in turn", "direct", lambda i: f"{HOST}:{PORTS[(i - 1) % len(PORTS)]}"),
        ("Through Rota", "rota", lambda i: "rota:8000"),
    ):
        done = run(name, proxy_for)
        results.append(done)
        print(f"  {label:<34}{'█' * (done // 4):<25}  {done} of {REQUESTS} completed")
    print()
    return 0 if results[1] == REQUESTS and results[0] < REQUESTS else 1


raise SystemExit(main())
