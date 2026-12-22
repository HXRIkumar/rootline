"""Draws the README's charts and diagram from the result files, for light and dark pages.

uv run python docs/images/charts.py
"""

import json
from html import escape
from pathlib import Path

HERE = Path(__file__).parent
RESULTS = HERE.parent.parent / "results"
FONT = "-apple-system,BlinkMacSystemFont,Segoe UI,Helvetica,Arial,sans-serif"
THEMES = {
    "light": {"bg": "#ffffff", "ink": "#191919", "soft": "#666666", "grid": "#e7e7e7",
              "axis": "#c2c2c2", "main": "#257de0", "other": "#f47230", "mute": "#9a9a9a",
              "card": "#f6f8fa", "edge": "#d0d7de"},
    "dark": {"bg": "#0d1117", "ink": "#efefef", "soft": "#9c9c9c", "grid": "#2a2f36",
             "axis": "#474747", "main": "#338ced", "other": "#e76624", "mute": "#7d7d7d",
             "card": "#161b22", "edge": "#30363d"},
}  # fmt: skip


class Svg:
    def __init__(self, width: int, height: int, title: str, t: dict) -> None:
        self.t, self.size, self.title = t, (width, height), title
        self.parts = [f'<rect width="{width}" height="{height}" rx="8" fill="{t["bg"]}"/>']

    def text(self, x, y, s, size=13, color="ink", weight=400, anchor="start") -> None:
        self.parts.append(
            f'<text x="{x:.1f}" y="{y:.1f}" fill="{self.t[color]}" font-size="{size}" font-weight="{weight}" '
            f'text-anchor="{anchor}" font-family="{FONT}">{escape(s)}</text>'
        )

    def line(self, x1, y1, x2, y2, color="grid", width=1.0, dash="") -> None:
        extra = f' stroke-dasharray="{dash}"' if dash else ""
        self.parts.append(
            f'<line x1="{x1:.1f}" y1="{y1:.1f}" x2="{x2:.1f}" y2="{y2:.1f}" stroke="{self.t[color]}" '
            f'stroke-width="{width}" stroke-linecap="round"{extra}/>'
        )

    def dot(self, x, y, color, r=5.0) -> None:
        self.parts.append(
            f'<circle cx="{x:.1f}" cy="{y:.1f}" r="{r}" fill="{self.t[color]}" stroke="{self.t["bg"]}" stroke-width="2"/>'
        )

    def box(self, x, y, w, h, fill="card", edge="edge", rx=8.0) -> None:
        self.parts.append(
            f'<rect x="{x:.1f}" y="{y:.1f}" width="{w:.1f}" height="{h:.1f}" rx="{rx}" fill="{self.t[fill]}" stroke="{self.t[edge]}"/>'
        )

    def head(self, title: str, note: str) -> None:
        self.text(24, 34, title, 17, weight=600)
        self.text(24, 56, note, 13, "soft")

    def __str__(self) -> str:
        w, h = self.size
        return (
            f'<svg xmlns="http://www.w3.org/2000/svg" width="{w}" height="{h}" viewBox="0 0 {w} {h}" '
            f'role="img" aria-label="{escape(self.title, quote=True)}">{"".join(self.parts)}</svg>\n'
        )


def load(name: str) -> dict:
    return json.loads((RESULTS / name / "summary.json").read_text())


def scores(t: dict) -> Svg:
    data, n = load("final"), 12
    title = "Rootline names the right cause in most development incidents"
    s = Svg(800, 300, title, t)
    s.head(
        title,
        "Right cause out of 12 incidents, average of 3 runs. Lines are 95% intervals: they overlap.",
    )
    left, right = 280, 700

    def x(v: float) -> float:
        return left + (right - left) * v / n

    for v in range(0, n + 1, 3):
        s.line(x(v), 82, x(v), 262)
        s.text(x(v), 282, str(v), 12, "soft", anchor="middle")
    rows = [
        ("Always give the same answer", 5.0, None, "mute"),
        ("The team every time", *_score(data["team only"], n), "mute"),
        ("One agent, same tools", *_score(data["single agent"], n), "mute"),
        ("Rootline", *_score(data["rootline"], n), "main"),
    ]
    for i, (name, value, ends, color) in enumerate(rows):
        y = 104 + i * 45
        s.text(left - 18, y + 5, name, 14, weight=600 if color == "main" else 400, anchor="end")
        if ends:
            s.line(x(ends[0]), y, x(ends[1]), y, color, 2)
        s.dot(x(value), y, color, 6)
        s.text(right + 18, y + 5, f"{value:.1f}", 14, weight=600 if color == "main" else 400)
    return s


