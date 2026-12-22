"""Downloads OpenRCA, all 335 cases, and converts its 68 GB of telemetry to Parquet.

The authors recommend 80 GB of disk and 32 GB of memory. Neither is needed here: files are fetched and
converted one at a time, the raw file is deleted straight away, and DuckDB works within a fixed
amount of memory. A stopped run continues where it left off.

The answers are in the same files as the questions, so the two are separated on arrival.
"""

import argparse
import csv
import json
import re
import shutil
import sys
import tempfile
import time
import urllib.parse
import urllib.request
from pathlib import Path

import duckdb

REPO = "cdreetz/OpenRCA"
REVISION = "7a29a7c3600cc07b7760a6c5097d36ac8573f039"
HUB = "https://huggingface.co"
SYSTEMS = ("Telecom", "Bank", "Market/cloudbed-1", "Market/cloudbed-2")
TELEMETRY = re.compile(
    r"(?P<system>.+)/telemetry/(?P<day>\d{4}_\d\d_\d\d)/(log|metric|trace)/(?P<table>\w+)\.csv"
)
KEEP_FREE = 25e9  # bytes of disk that must stay free


def convert(raw: Path, target: Path) -> int:
    """Writes one CSV file as Parquet with the same rows and columns, and returns the row count."""
    target.parent.mkdir(parents=True, exist_ok=True)
    partial = target.with_suffix(".partial")
    con = duckdb.connect()
    con.execute("set memory_limit='2GB'; set threads=4; set preserve_insertion_order=false")
    con.execute(f"set temp_directory='{raw.parent}/.duckdb'")
    # Everything stays text. Guessing types on a sample could change a value further down the file.
    source = f"read_csv('{raw}', header=true, all_varchar=true, max_line_size=20000000)"
    con.execute(f"copy (select * from {source}) to '{partial}' (format parquet, codec zstd)")
    before = con.execute(f"select count(*) from {source}").fetchone()[0]
    after = con.execute(f"select count(*) from read_parquet('{partial}')").fetchone()[0]
    if before != after:
        raise ValueError(f"{raw.name}: {before} rows in, {after} out")
    partial.rename(target)  # last, so a finished file is always a complete one
    return after


def separate(query: Path, record: Path, system: str, data: Path) -> int:
    """Puts the questions with the evidence, and everything that gives answers away elsewhere."""
    answers = data / "answers" / "openrca" / system
    questions = data / "openrca" / system
    for folder in (answers, questions):
        folder.mkdir(parents=True, exist_ok=True)
    shutil.copy(query, answers / "query.csv")
    shutil.copy(record, answers / "record.csv")
    with query.open(newline="") as f, (questions / "questions.csv").open("w", newline="") as out:
        writer = csv.writer(out)
        writer.writerow(["row", "task", "question"])
        rows = list(csv.DictReader(f))
        for i, r in enumerate(rows):
            writer.writerow([i, r["task_index"], r["instruction"]])
    return len(rows)


def fetch(path: str, target: Path, size: int | None = None) -> None:
    """Downloads a file, continuing after a dropped connection."""
    url = f"{HUB}/datasets/{REPO}/resolve/{REVISION}/{urllib.parse.quote(path)}"
    target.unlink(missing_ok=True)
    for attempt in range(8):
        done = target.stat().st_size if target.exists() else 0
        request = urllib.request.Request(url, headers={"Range": f"bytes={done}-"} if done else {})
        try:
            with urllib.request.urlopen(request, timeout=60) as r, target.open("ab") as f:
                shutil.copyfileobj(r, f, 1 << 20)
        except OSError as e:
            print(f"  {path}: {e}; trying again", file=sys.stderr)
            time.sleep(min(60, 5 * 2**attempt))
            continue
        if size is None or target.stat().st_size == size:
            return
    raise OSError(f"could not download {path}")


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--data", type=Path, default=Path("data"))
    parser.add_argument("--systems", nargs="*", default=SYSTEMS, choices=SYSTEMS)
    args = parser.parse_args()
    args.data.mkdir(exist_ok=True)
    url = f"{HUB}/api/datasets/{REPO}/tree/{REVISION}?recursive=true&limit=1000"
    with urllib.request.urlopen(url, timeout=60) as r:
        files = {f["path"]: f["size"] for f in json.load(r) if f["type"] == "file"}

    with tempfile.TemporaryDirectory(dir=args.data) as folder:
        tmp = Path(folder)
        total = 0
        for system in args.systems:
            fetch(f"{system}/query.csv", tmp / "query.csv")
            fetch(f"{system}/record.csv", tmp / "record.csv")
            total += separate(tmp / "query.csv", tmp / "record.csv", system, args.data)
        print(f"{total} cases", flush=True)
        for path, size in sorted(files.items(), key=lambda f: f[1]):  # small files first
            found = TELEMETRY.fullmatch(path)
            if not found or found["system"] not in args.systems:
                continue
            name = f"{found['table']}.parquet"
            target = args.data / "openrca" / found["system"] / found["day"] / name
            if target.exists():
                continue
            if shutil.disk_usage(args.data).free - size < KEEP_FREE:
                sys.exit(f"stopped before {path}: it would leave less than 25 GB of disk free")
            raw = tmp / "raw.csv"
            fetch(path, raw, size)
            rows = convert(raw, target)
            raw.unlink()
            print(
                f"{path}: {rows:,} rows, {size / 1e6:.0f} -> {target.stat().st_size / 1e6:.1f} MB",
                flush=True,
            )


if __name__ == "__main__":
    main()
