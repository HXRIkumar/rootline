"""Guesses that need no investigation. Any real system has to beat these."""

import argparse
from pathlib import Path

import duckdb

from rootline.evals.score import DEV, load_answers, score

FLAGS = "otel-demo/ConfigMap/flagd-config"


def constant(incident: Path) -> list[str]:
    """Always blames the demo app's feature-flag file."""
    return [FLAGS]


def injected_object(incident: Path) -> list[str]:
    """Blames any fault-injection object mentioned in the cluster's events, else the flag file."""
    rows = duckdb.sql(
        f"""select namespace || '/' || object_kind || '/' || object_name
            from '{incident}/events.parquet'
            where object_kind ilike '%chaos' group by 1 order by count(*) desc limit 1"""
    ).fetchall()
    return [rows[0][0]] if rows else [FLAGS]


BASELINES = {"constant guess": constant, "injected-fault search": injected_object}


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--data", type=Path, default=Path("data"))
    args = parser.parse_args()
    answers = load_answers(args.data / "answers" / "itbench.jsonl", DEV)
    print(f"{len(DEV)} development incidents")
    print("| Baseline | Right cause | Precision at full recall | Solved |\n|---|---|---|---|")
    for name, guess in BASELINES.items():
        done = {
            i: score(a, guess(args.data / "itbench" / f"Scenario-{i}")) for i, a in answers.items()
        }
        solved = [str(i) for i, s in sorted(done.items()) if s.top1]
        average = sum(s.precision_at_full_recall for s in done.values()) / len(done)
        print(f"| {name} | {len(solved)}/{len(done)} | {average:.0%} | {', '.join(solved)} |")


if __name__ == "__main__":
    main()
