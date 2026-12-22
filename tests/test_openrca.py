import csv

import duckdb

from rootline.data import openrca


def test_conversion_keeps_every_row_and_value(tmp_path):
    raw = tmp_path / "trace_span.csv"
    raw.write_text('timestamp,id,message\n1614787199,007,"a, ""quoted""\nline"\n1614787200,8,\n')
    target = tmp_path / "out" / "trace_span.parquet"
    assert openrca.convert(raw, target) == 2
    rows = duckdb.sql(f"select * from '{target}' order by timestamp").fetchall()
    assert rows[0] == ("1614787199", "007", 'a, "quoted"\nline')  # 007 must not become 7
    assert [p.name for p in target.parent.iterdir()] == ["trace_span.parquet"]


def test_questions_are_separated_from_answers(tmp_path):
    query, record = tmp_path / "query.csv", tmp_path / "record.csv"
    secret = "The only predicted root cause component is Tomcat01"
    query.write_text(f'task_index,instruction,scoring_points\ntask_1,"What failed?","{secret}"\n')
    record.write_text("level,component,timestamp,datetime,reason\npod,Tomcat01,1,2021,high CPU\n")
    assert openrca.separate(query, record, "Bank", tmp_path / "data") == 1
    shown = tmp_path / "data" / "openrca"
    assert all("Tomcat01" not in p.read_text() for p in shown.rglob("*") if p.is_file())
    with (shown / "Bank" / "questions.csv").open() as f:
        assert next(csv.DictReader(f)) == {"row": "0", "task": "task_1", "question": "What failed?"}
    assert secret in (tmp_path / "data" / "answers" / "openrca" / "Bank" / "query.csv").read_text()


def test_only_telemetry_files_are_converted():
    match = openrca.TELEMETRY.fullmatch
    found = match("Market/cloudbed-1/telemetry/2022_03_20/log/log_proxy.csv")
    assert found and (found["system"], found["day"]) == ("Market/cloudbed-1", "2022_03_20")
    assert not match("Bank/record.csv") and not match("Bank/telemetry/2021_03_04/.DS_Store")
