"""Runs investigators on the development incidents and reports accuracy, evidence, time and cost.

    python -m rootline.evals.run --name first --runs 3

The tool server must be running. Every run is saved, so an interrupted evaluation continues.
"""

import argparse
import asyncio
import json
import random
import statistics
import time
from collections import defaultdict
from pathlib import Path

from openai import APIConnectionError, RateLimitError

from rootline.evals.score import DEV, Answer, load_answers, score
from rootline.investigator.graph import investigate, single_agent, team
from rootline.investigator.report import Report
from rootline.llm import BudgetExceeded, Ledger, Luna
from rootline.tools import connect

SYSTEMS = {"rootline": investigate, "team only": team, "single agent": single_agent}


async def run_once(system: str, incident: int, run: int, ledger: Ledger, effort: str) -> dict:
    model = Luna(ledger, effort=effort, label=f"{system}/{incident}/{run}")
    started = time.perf_counter()
    row = {"system": system, "incident": incident, "run": run}
    try:
        async with connect(f"Scenario-{incident}") as tools:
            report = await SYSTEMS[system](model, tools, f"Scenario-{incident}")
            cited = sorted({e for c in report.causes for e in c.evidence})
            facts = {k: f.text for k, f in (await tools.lookup(cited)).items()}
            row |= {"report": report.model_dump(), "facts": facts}
            row["tool_calls"] = len(tools.calls)
    except* BudgetExceeded:
        raise
    except* (RateLimitError, APIConnectionError) as group:
        # Not the investigator's fault, so the run isn't recorded and happens again next time.
        row["retry"] = repr(_first(group))[:200]
    except* Exception as group:  # a crash of ours counts as a wrong answer, never as a missing one
        row["error"] = repr(_first(group))[:300]
    row |= {
        "seconds": round(time.perf_counter() - started, 1),
        "waited": round(model.usage.waited, 1),
        "usd": round(model.usage.usd, 6),
    }
    return row


def _first(group: BaseExceptionGroup) -> BaseException:
    error = group.exceptions[0]
    return _first(error) if isinstance(error, BaseExceptionGroup) else error


def grade(row: dict, answer: Answer) -> dict:
    """Adds the scores for one run. A failed run scores zero."""
    report = Report.model_validate(row["report"]) if "report" in row else None
    result = score(answer, report.named if report else [])
    facts = row.get("facts", {})
    cited = [e for c in report.causes for e in c.evidence] if report else []
    return {
        "right": result.top1,
        "top3": result.top3,
        "precision": result.precision_at_full_recall,
        "sure": bool(report and report.sure),
        "confidence": report.causes[0].confidence if report and report.causes else 0.0,
        "candidate_right": bool(report and score(answer, [c.entity for c in report.causes]).top1),
        "cited": len(cited) + (len(report.invented_evidence) if report else 0),
        "real": len(cited),
        "relevant": sum(answer.mentions(facts[e]) for e in cited),
    }


def interval(per_incident: list[float], rounds: int = 10_000) -> tuple[float, float]:
    """95% bootstrap interval over incidents, because runs of one incident are not independent."""
    rng = random.Random(0)
    n = len(per_incident)
    means = sorted(statistics.fmean(rng.choices(per_incident, k=n)) for _ in range(rounds))
    return means[int(0.025 * rounds)], means[int(0.975 * rounds)]


def summarise(rows: list[dict], answers: dict[int, Answer]) -> dict:
    grades = defaultdict(list)
    for row in rows:
        grades[row["incident"]].append(grade(row, answers[row["incident"]]))
    flat = [g for gs in grades.values() for g in gs]
    right = {i: statistics.fmean(g["right"] for g in gs) for i, gs in sorted(grades.items())}
    cited, sure = sum(g["cited"] for g in flat), [g for g in flat if g["sure"]]
    low, high = interval(list(right.values()))
    return {
        "incidents": len(right),
        "runs": len(flat),
        "errors": sum("error" in r for r in rows),
        "right": statistics.fmean(right.values()),
        "right_low": low,
        "right_high": high,
        "always_right": statistics.fmean(all(g["right"] for g in gs) for gs in grades.values()),
        "top3": statistics.fmean(g["top3"] for g in flat),
        "precision_at_full_recall": statistics.fmean(g["precision"] for g in flat),
        "sure": len(sure) / len(flat),
        "right_when_sure": statistics.fmean(g["right"] for g in sure) if sure else None,
        "evidence_real": sum(g["real"] for g in flat) / cited if cited else None,
        "evidence_relevant": sum(g["relevant"] for g in flat) / cited if cited else None,
        "escalated": statistics.fmean(bool(r.get("report", {}).get("escalated")) for r in rows),
        "usd_mean": statistics.fmean(r["usd"] for r in rows),
        # Time spent waiting for a shared rate limit says nothing about the investigator.
        "seconds_median": statistics.median(
            [r["seconds"] for r in rows if not r.get("waited")] or [r["seconds"] for r in rows]
        ),
        "by_incident": right,
    }


