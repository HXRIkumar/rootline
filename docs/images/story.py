"""Draws the README's demo, as a GIF and an MP4, from a recorded run on development incident 23.

    uv run --with pillow python docs/images/story.py     (needs ffmpeg and the fonts in macOS)

It is drawn for a phone: tall, with big text. The first frame is the finished result, so it still
makes sense where GIFs don't play. The alerts and their times come from the incident. The cause,
proof, fix, time and cost come from the saved run, put in plain words.
"""

import json
import subprocess
import tempfile
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

HERE = Path(__file__).parent
SCALE = 3
W, H = 360, 510
BG, CARD, EDGE = "#0d1117", "#161b22", "#30363d"
INK, SOFT, BLUE, RED, GREEN = "#ffffff", "#adb5bf", "#58a6ff", "#ff6b6b", "#3fd068"
REDDISH = "#2d1a20"

# Alert names in plain words: ReplicasMismatch, PodNotReady, PendingPods, RequestErrorRate and
# NoRequests. "shop" is the namespace, otel-demo.
ALERTS = [
    ("17:55:21", "checkout", "copies missing"),
    ("17:55:21", "checkout", "not ready"),
    ("17:55:35", "shop", "stuck starting"),
    ("17:56:40", "frontend", "errors"),
    ("17:57:05", "checkout", "no requests"),
    ("17:57:05", "email", "no requests"),
    ("17:57:05", "shipping", "no requests"),
    ("17:57:05", "payment", "no requests"),
    ("17:57:05", "currency", "no requests"),
    ("17:58:05", "accounting", "no requests"),
    ("17:58:05", "quote", "no requests"),
    ("17:58:05", "fraud-detection", "no requests"),
]
QUESTIONS = ["What changed?", "What is failing?", "What happened first?"]
# Each time is in a fact that the run cited.
PROOF = [
    ("17:54:47", "Checkout is updated", "E389284"),
    ("17:54:59", "The new version can't start", "E293460"),
    ("17:56:40", "The shop shows errors", "E949425"),
]


def font(size: int, weight: str = "Regular") -> ImageFont.FreeTypeFont:
    f = ImageFont.truetype("/System/Library/Fonts/SFNS.ttf", size * SCALE)
    f.set_variation_by_name(weight)
    return f


def recorded() -> dict:
    """The first saved run of rootline on incident 23."""
    runs = (HERE.parent.parent / "results" / "final" / "runs.jsonl").read_text().splitlines()
    rows = [json.loads(r) for r in runs]
    mine = [r for r in rows if r["incident"] == 23 and r["system"] == "rootline"]
    return min(mine, key=lambda r: r["run"])


class Frame:
    def __init__(self) -> None:
        self.image = Image.new("RGB", (W * SCALE, H * SCALE), BG)
        self.draw = ImageDraw.Draw(self.image)

    def text(self, x, y, s, size=16, color=INK, weight="Regular", anchor="ls") -> None:
        self.draw.text((x * SCALE, y * SCALE), s, color, font(size, weight), anchor)

    def box(self, x, y, w, h, fill=CARD, edge=EDGE, r=12, line=1) -> None:
        corners = [x * SCALE, y * SCALE, (x + w) * SCALE, (y + h) * SCALE]
        self.draw.rounded_rectangle(corners, r * SCALE, fill, edge, line * SCALE)


def opening() -> Image.Image:
    p = Frame()
    p.text(24, 220, "It's 17:55.", 34, INK, "Bold")
    p.text(24, 262, "Alarms go off at", 34, INK, "Bold")
    p.text(24, 304, "an online shop.", 34, INK, "Bold")
    return p.image


def alarms(n: int) -> Image.Image:
    p = Frame()
    p.text(16, 42, f"{n} alert{'' if n == 1 else 's'}", 30, RED, "Bold")
    p.text(344, 42, "Which one matters?" if n == len(ALERTS) else "", 16, INK, "Semibold", "rs")
    for i, (at, service, what) in enumerate(ALERTS[:n]):
        y = 60 + i * 37
        p.box(12, y, 336, 32, REDDISH, REDDISH, 8)
        p.text(22, y + 22, at[:5], 15, SOFT)
        p.text(70, y + 22, service, 16, INK, "Semibold")
        p.text(338, y + 22, what, 15, RED, anchor="rs")
    return p.image