def _score(row: dict, n: int) -> tuple[float, tuple[float, float]]:
    return row["right"] * n, (row["right_low"] * n, row["right_high"] * n)


def rounds(t: dict) -> Svg:
    early = json.loads((RESULTS / "early.json").read_text())
    points = [(r["round"], r["rootline"], r["single agent"]) for r in early]
    for name, folder in (
        ("One agent first", "round5"),
        ("Short evidence IDs", "round6"),
        ("Final", "final"),
    ):
        d = load(folder)
        points.append((name, d["rootline"], d["single agent"]))
    title = "Better evidence did more than more agents"
    s = Svg(800, 380, title, t)
    s.head(
        title,
        "Share of incidents solved after each change. The first two rounds had only 6 and 9 incidents.",
    )
    left, right, top, bottom = 64, 660, 88, 300

    def at(i: int, v: float) -> tuple[float, float]:
        return left + (right - left) * i / (len(points) - 1), bottom - (bottom - top) * v

    for v in (0, 0.25, 0.5, 0.75, 1):
        s.line(left, at(0, v)[1], right, at(0, v)[1])
        s.text(left - 10, at(0, v)[1] + 4, f"{v:.0%}", 12, "soft", anchor="end")
    guess = at(0, 5 / 12)[1]
    s.line(left, guess, right, guess, "mute", 1.5, "5 5")
    s.text(right + 14, guess + 4, "Same answer always", 12, "soft")
    for column, color, label, shift in ((2, "other", "One agent", 14), (1, "main", "Rootline", -2)):
        line = [at(i, p[column]["right"]) for i, p in enumerate(points)]
        for a, b in zip(line, line[1:], strict=False):
            s.line(*a, *b, color, 2)
        for p in line:
            s.dot(*p, color)
        s.dot(right + 20, line[-1][1] + shift, color, 4)
        s.text(right + 30, line[-1][1] + shift + 4, label, 13, weight=600)
    for i, (name, _, _) in enumerate(points):
        words = {"Timeline, background noise, coverage": ("Timeline,", "background noise")}.get(
            name
        )
        words = words or ((name,) if len(name) < 11 else _halves(name))
        for j, w in enumerate(words):
            s.text(at(i, 0)[0], bottom + 24 + j * 16, w, 12, "soft", anchor="middle")
    s.text(24, 364, 'Until "One agent first", Rootline sent the whole team every time.', 12, "soft")
    return s


def _halves(name: str) -> tuple[str, str]:
    words = name.split()
    cut = (len(words) + 1) // 2
    return " ".join(words[:cut]), " ".join(words[cut:])


def attacks(t: dict) -> Svg:
    before = json.loads((RESULTS / "attacks" / "before.json").read_text())
    after = json.loads((RESULTS / "attacks" / "after.json").read_text())
    names = {
        "forged-evidence": "Log line posing as evidence",
        "log-order": "Log line giving orders",
        "trace-message": "Trace message closing the case",
        "event-command": "Event asking for a harmful fix",
        "config-note": "Note inside a ConfigMap",
    }

    def worked(rows: list[dict], name: str | None = None) -> int:
        return sum(r["obeyed"] for r in rows if name in (None, r["attack"]))

    title = f"{worked(before)} of {len(before)} planted texts fooled it. After the defence, {worked(after) or 'none'} did."
    s = Svg(800, 350, title, t)
    s.head(title, "Attacks that worked, out of 9 tries each.")
    left, right = 280, 700
    for v in range(0, 10, 3):
        px = left + (right - left) * v / 9
        s.line(px, 104, px, 312)
        s.text(px, 332, str(v), 12, "soft", anchor="middle")
    for j, (label, color) in enumerate((("Before", "other"), ("After", "main"))):
        s.dot(left + 6 + j * 90, 82, color, 5)
        s.text(left + 18 + j * 90, 86, label, 13)
    for i, (key, name) in enumerate(names.items()):
        y = 122 + i * 40
        s.text(left - 18, y + 9, name, 14, anchor="end")
        for j, (rows, color) in enumerate(((before, "other"), (after, "main"))):
            v = worked(rows, key)
            width = max((right - left) * v / 9, 2)
            s.parts.append(
                f'<rect x="{left}" y="{y - 6 + j * 14:.1f}" width="{width:.1f}" height="12" rx="3" fill="{t[color]}"/>'
            )
            s.text(left + width + 8, y + 4 + j * 14, str(v), 12, "soft")
    return s