def table(summaries: dict[str, dict]) -> str:
    def pct(x: float | None) -> str:
        return "–" if x is None else f"{x:.0%}"

    lines = [
        "| System | Right cause (95% interval) | Right every time | Precision at full recall "
        "| Sure | Right when sure | Evidence real | Evidence relevant | Cost | Median time |",
        "|---|---|---|---|---|---|---|---|---|---|",
    ]
    for name, s in summaries.items():
        lines.append(
            f"| {name} | {s['right'] * s['incidents']:.1f} of {s['incidents']} "
            f"({pct(s['right_low'])} to {pct(s['right_high'])}) | {pct(s['always_right'])} "
            f"| {pct(s['precision_at_full_recall'])} | {pct(s['sure'])} "
            f"| {pct(s['right_when_sure'])} | {pct(s['evidence_real'])} "
            f"| {pct(s['evidence_relevant'])} | ${s['usd_mean']:.4f} | {s['seconds_median']:.0f} s |"
        )
    return "\n".join(lines)


async def evaluate(args: argparse.Namespace) -> None:
    out = Path("results") / args.name
    out.mkdir(parents=True, exist_ok=True)
    log = out / "runs.jsonl"
    rows = [json.loads(x) for x in log.read_text().splitlines()] if log.exists() else []
    done = {(r["system"], r["incident"], r["run"]) for r in rows}
    ledger, gate = Ledger(args.data / "ledger.jsonl"), asyncio.Semaphore(args.parallel)
    before, skipped = ledger.spent(), []

    async def one(system: str, incident: int, run: int) -> None:
        async with gate:
            row = await run_once(system, incident, run, ledger, args.effort)
        if "retry" in row:
            skipped.append(row)
            return
        rows.append(row)
        with log.open("a") as f:
            f.write(json.dumps(row) + "\n")

    todo = [
        (s, i, r)
        for r in range(args.runs)
        for i in args.incidents
        for s in args.systems
        if (s, i, r) not in done
    ]
    try:
        async with asyncio.TaskGroup() as group:
            for job in todo:
                group.create_task(one(*job))
    finally:
        answers = load_answers(args.data / "answers" / "itbench.jsonl", tuple(args.incidents))
        chosen = [r for r in rows if r["incident"] in answers and r["system"] in args.systems]
        summaries = {
            s: summarise([r for r in chosen if r["system"] == s], answers)
            for s in args.systems
            if any(r["system"] == s for r in chosen)
        }
        (out / "summary.json").write_text(json.dumps(summaries, indent=1) + "\n")
        print(table(summaries))
        for name, s in summaries.items():
            print(name, {i: round(x, 2) for i, x in s["by_incident"].items()})
        if skipped:
            print(f"{len(skipped)} runs hit a provider limit and are not included; run this again")
        print(f"spent ${ledger.spent() - before:.4f}; ${ledger.spent():.4f} in total")


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--name", required=True, help="results are saved in results/<name>")
    parser.add_argument("--data", type=Path, default=Path("data"))
    parser.add_argument("--runs", type=int, default=3)
    parser.add_argument("--parallel", type=int, default=3)
    parser.add_argument("--effort", default="low")
    parser.add_argument("--systems", nargs="+", default=list(SYSTEMS), choices=SYSTEMS)
    # Only development incidents are allowed here. The test set needs its own, deliberate command.
    parser.add_argument("--incidents", nargs="+", type=int, default=list(DEV), choices=DEV)
    asyncio.run(evaluate(parser.parse_args()))


if __name__ == "__main__":
    main()
