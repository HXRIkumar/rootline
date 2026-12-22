"""Draws the README's animation from a recorded run on development incident 23.

    uv run --with pillow python docs/images/story.py        (uses fonts that come with macOS)

The alerts and their times come from the incident; the answer, time and cost from the saved run.
"""

import json
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

HERE = Path(__file__).parent
SCALE = 2
SIZE = (880, 500)
BG, CARD, EDGE = "#0d1117", "#161b22", "#30363d"
INK, SOFT, BLUE, RED, AMBER, GREEN = (
    "#efefef",
    "#9c9c9c",
    "#338ced",
    "#eb6263",
    "#fbb315",
    "#0aac23",
)

ALERTS = [
    ("17:55:21", "ReplicasMismatch", "checkout", AMBER),
    ("17:55:21", "PodNotReady", "checkout", AMBER),
    ("17:55:35", "PendingPods", "otel-demo", RED),
    ("17:56:40", "RequestErrorRate", "frontend", AMBER),
    ("17:57:05", "NoRequests", "checkout", AMBER),
    ("17:57:05", "NoRequests", "email", AMBER),
    ("17:57:05", "NoRequests", "shipping", AMBER),
    ("17:57:05", "NoRequests", "payment", AMBER),
    ("17:57:05", "NoRequests", "currency", AMBER),
    ("17:58:05", "NoRequests", "accounting", AMBER),
    ("17:58:05", "NoRequests", "quote", AMBER),
    ("17:58:05", "NoRequests", "fraud-detection", AMBER),
]
STEPS = [
    "Reading the timeline",
    "Comparing every edited setting",
    "Following the failing calls",
    "Testing the explanation",
]


def font(size: int, bold: bool = False, mono: bool = False) -> ImageFont.FreeTypeFont:
    path = "/System/Library/Fonts/SFNSMono.ttf" if mono else "/System/Library/Fonts/SFNS.ttf"
    f = ImageFont.truetype(path, size * SCALE)
    f.set_variation_by_name("Bold" if bold else "Regular")
    return f


F = {
    "title": font(15, bold=True), "body": font(13), "bold": font(13, bold=True), "small": font(12),
    "mono": font(12, mono=True), "big": font(20, bold=True),
}  # fmt: skip


def recorded() -> dict:
    """The first saved run of rootline on incident 23."""
    runs = (HERE.parent.parent / "results" / "final" / "runs.jsonl").read_text().splitlines()
    rows = [json.loads(r) for r in runs]
    mine = [r for r in rows if r["incident"] == 23 and r["system"] == "rootline"]
    return min(mine, key=lambda r: r["run"])


class Frame:
    def __init__(self) -> None:
        self.image = Image.new("RGB", (SIZE[0] * SCALE, SIZE[1] * SCALE), BG)
        self.draw = ImageDraw.Draw(self.image)

    def text(
        self, x: float, y: float, s: str, f: str = "body", color: str = INK, anchor: str = "la"
    ) -> None:
        self.draw.text((x * SCALE, y * SCALE), s, font=F[f], fill=color, anchor=anchor)

    def box(self, x, y, w, h, fill=CARD, edge=EDGE, r=8) -> None:
        self.draw.rounded_rectangle(
            [x * SCALE, y * SCALE, (x + w) * SCALE, (y + h) * SCALE], r * SCALE, fill, edge, SCALE
        )

    def dot(self, x, y, color, r=4) -> None:
        self.draw.ellipse(
            [(x - r) * SCALE, (y - r) * SCALE, (x + r) * SCALE, (y + r) * SCALE], color
        )

    def wrap(self, s: str, width: int, f: str = "body") -> list[str]:
        lines, line = [], ""
        for word in s.split():
            if self.draw.textlength(f"{line} {word}".strip(), font=F[f]) > width * SCALE:
                lines.append(line)
                line = word
            else:
                line = f"{line} {word}".strip()
        return [*lines, line]


