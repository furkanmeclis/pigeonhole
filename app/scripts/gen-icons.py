#!/usr/bin/env python3
"""Generates the WA Gate tray template icons (18x18 @1x, 36x36 @2x, black + alpha) and a
1024x1024 source app icon (src-tauri/icons/app-icon.png; feed it to `pnpm tauri icon`).

Shapes (drawn in a 18x18 point grid, supersampled for anti-aliasing):
  connected     filled circle
  connecting    ring with a half-filled (left) disc
  qr            three QR finder squares + a dot
  disconnected  ring with a diagonal slash
Standard library only: python3 app/scripts/gen-icons.py
"""
import math
import os
import struct
import zlib

HERE = os.path.dirname(os.path.abspath(__file__))
TRAY = os.path.join(HERE, "..", "src-tauri", "icons", "tray")
ICONS = os.path.join(HERE, "..", "src-tauri", "icons")


def write_png(path, w, h, rgba):
    raw = b"".join(b"\x00" + bytes(rgba[y * w * 4:(y + 1) * w * 4]) for y in range(h))

    def chunk(t, d):
        c = struct.pack(">I", len(d)) + t + d
        return c + struct.pack(">I", zlib.crc32(t + d) & 0xFFFFFFFF)

    png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 6, 0, 0, 0))
    png += chunk(b"IDAT", zlib.compress(raw, 9)) + chunk(b"IEND", b"")
    with open(path, "wb") as f:
        f.write(png)


def render(size, inside, color=(0, 0, 0), bg=None, ss=4):
    """inside(x, y) with x, y in [0, 18) point space -> bool."""
    px = []
    for y in range(size):
        for x in range(size):
            hits = 0
            for sy in range(ss):
                for sx in range(ss):
                    u = (x + (sx + 0.5) / ss) * 18.0 / size
                    v = (y + (sy + 0.5) / ss) * 18.0 / size
                    hits += inside(u, v)
            a = round(255 * hits / (ss * ss))
            if bg is None:
                px += [*color, a]
            else:
                f = a / 255
                px += [round(color[i] * f + bg(x, y, size)[i] * (1 - f)) for i in range(3)] + [255]
    return px


C = 9.0


def dist(u, v):
    return math.hypot(u - C, v - C)


def connected(u, v):
    return dist(u, v) <= 6.5


def ring(u, v):
    return 5.0 <= dist(u, v) <= 6.5


def connecting(u, v):
    return ring(u, v) or (dist(u, v) <= 3.5 and u <= C)


def square(u, v, x0, y0, s=6.0, t=1.4):
    inx, iny = x0 <= u <= x0 + s, y0 <= v <= y0 + s
    if not (inx and iny):
        return False
    edge = u <= x0 + t or u >= x0 + s - t or v <= y0 + t or v >= y0 + s - t
    core = x0 + 2.2 <= u <= x0 + s - 2.2 and y0 + 2.2 <= v <= y0 + s - 2.2
    return edge or core


def qr(u, v):
    return (square(u, v, 2, 2) or square(u, v, 10, 2) or square(u, v, 2, 10)
            or (11 <= u <= 15 and 11 <= v <= 15 and (u <= 12.5 or v >= 13.5)))


def disconnected(u, v):
    # slash from top-right to bottom-left, distance to the line u + v = 18
    on_slash = abs(u + v - 18) / math.sqrt(2) <= 0.9 and 2.5 <= u <= 15.5
    return ring(u, v) or on_slash


def main():
    os.makedirs(TRAY, exist_ok=True)
    for name, fn in [("connected", connected), ("connecting", connecting), ("qr", qr),
                     ("disconnected", disconnected)]:
        for scale, suffix in [(1, ""), (2, "@2x")]:
            n = 18 * scale
            write_png(os.path.join(TRAY, f"{name}{suffix}.png"), n, n, render(n, fn))

    # App icon: white "connected" glyph on a green rounded square.
    def rounded(u, v):
        r, m = 4.0, 0.0
        cu, cv = min(max(u, m + r), 18 - m - r), min(max(v, m + r), 18 - m - r)
        return math.hypot(u - cu, v - cv) <= r

    green = (37, 160, 90)
    bg_px = render(1024, rounded, color=green, ss=1)
    glyph = render(1024, lambda u, v: qr(u * 1.6 - 5.4, v * 1.6 - 5.4), color=(255, 255, 255), ss=1)
    out = []
    for i in range(0, len(bg_px), 4):
        a = glyph[i + 3] / 255
        out += [round(glyph[i + k] * a + bg_px[i + k] * (1 - a)) for k in range(3)] + [bg_px[i + 3]]
    write_png(os.path.join(ICONS, "app-icon.png"), 1024, 1024, out)


if __name__ == "__main__":
    main()
