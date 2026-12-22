import pytest
from openai import RateLimitError

from rootline.evals import run
from rootline.evals.score import DEV, Answer
from rootline.investigator.report import Report, Verdict, check
from rootline.llm import Usage
from rootline.tools import Fact
from tests.test_investigator import cause

ANSWER = Answer.from_yaml("""
groups:
  - {id: a, kind: ConfigMap, namespace: shop, name: limits, root_cause: true}
  - {id: b, kind: Service, namespace: shop, name: cart}
""")


def row(incident=4, sure=True, entity="shop/ConfigMap/limits", **extra):
    facts = {"change-1": Fact("edited shop/ConfigMap/limits"), "log-1": Fact("kubelet is fine")}
    verdict = Verdict(
        sure=sure,
        causes=[cause(entity, ["change-1", "log-1", "log-9"])],
        not_causes="",
        proposed_fix="",
    )
    report: Report = check("x", verdict, facts)
    return {
        "system": "rootline",
        "incident": incident,
        "run": 0,
        "usd": 0.01,
        "seconds": 5,
        "report": report.model_dump(),
        "facts": {k: f.text for k, f in facts.items()},
    } | extra


def test_grading_counts_real_and_relevant_evidence():
    got = run.grade(row(), ANSWER)
    assert (got["right"], got["cited"], got["real"], got["relevant"]) == (True, 3, 2, 1)


def test_a_right_guess_marked_not_sure_is_not_credited():
    got = run.grade(row(sure=False), ANSWER)
    assert not got["right"] and got["candidate_right"]


def test_a_crashed_run_scores_zero_and_is_counted():
    crashed = {"incident": 4, "run": 1, "usd": 0.0, "seconds": 1, "error": "boom"}
    got = run.summarise([row(), crashed], {4: ANSWER})
    assert (got["runs"], got["errors"], got["right"], got["always_right"]) == (2, 1, 0.5, 0)


def test_the_interval_covers_the_mean():
    low, high = run.interval([1, 1, 0, 0, 1, 0])
    assert 0 <= low < 0.5 < high <= 1


@pytest.mark.anyio
async def test_a_provider_limit_is_retried_later_and_not_graded(monkeypatch):
    def limited(*args, **kwargs):
        raise ExceptionGroup("tools", [RateLimitError.__new__(RateLimitError)])

    monkeypatch.setattr(run, "connect", limited)
    monkeypatch.setattr(run, "Luna", lambda *a, **k: type("M", (), {"usage": Usage()})())
    got = await run.run_once("rootline", 4, 0, None, "low")
    assert "retry" in got and "error" not in got


def test_only_development_incidents_can_be_run(monkeypatch, capsys):
    outside = next(i for i in range(1, 106) if i not in DEV)
    monkeypatch.setattr("sys.argv", ["run", "--name", "x", "--incidents", str(outside)])
    with pytest.raises(SystemExit):
        run.main()
    assert "invalid choice" in capsys.readouterr().err
