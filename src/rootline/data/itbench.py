"""Downloads the public ITBench-AA incidents and turns them into one tidy Parquet layout.

Two things matter here:

* The answers ship inside each incident folder. Only the file types in ``EVIDENCE`` are ever written
  to the evidence folder; answers go to a separate folder that the tools never open.
* The incidents come in two formats. Both become the same tables, so nothing later needs to know.
"""

import argparse
import json
import re
import shutil
import tempfile
import urllib.request
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

import duckdb

REPO = "ArtificialAnalysis/ITBench-AA"
REVISION = "76df38a82288f75ba9e41dc8c515033332497473"
HUB = "https://huggingface.co"

EVIDENCE = re.compile(
    r"(alerts/[^/]+\.json|alerts_in_alerting_state[^/]*\.json|metrics/[^/]+\.tsv"
    r"|k8s_events_raw\.tsv|k8s_objects_raw\.tsv|otel_logs_raw\.tsv|otel_traces_raw\.tsv)"
)
TABLES = ("alerts", "events", "objects", "logs", "traces", "metrics")

# {src} is a read_csv(...) call. "old" is the raw OpenTelemetry export, "new" the flattened one.
_ATTR = "nullif(regexp_extract({col}, '''{key}'': ''([^'']*)''', 1), '')"


def _attr(col: str, key: str) -> str:
    return _ATTR.format(col=col, key=key.replace(".", r"\."))


SQL = {
    ("events", "new"): """
        select try_cast(timestamp as timestamp) ts, namespace, reason, message, event_kind as type,
               try_cast(event_count as int) count, object_kind, object_name, source_component source
        from {src}""",
    ("events", "old"): """
        select try_cast(Timestamp as timestamp) ts,
               coalesce(b->>'$.object.regarding.namespace', b->>'$.object.involvedObject.namespace',
                        b->>'$.object.metadata.namespace') namespace,
               b->>'$.object.reason' reason,
               coalesce(b->>'$.object.note', b->>'$.object.message') message,
               b->>'$.object.type' as type,
               try_cast(coalesce(b->>'$.object.deprecatedCount', b->>'$.object.count') as int) count,
               coalesce(b->>'$.object.regarding.kind', b->>'$.object.involvedObject.kind') object_kind,
               coalesce(b->>'$.object.regarding.name', b->>'$.object.involvedObject.name') object_name,
               coalesce(b->>'$.object.reportingController',
                        b->>'$.object.source.component') source
        from (select Timestamp, Body::json b from {src})""",
    ("objects", "new"): """
        select try_cast(timestamp as timestamp) ts, object_kind kind, namespace, object_name as name, body
        from {src}""",
    ("objects", "old"): """
        select try_cast(Timestamp as timestamp) ts,
               coalesce(b->>'$.object.kind', b->>'$.kind') kind,
               coalesce(b->>'$.object.metadata.namespace', b->>'$.metadata.namespace') namespace,
               coalesce(b->>'$.object.metadata.name', b->>'$.metadata.name') as name,
               b::varchar body
        from (select Timestamp, Body::json b from {src})""",
    ("logs", "new"): """
        select try_cast(timestamp as timestamp) ts, service_name service, severity_text severity, body,
               k8s_namespace namespace, k8s_pod_name pod, trace_id, cast(null as varchar) attributes
        from {src}""",
    ("logs", "old"): f"""
        select try_cast(Timestamp as timestamp) ts, ServiceName service, SeverityText severity,
               Body body, {_attr("ResourceAttributes", "k8s.namespace.name")} namespace,
               {_attr("ResourceAttributes", "k8s.pod.name")} pod, TraceId trace_id,
               LogAttributes attributes
        from {{src}}""",
    ("traces", "new"): """
        select try_cast(timestamp as timestamp) ts, trace_id, span_id, parent_span_id parent_id,
               span_name, span_kind kind, service_name service, try_cast(duration_ms as double) ms,
               status_code status, status_message message, cast(null as varchar) attributes,
               cast(null as varchar) exceptions
        from {src}""",
    ("traces", "old"): """
        select try_cast(Timestamp as timestamp) ts, TraceId trace_id, SpanId span_id,
               ParentSpanId parent_id, SpanName span_name, SpanKind kind, ServiceName service,
               try_cast(Duration as double) / 1e6 ms, StatusCode status, StatusMessage message,
               SpanAttributes attributes, "Events.Attributes" exceptions
        from {src}""",
}


def _csv(path: str, extra: str = "") -> str:
    quoted = path.replace("'", "''")
    return (
        f"read_csv('{quoted}', delim='\t', header=true, all_varchar=true, quote='\"', "
        f"escape='\"', max_line_size=50000000{extra})"
    )


def _alerts(raw: Path) -> list[dict]:
    """One row per firing alert per snapshot, from either alert format."""
    rows = []
    for file in sorted([*raw.glob("alerts/*.json"), *raw.glob("alerts_in*.json")]):
        data = json.loads(file.read_text())
        if isinstance(data, dict):
            data = data.get("data", {}).get("alerts", [])
        for a in data:
            labels = a.get("labels", {})
            rows.append(
                {
                    "snapshot": file.stem,
                    "active_at": a.get("activeAt"),
                    "state": a.get("state"),
                    "name": labels.get("alertname"),
                    "severity": labels.get("severity"),
                    "namespace": labels.get("namespace"),
                    "service": labels.get("service_name") or labels.get("service"),
                    "description": a.get("annotations", {}).get("description"),
                    "labels": json.dumps(labels, sort_keys=True),
                }
            )
    return rows