def frame(alerts: int, steps: int, parts: int, run: dict) -> Image.Image:
    """One picture: how many alerts, investigation steps and parts of the answer are showing."""
    p = Frame()
    cause = run["report"]["causes"][0]
    p.box(20, 20, 350, 460)
    p.text(38, 36, "What the on-call engineer gets", "title")
    p.text(
        38,
        60,
        f"{alerts} alert{'' if alerts == 1 else 's'}" if alerts else "All quiet",
        "small",
        SOFT,
    )
    for i, (at, name, service, color) in enumerate(ALERTS[:alerts]):
        y = 92 + i * 31
        faded = parts > 0
        p.dot(44, y + 8, EDGE if faded else color)
        p.text(56, y, at, "mono", SOFT)
        p.text(128, y, name, "bold", SOFT if faded else INK)
        p.text(352, y, service, "body", SOFT, "ra")

    p.box(390, 20, 470, 460, edge=BLUE if parts else EDGE)
    p.text(408, 36, "What Rootline sends", "title")
    if not parts:
        for i, step in enumerate(STEPS[:steps]):
            done = i < steps - 1
            p.dot(414, 82 + i * 28, GREEN if done else BLUE)
            p.text(428, 74 + i * 28, step, "body", SOFT if done else INK)
        return p.image
    p.text(408, 60, "One cause, with its evidence", "small", SOFT)
    y = 88
    p.text(408, y, cause["entity"].split("/", 1)[1], "big")
    p.text(842, y + 6, f"{cause['confidence']:.0%} sure", "bold", BLUE, "ra")
    y += 36
    for line in p.wrap(cause["explanation"], 430):
        p.text(408, y, line)
        y += 19
    if parts > 1:
        y += 14
        p.text(408, y, "Evidence", "bold")
        for at, fact in (
            ("17:54:47", "image changed to “hello-bench-arm64\\n:1.0.0”"),
            ("17:54:49", "Kubernetes: couldn't parse image name"),
            ("17:56:40", "frontend requests start failing"),
        ):
            y += 24
            p.text(408, y, at, "mono", BLUE)
            p.text(478, y, fact)
        y += 24
    if parts > 2:
        y += 14
        p.text(408, y, "Proposed fix", "bold")
        y += 22
        for line in p.wrap("Restore checkout's previous image. A person has to approve it.", 430):
            p.text(408, y, line)
            y += 19
        p.text(408, 448, f"{run['seconds']:.0f} seconds, ${run['usd']:.4f}", "small", SOFT)
        p.text(842, 448, "Recorded run, development incident", "small", SOFT, "ra")
    return p.image


def main() -> None:
    run = recorded()
    assert run["report"]["causes"][0]["entity"] == "otel-demo/Deployment/checkout"
    shots = [(frame(0, 0, 0, run), 900)]
    shots += [(frame(n, 0, 0, run), 420 if n < 5 else 150) for n in range(1, len(ALERTS) + 1)]
    shots[-1] = (shots[-1][0], 1200)
    shots += [(frame(len(ALERTS), n, 0, run), 650) for n in range(1, len(STEPS) + 1)]
    shots += [(frame(len(ALERTS), 4, n, run), ms) for n, ms in ((1, 2600), (2, 2600), (3, 5500))]
    small = [im.resize((1320, 750), Image.LANCZOS) for im, _ in shots]
    # One palette for the whole film, taken from a busy moment, the investigation and the answer.
    sample = Image.new("RGB", (1320, 2250))
    for i, n in enumerate((len(ALERTS), len(ALERTS) + 3, -1)):
        sample.paste(small[n], (0, 750 * i))
    palette = sample.quantize(160)
    images = [im.quantize(palette=palette, dither=Image.Dither.NONE) for im in small]
    images[0].save(
        HERE / "story.gif",
        save_all=True,
        append_images=images[1:],
        duration=[ms for _, ms in shots],
        loop=0,
        optimize=True,
    )


if __name__ == "__main__":
    main()
