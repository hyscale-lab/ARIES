#!/usr/bin/env python3
"""Draws the README's charts as SVG, from the means in notes.md.

    python3 charts.py   # writes start-latency.svg and memory.svg next to it
"""
import html
import os

HERE = os.path.dirname(os.path.abspath(__file__))
FONT = "font-family='-apple-system, Segoe UI, Helvetica, Arial, sans-serif'"
INK, MUTED, GRID = "#1f2328", "#59636e", "#d1d9e0"
# Okabe-Ito hues: distinguishable with colour-vision deficiencies.
READY, CONFIG, REQUEST = "#0072B2", "#E69F00", "#56B4E9"


def svg(width, height, body):
    return (f"<svg xmlns='http://www.w3.org/2000/svg' width='{width}' height='{height}' "
            f"viewBox='0 0 {width} {height}' {FONT}>\n"
            f"<rect width='100%' height='100%' fill='#ffffff'/>\n{body}</svg>\n")


def text(x, y, value, size=13, fill=INK, anchor="start", weight="normal"):
    return (f"<text x='{x}' y='{y}' font-size='{size}' fill='{fill}' text-anchor='{anchor}' "
            f"font-weight='{weight}'>{html.escape(str(value))}</text>\n")


def bar_chart(title, subtitle, rows, segments, unit, xmax, ticks, path, note="", label_width=300):
    """Horizontal stacked bars. rows: (label, [segment values], total label, bold)."""
    left, right, top, row_h, bar_h = label_width, 110, 92, 40, 20
    plot_w = 820 - left - right
    height = top + row_h * len(rows) + (66 if note else 46)
    scale = plot_w / xmax
    out = text(16, 28, title, 17, weight="bold") + text(16, 50, subtitle, 13, MUTED)
    # Legend
    x = 16
    for name, colour in segments:
        if name:
            out += f"<rect x='{x}' y='62' width='12' height='12' rx='2' fill='{colour}'/>\n"
            out += text(x + 18, 73, name, 12, MUTED)
            x += 26 + 7.2 * len(name)
    # Grid and axis
    for tick in ticks:
        gx = left + tick * scale
        out += f"<line x1='{gx}' y1='{top - 6}' x2='{gx}' y2='{top + row_h * len(rows)}' stroke='{GRID}' stroke-width='1'/>\n"
        out += text(gx, top + row_h * len(rows) + 18, f"{tick:g}{unit}", 11, MUTED, "middle")
    for i, (label, values, total, bold) in enumerate(rows):
        y = top + i * row_h + (row_h - bar_h) / 2
        out += text(left - 12, y + bar_h - 5, label, 13, INK, "end", "bold" if bold else "normal")
        x = left
        drawn = [(v, c) for v, (_, c) in zip(values, segments) if v]
        for j, (value, colour) in enumerate(drawn):
            w = max(value * scale - (2 if j < len(drawn) - 1 else 0), 1.5)
            out += f"<rect x='{x:.1f}' y='{y}' width='{w:.1f}' height='{bar_h}' rx='3' fill='{colour}'><title>{value:g}{unit}</title></rect>\n"
            x += value * scale
        out += text(x + 8, y + bar_h - 5, total, 13, INK, weight="bold" if bold else "normal")
    if note:
        out += text(16, height - 12, note, 11, MUTED)
    with open(os.path.join(HERE, path), "w") as handle:
        handle.write(svg(820, height, out))


bar_chart(
    "Time until an OpenClaw harness answers its first request",
    "Means on m510 nodes; replay or fake model. Lower is better.",
    [
        ("Fresh start via ARIES on Kubernetes (today)", [17.7, 0, 3.3], "≈ 21 s", False),
        ("Fresh container (Docker)", [14.0, 0, 3.5], "17.5 s", False),
        ("Fresh Firecracker VM boot", [23.8, 0, 3.6], "27.4 s", False),
        ("CRIU container restore", [5.5, 0, 0], "5.5 s to ready*", False),
        ("Firecracker snapshot restore", [0.14, 0, 2.24], "2.4 s", True),
        ("Snapshot restore + task's target & token", [0.12, 1.40, 2.32], "3.8 s", True),
    ],
    [("Starting until ready", READY), ("Applying the task's config", CONFIG), ("First request", REQUEST)],
    " s", 30, [0, 5, 10, 15, 20, 25, 30], "start-latency.svg",
    note="* CRIU: first request not measured; making each checkpoint takes about 93 s.")

bar_chart(
    "Host memory per OpenClaw harness",
    "Fresh: memory of one harness. Clones: host memory each one adds. Lower is better.",
    [
        ("Fresh start via ARIES on Kubernetes", [727], "727 MiB", False),
        ("Fresh Firecracker VM boot", [862], "862 MiB", False),
        ("Snapshot clone (8 at once)", [203], "203 MiB", True),
        ("Snapshot clone (16 at once)", [211], "211 MiB", True),
    ],
    [("", READY)],
    " MiB", 1000, [0, 200, 400, 600, 800, 1000], "memory.svg",
    note="Clones also share about 283 MiB of snapshot memory through the host's page cache, counted once for all.")
print("wrote start-latency.svg and memory.svg")
