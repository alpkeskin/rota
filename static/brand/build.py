# /// script
# requires-python = ">=3.10"
# dependencies = ["uharfbuzz>=0.45"]
# ///
"""Draws the logo, the README drawing and the social card. Run: uv run static/brand/build.py

"Rota" is a route, so the drawings are a globe seen at night. The white point is
the one address your scraper uses. A dashed line leads to a proxy that is dead, the
bright line is the way the request takes instead. A request goes through one
proxy, so no line passes through two. Black and white only: light is the accent.
Text becomes outlines, because GitHub shows images without web fonts.
"""

import json
import math
import pathlib
import shutil
import subprocess
import tempfile
import urllib.request

import uharfbuzz as hb

OUT = pathlib.Path(__file__).parent
PUBLIC = OUT.parents[1] / "dashboard" / "public"
SOURCES = {
    "manrope.ttf": "https://github.com/google/fonts/raw/main/ofl/manrope/Manrope%5Bwght%5D.ttf",  # Open Font License
    "land.json": "https://raw.githubusercontent.com/nvkelso/natural-earth-vector/v5.1.2/geojson/ne_110m_land.geojson",  # public domain
}
CHROME = ["google-chrome", "chromium", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"]
THEMES = {
    "dark": {"ink": "#ffffff", "paper": "#0d1117", "muted": "#a3a5ac", "sea": ("#1b1c1f", "#0c0c0e", "#060607"), "rim": "#3a3b40"},
    "light": {"ink": "#0b0b0c", "paper": "#ffffff", "muted": "#5c5e66", "sea": ("#ffffff", "#f6f6f7", "#ececee"), "rim": "#c9cace"},
}

HOME, DEAD, NEXT = (29, 41), (3.4, 6.5), (-17.4, 14.7)
OTHERS = [(-0.1, 51.5), (13.4, 52.5), (-3.7, 40.4), (24.9, 60.2), (37.6, 55.7), (77.2, 28.6), (55.3, 25.2),
          (36.8, -1.3), (-21.9, 64.1), (31.2, 30), (69.2, 41.3), (-74, 40.7), (103.8, 1.3)]


def source(name):
    cache = pathlib.Path(tempfile.gettempdir()) / "rota-brand"
    cache.mkdir(exist_ok=True)
    if not (cache / name).exists():
        urllib.request.urlretrieve(SOURCES[name], cache / name)
    return cache / name


class Type:
    """Text as outlines."""

    def __init__(self):
        self.face = hb.Face(hb.Blob.from_file_path(str(source("manrope.ttf"))))

    def __call__(self, x, y, text, size, weight=600, fill="#fff", track=-0.03, anchor="start"):
        font = hb.Font(self.face)
        font.set_variations({"wght": weight})
        buf = hb.Buffer()
        buf.add_str(text)
        buf.guess_segment_properties()
        hb.shape(font, buf)
        scale, pen, d = size / self.face.upem, 0, []
        funcs = hb.DrawFuncs()
        at = lambda px, py: f"{(pen + px) * scale:.2f} {-py * scale:.2f}"
        funcs.set_move_to_func(lambda a, b, _: d.append(f"M{at(a, b)}"))
        funcs.set_line_to_func(lambda a, b, _: d.append(f"L{at(a, b)}"))
        funcs.set_quadratic_to_func(lambda a, b, e, f, _: d.append(f"Q{at(a, b)} {at(e, f)}"))
        funcs.set_cubic_to_func(lambda a, b, e, f, g, h, _: d.append(f"C{at(a, b)} {at(e, f)} {at(g, h)}"))
        funcs.set_close_path_func(lambda _: d.append("Z"))
        for info, pos in zip(buf.glyph_infos, buf.glyph_positions):
            font.draw_glyph(info.codepoint, funcs, None)
            pen += pos.x_advance + track * self.face.upem
        self.width = pen * scale
        x -= {"start": 0, "middle": self.width / 2, "end": self.width}[anchor]
        return f'<path transform="translate({x:.1f} {y})" fill="{fill}" d="{"".join(d)}"/>'


class Globe:
    def __init__(self, cx, cy, r, theme, lon=22, lat=30):
        self.cx, self.cy, self.r, self.c = cx, cy, r, THEMES[theme]
        self.lon, self.lat = math.radians(lon), math.radians(lat)

    @staticmethod
    def vector(lon, lat):
        lon, lat = math.radians(lon), math.radians(lat)
        return math.cos(lat) * math.cos(lon), math.cos(lat) * math.sin(lon), math.sin(lat)

    def project(self, v):
        """Screen x, y and the depth toward the viewer."""
        x, y, z = v
        a, b = self.lon, self.lat
        front = x * math.cos(a) + y * math.sin(a)
        right = y * math.cos(a) - x * math.sin(a)
        return (self.cx + self.r * right, self.cy - self.r * (z * math.cos(b) - front * math.sin(b)),
                z * math.sin(b) + front * math.cos(b))

    def path(self, vectors):
        out, drawing = [], False
        for v in vectors:
            x, y, depth = self.project(v)
            if depth < 0 and math.hypot(x - self.cx, y - self.cy) < self.r * 1.001:
                drawing = False  # behind the globe
                continue
            out.append(f"{'L' if drawing else 'M'}{x:.1f} {y:.1f}")
            drawing = True
        return "".join(out)

    def flight(self, a, b, lift):
        p, q = self.vector(*a), self.vector(*b)
        angle = math.acos(sum(i * j for i, j in zip(p, q)))
        points = []
        for k in range(61):
            t = k / 60
            s, e = math.sin((1 - t) * angle) / math.sin(angle), math.sin(t * angle) / math.sin(angle)
            height = 1 + lift * angle * math.sin(math.pi * t)
            points.append(tuple((i * s + j * e) * height for i, j in zip(p, q)))
        return self.path(points)

    def land(self):
        for feature in json.loads(source("land.json").read_text())["features"]:
            ring = feature["geometry"]["coordinates"][0]
            points = []
            for (a, b), (c, d) in zip(ring, ring[1:]):
                steps = max(1, int(max(abs(a - c), abs(b - d)) / 2))
                points += [self.vector(a + (c - a) * k / steps, b + (d - b) * k / steps) for k in range(steps)]
            yield self.path(points)

    def draw(self):
        c, ink, k = self.c, self.c["ink"], self.r / 430
        grid = [self.path([self.vector(lon, lat) for lat in range(-80, 81, 4)]) for lon in range(-180, 180, 15)]
        grid += [self.path([self.vector(lon, lat) for lon in range(-180, 181, 4)]) for lat in range(-75, 76, 15)]
        dot = lambda place, r, look: '<circle cx="{:.1f}" cy="{:.1f}" r="{:.1f}" {}/>'.format(*self.project(self.vector(*place))[:2], r * k, look)
        line = lambda d, width, look="": f'<path d="{d}" fill="none" stroke="{ink}" stroke-width="{width * k:.1f}" stroke-linecap="round" {look}/>'
        near, mid, far = c["sea"]
        out = [f'<defs><radialGradient id="sea" cx=".42" cy=".3" r=".8"><stop offset="0" stop-color="{near}"/><stop offset=".6" stop-color="{mid}"/>'
               f'<stop offset="1" stop-color="{far}"/></radialGradient><filter id="glow" x="-2" y="-2" width="5" height="5"><feGaussianBlur stdDeviation="{9 * k:.1f}"/></filter></defs>',
               f'<circle cx="{self.cx}" cy="{self.cy}" r="{self.r}" fill="url(#sea)" stroke="{c["rim"]}" stroke-width="1.2"/>',
               line("".join(grid), 1, 'stroke-opacity=".08"'), line("".join(self.land()), 1.1, 'stroke-opacity=".36" stroke-linejoin="round"')]
        for place in OTHERS:
            out.append(line(self.flight(HOME, place, .13), 1.6, 'stroke-opacity=".38"'))
            if self.project(self.vector(*place))[2] > 0:
                out.append(dot(place, 4, f'fill="{c["muted"]}"'))
        out.append(line(self.flight(HOME, DEAD, .10), 2, f'stroke-opacity=".6" stroke-dasharray="{3 * k:.1f} {8 * k:.1f}"'))
        out.append(dot(DEAD, 9, f'fill="{mid}" stroke="{c["muted"]}" stroke-width="{2 * k:.1f}" stroke-dasharray="{4 * k:.1f} {4 * k:.1f}"'))
        way = self.flight(HOME, NEXT, .17)
        if ink == "#ffffff":
            out.append(line(way, 10, 'stroke-opacity=".28" filter="url(#glow)"'))
            out += [dot(p, r, f'fill="{ink}" opacity=".5" filter="url(#glow)"') for p, r in ((NEXT, 16), (HOME, 20))]
        out.append(line(way, 4))
        out += [dot(NEXT, 8, f'fill="{ink}"'), dot(HOME, 10, f'fill="{ink}"')]
        return "".join(out)


def mark(x, y, size, ink):
    s = size / 22
    return (f'<g transform="translate({x - s:.2f} {y - s:.2f}) scale({s:.4f})" fill="none" stroke="{ink}" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">'
            '<path d="M16.466 7.5C15.643 4.237 13.952 2 12 2 9.239 2 7 6.477 7 12s2.239 10 5 10c.342 0 .677-.069 1-.2"/><path d="m15.194 13.707 3.814 1.86-1.86 3.814"/>'
            '<path d="M19 15.57c-1.804.885-4.274 1.43-7 1.43-5.523 0-10-2.239-10-5s4.477-5 10-5c4.838 0 8.873 1.718 9.8 4"/></g>')


def save(path, width, height, label, body):
    path.write_text(f'<svg xmlns="http://www.w3.org/2000/svg" width="{width}" height="{height}" viewBox="0 0 {width} {height}" role="img" aria-label="{label}">{body}</svg>\n')


def main():
    write = Type()
    for theme, c in THEMES.items():
        word = write(76, 48, "Rota", 50, fill=c["ink"])
        save(OUT / f"logo-{theme}.svg", round(78 + write.width), 60, "Rota", mark(1, 1, 58, c["ink"]) + word)

        globe = Globe(640, 262, 520, theme, lon=16, lat=27)
        x = lambda place: globe.project(globe.vector(*place))
        hx, hy, _ = x(HOME)
        dx, dy, _ = x(DEAD)
        nx, ny, _ = x(NEXT)
        labels = (write(hx + 24, hy - 22, "Rota", 25, 700, c["ink"], -.02) + write(dx + 24, dy + 2, "This proxy is dead", 22, 600, c["muted"], -.02)
                  + write(dx + 24, dy + 30, "no answer", 19, 500, c["muted"], -.01)
                  + write(nx - 24, ny - 6, "The request leaves here", 22, 700, c["ink"], -.02, "end") + write(nx - 24, ny + 22, "through the next proxy", 19, 500, c["muted"], -.01, "end"))
        save(OUT / f"route-{theme}.svg", 1280, 560, "A globe. Rota sends requests out through proxies around the world. One proxy is dead, so its request leaves through the next one.",
             globe.draw() + labels)

    globe = Globe(905, 425, 430, "dark").draw()
    save(PUBLIC / "route.svg", 1280, 860, "", Globe(640, 430, 425, "dark").draw())
    social = OUT / "social.svg"
    save(social, 1280, 640, "Rota. Keep your scrapers running. Self-hosted proxy rotator.",
         f'<rect width="1280" height="640"/>{globe}<defs><linearGradient id="fade"><stop offset=".24"/><stop offset=".47" stop-opacity="0"/></linearGradient></defs>'
         f'<rect width="1280" height="640" fill="url(#fade)"/>{mark(77, 72, 58, "#fff")}{write(150, 118, "Rota", 48)}'
         f'{write(74, 322, "Keep your", 72)}{write(74, 400, "scrapers running", 72)}{write(77, 561, "Self-hosted proxy rotator", 28, 500, "#a3a5ac", -.01)}')
    chrome = next((c for c in CHROME if shutil.which(c)), None)
    if not chrome:
        raise SystemExit("social.png needs Chrome or Chromium")
    subprocess.run([chrome, "--headless=new", "--hide-scrollbars", "--window-size=1280,640", f"--screenshot={OUT / 'social.png'}", social.as_uri()], check=True, capture_output=True)
    social.unlink()


main()