def answer(run: dict, questions: int = 0, parts: int = 0) -> Image.Image:
    """The alerts on top and Rootline below: first its questions, then the parts of its answer."""
    p = Frame()
    p.text(16, 34, "12 alerts", 24, RED, "Bold")
    p.text(344, 34, "in under 3 minutes", 16, SOFT, anchor="rs")
    for i, (_, service, _) in enumerate(ALERTS):
        x, y = 12 + i % 3 * 114, 46 + i // 3 * 29
        p.box(x, y, 108, 25, REDDISH, REDDISH, 7)
        p.text(x + 54, y + 17, service, 14, "#ffc9c9", anchor="ms")

    p.box(12, 172, 336, 326, edge=GREEN if parts else BLUE, line=2)
    if not parts:
        p.text(28, 212, "Rootline investigates", 24, INK, "Bold")
        for i, q in enumerate(QUESTIONS[:questions]):
            p.text(28, 262 + i * 42, q, 20, INK if i == questions - 1 else SOFT)
        return p.image

    cause = run["report"]["causes"][0]
    p.text(28, 200, "Rootline finds 1 cause", 16, GREEN, "Semibold")
    p.text(332, 200, f"{cause['confidence']:.0%} sure", 16, GREEN, "Semibold", "rs")
    p.text(28, 233, "Checkout is broken", 28, INK, "Bold")
    p.text(28, 258, "The last update has a typo in it.", 17)
    if parts > 1:
        p.text(28, 292, "Proof", 16, BLUE, "Bold")
        for i, (at, fact, _) in enumerate(PROOF):
            p.text(28, 316 + i * 24, at[:5], 16, SOFT)
            p.text(78, 316 + i * 24, fact, 17)
    if parts > 2:
        p.text(28, 400, "Fix", 16, BLUE, "Bold")
        p.text(28, 424, "Correct the typo.", 17)
        p.text(28, 448, "A person approves it first.", 17)
        p.text(28, 482, f"{run['seconds']} seconds", 17, GREEN, "Bold")
        p.text(332, 482, f"cost ${run['usd']:.3f}", 17, GREEN, "Bold", "rs")
    return p.image


def save_mp4(
    shots: list[tuple[Image.Image, int]], path: Path, fps: int = 30, fade: int = 6
) -> None:
    """H.264 that phones can play, starting before it has fully loaded, with a short fade per cut."""
    with tempfile.TemporaryDirectory() as folder:
        lines, last, n = [], None, 0
        for image, ms in shots:
            steps = [Image.blend(last, image, i / fade) for i in range(1, fade)] if last else []
            hold = ms / 1000 - len(steps) / fps
            for picture, seconds in [*((s, 1 / fps) for s in steps), (image, hold)]:
                picture.save(f"{folder}/{n}.png", compress_level=1)
                lines.append(f"file '{n}.png'\nduration {seconds:.4f}")
                n += 1
            last = image
        lines.append(f"file '{n - 1}.png'")
        Path(folder, "list.txt").write_text("\n".join(lines))
        subprocess.run(
            ["ffmpeg", "-y", "-loglevel", "error", "-f", "concat", "-i", f"{folder}/list.txt",
             "-vf", f"fps={fps},format=yuv420p", "-c:v", "libx264", "-crf", "18",
             "-movflags", "+faststart", str(path)],
            check=True,
        )  # fmt: skip


def main() -> None:
    run = recorded()
    assert run["report"]["causes"][0]["entity"] == "otel-demo/Deployment/checkout"
    assert all(at in run["facts"][fact] for at, _, fact in PROOF)
    result = answer(run, parts=3)
    shots = [(result, 3500), (opening(), 1800)]
    shots += [(alarms(n), 450 if n < 5 else 180) for n in range(1, len(ALERTS))]
    shots += [(alarms(len(ALERTS)), 1800)]
    shots += [(answer(run, questions=n), 850) for n in range(1, len(QUESTIONS) + 1)]
    shots += [(answer(run, parts=1), 2400), (answer(run, parts=2), 3000), (result, 4500)]

    # One palette for the whole film, taken from the alerts, the investigation and the result.
    busy = [shots[13][0], shots[16][0], result]
    sample = Image.new("RGB", (W * SCALE, H * SCALE * 3))
    for i, image in enumerate(busy):
        sample.paste(image, (0, H * SCALE * i))
    palette = sample.quantize(128)
    images = [im.quantize(palette=palette, dither=Image.Dither.NONE) for im, _ in shots]
    images[0].save(
        HERE / "rootline-demo.gif",
        save_all=True,
        append_images=images[1:],
        duration=[ms for _, ms in shots],
        loop=0,
        optimize=True,
    )
    save_mp4(shots, HERE / "rootline-demo.mp4")


if __name__ == "__main__":
    main()
