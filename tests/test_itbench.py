import json

import duckdb
import pytest

from rootline.data import itbench

GT = "sre/Scenario-12/ground_truth.yaml"
LISTING = [
    {"path": p}
    for p in (
        GT,
        "sre/Scenario-12/assertion.json",
        "sre/Scenario-12/status.json",
        "sre/Scenario-12/k8s_events_raw.tsv",
        "sre/Scenario-12/alerts/alerts_at_1.json",
        "sre/Scenario-12/alerts/ground_truth.yaml",
        "sre/Scenario-12/metrics/pod_a_raw.tsv",
        "sre/Scenario-1/k8s_events_raw.tsv",
        "sre/data.jsonl",
    )
]
NEW = {
    "k8s_events_raw": "timestamp\tnamespace\tevent_type\treason\tmessage\tevent_time\tevent_count\t"
    "event_kind\tobject_kind\tobject_name\tobject_namespace\tsource_component\n"
    "2026-03-12 21:30:39.2\tshop\tADDED\tKilling\tstopped\t\t3\tNormal\tPod\tcart-1\tshop\tkubelet\n",
    "k8s_objects_raw": "timestamp\tbody\tnamespace\tresource_type\tobject_kind\tobject_name\tapi_version\n"
    '2026-03-12 21:34:25.2\t"{""kind"":""Pod""}"\tshop\tpods\tPod\tcart-1\tv1\n',
    "otel_logs_raw": "timestamp\ttrace_id\tspan_id\ttrace_flags\tseverity_text\tseverity_number\t"
    "service_name\tbody\tk8s_namespace\tk8s_pod_name\turl_path\n"
    "2026-03-12 21:34:37.3\tt1\ts1\t0\tERROR\t17\tcart\tno route\tshop\tcart-1\t\n",
    "otel_traces_raw": "timestamp\ttrace_id\tspan_id\tparent_span_id\ttrace_state\tspan_name\tspan_kind\t"
    "service_name\tscope_name\tscope_version\tduration\tstatus_code\tstatus_message\tduration_ms\n"
    "2026-03-12 21:34:32.3\tt1\ts1\t\t\tGET\tClient\tweb\tx\t1\t14000000\tError\tboom\t14.0\n",
}
OTEL = "Timestamp\tResourceAttributes\tServiceName\tSeverityText\tTraceId\tLogAttributes\tBody\n"
EVENT = {
    "object": {
        "kind": "Event",
        "type": "Warning",
        "reason": "BackOff",
        "note": "restarting",
        "deprecatedCount": 4,
        "regarding": {"kind": "Pod", "name": "cart-1", "namespace": "shop"},
    }
}


def _body(value: dict) -> str:
    return '"' + json.dumps(value).replace('"', '""') + '"'


OLD = {
    "k8s_events_raw": OTEL + f"2025-12-15 17:24:39.2\t{{}}\t\t\t\t{{}}\t{_body(EVENT)}\n",
    "k8s_objects_raw": OTEL
    + "2025-12-15 17:24:39.2\t{}\t\t\t\t{}\t"
    + _body({"kind": "Pod", "metadata": {"name": "cart-1", "namespace": "shop"}})
    + "\n",
    "otel_logs_raw": OTEL
    + "2025-12-15 17:24:39.2\t{'k8s.namespace.name': 'shop', 'k8s.pod.name': 'cart-1'}\tcart\tERROR\tt1"
    + "\t{}\tno route\n",
    "otel_traces_raw": "Timestamp\tTraceId\tSpanId\tParentSpanId\tSpanName\tSpanKind\tServiceName\t"
    "SpanAttributes\tDuration\tStatusCode\tStatusMessage\tEvents.Attributes\n"
    "2025-12-15 17:24:39.2\tt1\ts1\t\tGET\tClient\tweb\t{}\t14000000\tError\tboom\t[]\n",
}


def _incident(path, tables):
    (path / "metrics").mkdir(parents=True)
    (path / "alerts").mkdir()
    for name, text in tables.items():
        (path / f"{name}.tsv").write_text(text)
    (path / "metrics" / "pod_cart-1_raw.tsv").write_text(
        "metric_name\ttimestamp\tvalue\tpod_name\tnamespace\nmem\t2026-03-12 21:34:00\t5.0\tcart-1\tshop\n"
    )
    (path / "metrics" / "service_cart_raw.tsv").write_text(
        "metric_name\ttimestamp\tvalue\tservice_name\tnamespace\tbucket_le\tmetric_type\tstatus_code\n"
        "calls\t2026-03-12 21:34:00\t7.0\tcart\tshop\t\trate\tError\n"
    )
    alert = {"labels": {"alertname": "HighErrors", "service_name": "cart"}, "state": "firing"}
    (path / "alerts" / "alerts_at_1.json").write_text(json.dumps([alert]))
    (path / "alerts" / "alerts_at_2.json").write_text(json.dumps({"data": {"alerts": [alert]}}))
    return path


def test_answers_are_never_downloaded_with_the_evidence():
    assert itbench.evidence_files(LISTING, "Scenario-12") == [
        "sre/Scenario-12/k8s_events_raw.tsv",
        "sre/Scenario-12/alerts/alerts_at_1.json",
        "sre/Scenario-12/metrics/pod_a_raw.tsv",
    ]


@pytest.mark.parametrize("tables", [NEW, OLD], ids=["new", "old"])
def test_both_formats_become_the_same_tables(tmp_path, tables):
    out = tmp_path / "out"
    counts = itbench.convert(_incident(tmp_path / "raw", tables), out)
    assert counts == {"alerts": 2, "events": 1, "objects": 1, "logs": 1, "traces": 1, "metrics": 2}

    def rows(table, columns):
        return duckdb.sql(f"select {columns} from '{out}/{table}.parquet' order by all").fetchall()

    assert rows("events", "namespace, reason, count::int > 2, object_kind, object_name")[0][2:] == (
        True,
        "Pod",
        "cart-1",
    )
    assert rows("objects", "kind, namespace, name") == [("Pod", "shop", "cart-1")]
    assert rows("logs", "service, severity, body, namespace, pod") == [
        ("cart", "ERROR", "no route", "shop", "cart-1")
    ]
    assert rows("traces", "service, ms, status, message") == [("web", 14.0, "Error", "boom")]
    assert rows("metrics", "subject_kind, subject, metric, value") == [
        ("pod", "cart-1", "mem", 5.0),
        ("service", "cart", "calls", 7.0),
    ]


def test_only_evidence_reaches_the_converted_folder(tmp_path):
    raw = _incident(tmp_path / "raw", NEW)
    (raw / "ground_truth.yaml").write_text("secret answer")
    itbench.convert(raw, tmp_path / "out")
    assert {p.name for p in (tmp_path / "out").iterdir()} == {
        f"{t}.parquet" for t in itbench.TABLES
    }
    assert all(b"secret answer" not in p.read_bytes() for p in (tmp_path / "out").iterdir())