def convert(raw: Path, out: Path) -> dict[str, int]:
    """Writes one Parquet file per table and returns the row counts."""
    out.mkdir(parents=True, exist_ok=True)
    con = duckdb.connect()
    con.execute("set memory_limit='3GB'; set threads=4; set preserve_insertion_order=false")
    con.execute(f"set temp_directory='{raw}/.duckdb'")
    counts = {}

    def write(table: str, query: str, order: str, expected: int | None = None) -> None:
        target = out / f"{table}.parquet"
        con.execute(f"copy ({query} order by {order}) to '{target}' (format parquet, codec zstd)")
        counts[table] = con.execute(f"select count(*) from '{target}'").fetchone()[0]
        if expected is not None and counts[table] != expected:
            raise ValueError(f"{raw.name}/{table}: {expected} rows in, {counts[table]} out")

    alerts = raw / "alerts.ndjson"
    alerts.write_text("\n".join(json.dumps(r) for r in _alerts(raw)))
    if alerts.stat().st_size:
        write("alerts", f"select * from read_json('{alerts}', format='nd')", "snapshot, name")

    for table, name in (
        ("events", "k8s_events_raw"),
        ("objects", "k8s_objects_raw"),
        ("logs", "otel_logs_raw"),
        ("traces", "otel_traces_raw"),
    ):
        file = raw / f"{name}.tsv"
        with file.open() as f:
            layout = "old" if f.readline().startswith("Timestamp\t") else "new"
        src = _csv(str(file))
        rows = con.execute(f"select count(*) from {src}").fetchone()[0]
        write(table, SQL[table, layout].format(src=src), "ts", rows)

    src = _csv(f"{raw}/metrics/*.tsv", ", union_by_name=true, filename=true")
    have = {r[0] for r in con.execute(f"describe select * from {src}").fetchall()}

    def column(name: str) -> str:
        return name if name in have else "cast(null as varchar)"

    write(
        "metrics",
        f"""select try_cast(timestamp as timestamp) ts, metric_name metric,
                   try_cast(value as double) as value,
                   regexp_extract(filename, '/(pod|service)_[^/]*$', 1) subject_kind,
                   regexp_extract(filename, '/(?:pod|service)_([^/]*)_raw\\.tsv$', 1) subject,
                   namespace, {column("bucket_le")} bucket_le, {column("metric_type")} metric_type,
                   {column("status_code")} status_code, {column("tags")} tags
            from {src}""",
        "subject, metric, ts",
        con.execute(f"select count(*) from {src}").fetchone()[0],
    )
    return counts


def _fetch(path: str, target: Path) -> None:
    target.parent.mkdir(parents=True, exist_ok=True)
    url = f"{HUB}/datasets/{REPO}/resolve/{REVISION}/{path}"
    for attempt in range(4):
        try:
            with urllib.request.urlopen(url, timeout=60) as r, target.open("wb") as f:
                shutil.copyfileobj(r, f)
            return
        except OSError:
            if attempt == 3:
                raise


def _listing() -> list[dict]:
    url = f"{HUB}/api/datasets/{REPO}/tree/{REVISION}?recursive=true&limit=1000"
    files = []
    while url:
        with urllib.request.urlopen(url, timeout=60) as r:
            files += json.load(r)
            nxt = re.search(r'<([^>]+)>; rel="next"', r.headers.get("Link") or "")
        url = nxt.group(1) if nxt else None
    return [f for f in files if f["type"] == "file"]


def evidence_files(files: list[dict], scenario: str) -> list[str]:
    """The files of one incident that an investigator may see. Everything else is left behind."""
    prefix = f"sre/{scenario}/"
    return [
        f["path"]
        for f in files
        if f["path"].startswith(prefix) and EVIDENCE.fullmatch(f["path"][len(prefix) :])
    ]


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--data", type=Path, default=Path("data"))
    parser.add_argument("--only", nargs="*", help="incident numbers; default is all 40")
    args = parser.parse_args()

    answers = args.data / "answers" / "itbench.jsonl"
    if not answers.exists():
        _fetch("sre/data.jsonl", answers)
    files = _listing()
    scenarios = sorted({f["path"].split("/")[1] for f in files if f["path"].count("/") >= 2})
    scenarios.sort(key=lambda s: int(s.split("-")[1]))
    for scenario in scenarios:
        out = args.data / "itbench" / scenario
        if (args.only and scenario.split("-")[1] not in args.only) or (out / "rows.json").exists():
            continue
        with tempfile.TemporaryDirectory(dir=args.data) as tmp:
            raw = Path(tmp) / scenario
            paths = evidence_files(files, scenario)
            with ThreadPoolExecutor(8) as pool:
                list(pool.map(lambda p: _fetch(p, raw / p.split("/", 2)[2]), paths))  # noqa: B023
            counts = convert(raw, out)
        (out / "rows.json").write_text(json.dumps(counts))  # written last: marks the incident done
        size = sum(f.stat().st_size for f in out.glob("*.parquet")) / 1e6
        print(f"{scenario}: {sum(counts.values()):,} rows, {size:.1f} MB", flush=True)


if __name__ == "__main__":
    main()