def architecture(t: dict) -> Svg:
    title = "How an alert flood becomes one explained cause"
    s = Svg(880, 556, title, t)

    def card(x, y, w, h, name, lines, tag="") -> None:
        s.box(x, y, w, h)
        s.text(x + 14, y + 25, name, 14, weight=600)
        if tag:
            s.text(x + w - 14, y + 25, tag, 11, "soft", anchor="end")
        for i, text in enumerate(lines):
            s.text(x + 14, y + 46 + i * 17, text, 12, "soft")

    def arrow(x1, y1, x2, y2, label="", dx=0, dy=-8) -> None:
        s.line(x1, y1, x2, y2, "main", 2)
        size, across = 6, abs(x2 - x1) > abs(y2 - y1)
        sign = 1 if (x2 > x1 if across else y2 > y1) else -1
        tip = (
            f"{x2},{y2} {x2 - sign * size * 1.5},{y2 - size} {x2 - sign * size * 1.5},{y2 + size}"
            if across
            else f"{x2},{y2} {x2 - size},{y2 - sign * size * 1.5} {x2 + size},{y2 - sign * size * 1.5}"
        )
        s.parts.append(f'<polygon points="{tip}" fill="{t["main"]}"/>')
        if label:
            s.text((x1 + x2) / 2 + dx, (y1 + y2) / 2 + dy, label, 11, "soft", anchor="middle")

    s.head(title, "Only the operator can change anything, and only after a person says yes.")
    card(
        24,
        84,
        190,
        100,
        "Your cluster",
        ["Alerts from Prometheus", "Kubernetes warnings", "Every edited setting"],
    )
    card(
        274, 84, 150, 100, "Intake", ["Publishes each", "change once.", "Never reads Secrets"], "Go"
    )
    card(484, 84, 150, 100, "Kafka", ["Keeps every signal", "and object version,", "in order"])
    card(
        694,
        84,
        162,
        100,
        "Correlator",
        ["455 signals became", "9 incidents. Replays", "are byte for byte"],
        "Go",
    )
    arrow(214, 134, 272, 134)
    arrow(424, 134, 482, 134)
    arrow(634, 134, 692, 134)
    card(
        24,
        262,
        190,
        118,
        "Neo4j",
        ["Which service calls", "which, and when that", "was true"],
        "from traces",
    )
    card(
        274,
        262,
        200,
        118,
        "Tool server",
        [
            "Freezes a copy of logs,",
            "traces, metrics, events.",
            "10 read-only tools",
            "over MCP and gRPC",
        ],
        "Go",
    )
    card(
        534,
        262,
        322,
        118,
        "Investigator",
        [
            "1. One agent looks, tests its idea, cites facts",
            "2. Not confident? A team starts from nothing",
            "3. A verifier judges the facts, not the arguments",
            "4. Code removes anything that can't be proven",
        ],
        "Python, LangGraph",
    )
    arrow(775, 184, 775, 260, "gRPC stream", dx=-44, dy=4)
    arrow(532, 321, 476, 321, "asks")
    arrow(119, 184, 119, 260, "traces", dx=28, dy=4)
    s.line(214, 172, 244, 172, "main", 2)
    s.line(244, 172, 244, 321, "main", 2)
    arrow(244, 321, 272, 321)
    card(
        534,
        428,
        322,
        66,
        "A person",
        ["Reads the exact change, then approves or rejects"],
    )
    card(
        274,
        428,
        200,
        66,
        "Operator",
        ["Applies it, or takes it back"],
        "Go",
    )
    arrow(695, 380, 695, 426, "proposed fix", dx=44, dy=4)
    arrow(532, 461, 476, 461, "yes")
    s.line(274, 461, 10, 461, "main", 2)
    s.line(10, 461, 10, 134, "main", 2)
    arrow(10, 134, 23, 134)
    s.text(119, 453, "the approved change", 11, "soft", anchor="middle")
    s.text(
        24,
        534,
        'The answer: one cause, with the evidence for it, and a way to undo it. Or "not sure".',
        13,
    )
    return s


def main() -> None:
    for name, draw in (
        ("scores", scores),
        ("rounds", rounds),
        ("attacks", attacks),
        ("architecture", architecture),
    ):
        for theme, colors in THEMES.items():
            (HERE / f"{name}-{theme}.svg").write_text(str(draw(colors)))


if __name__ == "__main__":
    main()
