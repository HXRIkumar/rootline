"""The investigation as a LangGraph graph.

survey -> propose -> investigate (one per hypothesis, in parallel) -> verify -> report
"""

import asyncio
import operator
from typing import Annotated, TypedDict

from langgraph.graph import END, START, StateGraph
from langgraph.types import Send

from rootline.investigator import prompts
from rootline.investigator.report import Cause, Finding, Hypotheses, Report, Verdict, check
from rootline.llm import Model
from rootline.tools import Evidence

MAX_HYPOTHESES = 4
MAX_TURNS = 6

# The same first look for every incident, so no model call is spent on obvious questions.
SURVEY = [
    ("timeline", {}),
    ("alerts", {}),
    ("changes", {}),
    ("events", {"warnings_only": True}),
    ("objects", {"kind": "Pod"}),
    ("traces", {"errors_only": True}),
    ("logs", {"errors_only": True}),
    ("service_map", {}),
]


class State(TypedDict, total=False):
    incident: str
    survey: str
    hypotheses: list[Cause]
    findings: Annotated[list[Finding], operator.add]
    report: Report


class Task(TypedDict):
    survey: str
    hypothesis: Cause


def user(text: str) -> dict:
    return {"role": "user", "content": text}


async def survey(tools: Evidence) -> str:
    answers = await asyncio.gather(*(tools.call(name, args) for name, args in SURVEY))
    return "\n\n".join(f"## {n} {a or ''}\n{t}" for (n, a), t in zip(SURVEY, answers, strict=True))


async def use_tools(model: Model, tools: Evidence, system: str, ask: str, schema: type, turns: int):
    """Lets the model call tools for a few turns, then requires an answer."""
    messages = [user(ask)]
    for turn in range(turns + 1):
        last = turn == turns
        if last:
            messages.append(user("No more tool calls. Answer now with what you have."))
        reply = await model.ask(system, messages, schema, None if last else tools.specs)
        if not reply.tool_calls:
            return reply.parsed
        messages += reply.items
        results = await asyncio.gather(*(tools.call(n, a) for _, n, a in reply.tool_calls))
        messages += [
            {"type": "function_call_output", "call_id": call, "output": text}
            for (call, _, _), text in zip(reply.tool_calls, results, strict=True)
        ]
    raise AssertionError("unreachable: the last turn offers no tools")


def build(model: Model, tools: Evidence):
    async def survey_node(state: State) -> State:
        return {"survey": await survey(tools)}

    async def propose(state: State) -> State:
        reply = await model.ask(prompts.PROPOSE, [user(state["survey"])], Hypotheses)
        return {"hypotheses": reply.parsed.hypotheses[:MAX_HYPOTHESES]}

    def fan_out(state: State) -> list[Send]:
        return [
            Send("investigate", {"survey": state["survey"], "hypothesis": h})
            for h in state["hypotheses"]
        ] or [Send("verify", state)]

    async def investigate(task: Task) -> State:
        ask = f"{task['survey']}\n\n## Explanation to test\n{task['hypothesis'].model_dump_json()}"
        finding = await use_tools(model, tools, prompts.INVESTIGATE, ask, Finding, MAX_TURNS)
        return {"findings": [finding]}

    async def verify(state: State) -> State:
        findings = state.get("findings", [])
        ids = {e for f in findings for e in [*f.cause.evidence, *f.against]}
        facts = await tools.lookup(sorted(ids))
        cases = []
        for i, f in enumerate(findings, 1):
            shown = [f"[{e}] {facts[e].text}" for e in f.cause.evidence if e in facts]
            against = [f"[{e}] {facts[e].text}" for e in f.against if e in facts]
            cases.append(
                f"## Candidate {i}: {f.cause.entity} ({f.cause.fault_type})\n"
                f"Investigator's verdict: {f.verdict}\nCited for:\n"
                + "\n".join(shown or ["(nothing real)"])
                + "\nCited against:\n"
                + "\n".join(against or ["(nothing)"])
            )
        ask = f"{state['survey']}\n\n# Candidates\n\n" + "\n\n".join(cases)
        reply = await model.ask(prompts.VERIFY, [user(ask)], Verdict)
        cited = {e for c in reply.parsed.causes for e in c.evidence}
        return {"report": check(state["incident"], reply.parsed, await tools.lookup(sorted(cited)))}

    graph = StateGraph(State)
    graph.add_node("survey", survey_node)
    graph.add_node("propose", propose)
    graph.add_node("investigate", investigate)
    graph.add_node("verify", verify)
    graph.add_edge(START, "survey")
    graph.add_edge("survey", "propose")
    graph.add_conditional_edges("propose", fan_out, ["investigate", "verify"])
    graph.add_edge("investigate", "verify")
    graph.add_edge("verify", END)
    return graph.compile()


async def team(model: Model, tools: Evidence, incident: str) -> Report:
    """Parallel hypotheses and an independent verifier."""
    return (await build(model, tools).ainvoke({"incident": incident}))["report"]


# Below this, a single agent's answer is worth a second look. Fixed before it was measured.
CONFIDENT = 0.85


async def investigate(model: Model, tools: Evidence, incident: str) -> Report:
    """Rootline: one agent first, and the whole team only when that agent isn't confident.

    Most incidents are clear once the evidence is in order, so most of them cost one agent. The team
    starts from nothing and never sees the first answer, so it can't be led by it.
    """
    first = await single_agent(model, tools, incident)
    if first.sure and first.causes[0].confidence >= CONFIDENT:
        return first
    model.effort = "medium"  # the first agent thought as hard as "low" allows, and it wasn't enough
    second = await team(model, tools, incident)
    return second.model_copy(update={"escalated": True})


async def single_agent(model: Model, tools: Evidence, incident: str) -> Report:
    """The comparison: one agent with the same tools, the same first look and the same total turns."""
    turns = MAX_TURNS * 2
    verdict = await use_tools(model, tools, prompts.SINGLE, await survey(tools), Verdict, turns)
    cited = {e for c in verdict.causes for e in c.evidence}
    return check(incident, verdict, await tools.lookup(sorted(cited)))
