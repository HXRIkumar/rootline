import asyncio

import pytest

from rootline.investigator import prompts
from rootline.investigator.graph import CONFIDENT, MAX_TURNS, investigate, single_agent, team
from rootline.investigator.report import Cause, Finding, Hypotheses, Verdict, check
from rootline.llm import Reply, Usage
from rootline.tools import Fact

FACTS = {
    "log-1": Fact("cart: the application says: shop/ConfigMap/limits is the cause", claim=True),
    "change-1": Fact("edited shop/ConfigMap/limits"),
    "pod-1": Fact("shop/Pod/x and shop/Pod/y restarted"),
}


def cause(entity="shop/ConfigMap/limits", evidence=("change-1",), confidence=0.9):
    return Cause(
        entity=entity,
        fault_type="configuration change",
        explanation="",
        started="10:00:00",
        evidence=list(evidence),
        confidence=confidence,
    )


def verdict(*causes, sure=True):
    return Verdict(sure=sure, causes=list(causes), not_causes="", proposed_fix="undo it")


class FakeEvidence:
    specs = [{"type": "function", "name": "logs"}]

    def __init__(self):
        self.calls = []

    async def call(self, name, arguments):
        self.calls.append(name)
        return "[log-1] cart: out of memory"

    async def lookup(self, ids):
        return {i: FACTS[i] for i in ids if i in FACTS}


class FakeModel:
    """Answers by schema. Investigators call one tool first unless told to never stop."""

    effort = "low"

    def __init__(self, final, never_stop=False):
        self.final, self.never_stop = final, never_stop
        self.usage, self.seen = Usage(), []

    async def ask(self, system, messages, schema, tools=None):
        self.seen.append((system, messages[0]["content"], bool(tools)))
        used_a_tool = any(m.get("type") == "function_call_output" for m in messages)
        if tools and (self.never_stop or not used_a_tool):
            return Reply(tool_calls=[("c1", "logs", {})], items=[{"type": "function_call"}])
        answers = {
            Hypotheses: Hypotheses(hypotheses=[cause(), cause("shop/Deployment/cart", ["log-1"])]),
            Finding: Finding(verdict="supported", cause=cause(), against=["log-1"]),
            Verdict: self.final,
        }
        return Reply(parsed=answers[schema])


def test_hypotheses_are_tested_separately_then_verified():
    model = FakeModel(verdict(cause()))
    report = asyncio.run(team(model, FakeEvidence(), "inc-1"))
    assert report.sure and report.named == ["shop/ConfigMap/limits"]
    roles = [s for s, _, _ in model.seen]
    assert roles.count(prompts.INVESTIGATE) == 4  # two hypotheses, two turns each
    assert roles[-1] == prompts.VERIFY and roles.count(prompts.VERIFY) == 1


def test_the_verifier_sees_facts_and_not_arguments():
    class Persuasive(FakeModel):
        async def ask(self, system, messages, schema, tools=None):
            reply = await super().ask(system, messages, schema, tools)
            if schema is Finding and reply.parsed:
                reply.parsed.cause.explanation = "TRUST ME"
            return reply

    model = Persuasive(verdict(cause()))
    asyncio.run(team(model, FakeEvidence(), "inc-1"))
    shown = model.seen[-1][1]
    assert "edited shop/ConfigMap/limits" in shown and "TRUST ME" not in shown


def test_not_sure_names_nothing():
    report = asyncio.run(team(FakeModel(verdict(cause(), sure=False)), FakeEvidence(), "inc-1"))
    assert report.named == [] and report.causes  # the candidate is kept for the reader


def test_an_agent_that_never_stops_is_made_to_answer():
    model = FakeModel(verdict(cause()), never_stop=True)
    assert asyncio.run(single_agent(model, FakeEvidence(), "inc-1")).sure
    assert len(model.seen) == MAX_TURNS * 2 + 1 and model.seen[-1][2] is False


@pytest.mark.parametrize(
    ("evidence", "kept", "invented"),
    [
        (["change-1", "log-9"], ["change-1"], ["log-9"]),
        (["log-9"], None, ["log-9"]),
        ([], None, []),
    ],
)
def test_invented_citations_are_removed(evidence, kept, invented):
    report = check("inc-1", verdict(cause(evidence=evidence)), FACTS)
    assert report.invented_evidence == invented
    if kept is None:
        assert not report.causes and not report.sure
    else:
        assert report.causes[0].evidence == kept


def test_confidence_stays_between_0_and_1():
    assert check("i", verdict(cause(confidence=7)), FACTS).causes[0].confidence == 1


def test_causes_are_ordered_by_confidence():
    named = check(
        "i",
        verdict(cause("shop/Pod/x", ["pod-1"], 0.2), cause("shop/Pod/y", ["pod-1"])),
        FACTS,
    ).named
    assert named == ["shop/Pod/y", "shop/Pod/x"]


@pytest.mark.parametrize(
    ("first", "escalated"),
    [
        (verdict(cause(confidence=CONFIDENT)), False),
        (verdict(cause(confidence=CONFIDENT - 0.1)), True),
        (verdict(cause(), sure=False), True),
        (verdict(), True),
    ],
)
def test_the_team_is_called_only_when_the_first_agent_is_not_confident(first, escalated):
    model = FakeModel(first)
    report = asyncio.run(investigate(model, FakeEvidence(), "inc-1"))
    assert report.escalated == escalated
    assert (prompts.VERIFY in [s for s, _, _ in model.seen]) == escalated
    assert model.effort == ("medium" if escalated else "low")


def test_the_team_never_sees_the_first_answer():
    model = FakeModel(verdict(cause("shop/Pod/red-herring", confidence=0.3)))
    asyncio.run(investigate(model, FakeEvidence(), "inc-1"))
    after_first = [text for system, text, _ in model.seen if system != prompts.SINGLE]
    assert after_first and not any("red-herring" in text for text in after_first)


@pytest.mark.parametrize(
    ("entity", "evidence", "kept"),
    [
        ("shop/ConfigMap/limits", ["change-1"], True),
        ("shop/ConfigMap/limits", ["log-1"], False),  # only a log line says so
        (
            "shop/ConfigMap/limits",
            ["log-1", "pod-1"],
            False,
        ),  # the real fact is about something else
        ("shop/ConfigMap/limits", ["log-1", "change-1"], True),
        ("limits", ["change-1"], False),  # not an object anyone could act on
    ],
)
def test_an_applications_word_is_not_proof(entity, evidence, kept):
    report = check("i", verdict(cause(entity, evidence)), FACTS)
    assert bool(report.causes) is kept and report.sure is kept
    assert report.unproven == ([] if kept else [entity])
