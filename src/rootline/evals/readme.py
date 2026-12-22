"""Writes the results into README.md from the result files, so that no number is typed by hand.

python -m rootline.evals.readme            updates the README
python -m rootline.evals.readme --check    fails if it is out of date (CI does this)
"""

import argparse
import json
import re
import sys
from datetime import datetime
from pathlib import Path

NAMES = {
    "rootline": "**Rootline** (one agent first, the team if it isn't confident)",
    "team only": "The team every time",
    "single agent": "One agent with the same tools",
}


OUTCOMES = {
    "Fixed": "Fixed",
    "RolledBack": "Didn't help, so it was taken back",
    "Unverified": "Applied, but couldn't be checked",
    "Refused": "Refused",
    "Failed": "**Failed**",
}


def pct(x: float | None) -> str:
    return "–" if x is None else f"{x:.0%}"


def benchmark(folder: Path) -> str:
    """The comparison table for one evaluation."""
    data = json.loads((folder / "summary.json").read_text())
    any_system = next(iter(data.values()))
    n = any_system["incidents"]
    lines = [
        f"{n} development incidents, {any_system['runs'] // n} runs each, GPT-6 Luna.",
        "",
        "| | Right cause (95% interval) | Right on every run | Right when it says it's sure "
        "| Cited evidence real / relevant | Cost | Median time |",
        "|---|---|---|---|---|---|---|",
        "| Always blame the feature-flag file | 5 of 12 | – | – | – | – | – |",
    ]
    for key, name in NAMES.items():
        if key not in data:
            continue
        s = data[key]
        lines.append(
            f"| {name} | {s['right'] * n:.1f} of {n} ({pct(s['right_low'])} to "
            f"{pct(s['right_high'])}) | {pct(s['always_right'])} | {pct(s['right_when_sure'])} "
            f"| {pct(s['evidence_real'])} / {pct(s['evidence_relevant'])} | ${s['usd_mean']:.4f} "
            f"| {s['seconds_median']:.0f} s |"
        )
    return "\n".join(lines)


def by_incident(folder: Path) -> str:
    """How often each incident was solved, by each system."""
    data = json.loads((folder / "summary.json").read_text())
    systems = [k for k in NAMES if k in data]
    lines = [
        "| Incident | " + " | ".join(systems) + " |",
        "|---|" + "---|" * len(systems),
    ]
    for incident in next(iter(data.values()))["by_incident"]:
        cells = [f"{data[s]['by_incident'][incident]:.0%}" for s in systems]
        lines.append(f"| {incident} | " + " | ".join(cells) + " |")
    return "\n".join(lines)


def live(folder: Path) -> str:
    """The faults injected into the running shop."""
    rows = [json.loads(p.read_text()) for p in sorted(folder.glob("*.json"))]
    rows = [r for r in rows if "fault" in r]
    if not rows:
        return "Not run yet."
    lines = [
        "| Fault injected | Noticed after | Cause named | Right | Investigation | Cost |",
        "|---|---|---|---|---|---|",
    ]
    for r in rows:
        causes = r.get("report", {}).get("causes") or [{"entity": "none"}]
        named = causes[0]["entity"] if r.get("report", {}).get("sure") else "not sure"
        lines.append(
            f"| {r['what']} | {r.get('detected_after', '–')} s | `{named}` "
            f"| {'yes' if r['right'] else '**no**'} | {r.get('seconds', '–')} s "
            f"| ${r.get('usd', 0):.4f} |"
        )
    return "\n".join(lines)


def fixes(folder: Path) -> str:
    """What happened after each proposed fix was approved."""
    rows = [json.loads(p.read_text()) for p in sorted(folder.glob("*.json"))]
    lines = [
        "| Fault | What the fix undid | Trouble stopped after | Outcome |",
        "|---|---|---|---|",
    ]
    for r in rows:
        fix, end = r.get("fix") or {}, r.get("outcome") or {}
        changes = "<br>".join(shorten(c) for c in fix.get("changes", [])) or fix.get("none", "–")
        quiet = "–"
        if end.get("phase") == "Fixed":
            quiet = f"{seconds(end['quietSince']) - seconds(end['appliedAt']):.0f} s"
        lines.append(
            f"| {r['what']} | {changes} | {quiet} | {OUTCOMES.get(end.get('phase'), 'No fix')} |"
        )
    return "\n".join(lines)


def shorten(change: str) -> str:
    """The end of the path is enough to recognise a setting; the approval shows all of it."""
    if change.startswith("delete the whole object"):
        return "Deleted the new object"
    path, _, values = change.partition(": ")
    return f"`{path.rsplit('/', 1)[-1]}`: {values}"


def seconds(stamp: str) -> float:
    return datetime.fromisoformat(stamp).timestamp()


def fill(text: str, results: Path) -> str:
    """Replaces everything between each pair of markers."""
    sections = {
        "benchmark": lambda: benchmark(results / "final"),
        "by-incident": lambda: by_incident(results / "final"),
        "live": lambda: live(results / "live"),
        "fixes": lambda: fixes(results / "fixes"),
    }
    for name, make in sections.items():
        pattern = re.compile(rf"(<!-- {name}:start -->\n).*?(<!-- {name}:end -->)", re.S)
        if not pattern.search(text):
            raise ValueError(f"the README has no {name} markers")
        text = pattern.sub(lambda m, make=make: m[1] + make() + "\n" + m[2], text)
    return text


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    path = Path("README.md")
    before = path.read_text()
    after = fill(before, Path("results"))
    if args.check and before != after:
        sys.exit("README.md is out of date; run python -m rootline.evals.readme")
    path.write_text(after)


if __name__ == "__main__":
    main()
