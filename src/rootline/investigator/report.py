"""What an investigation produces, and the checks no model can skip."""

from typing import Literal

from pydantic import BaseModel, Field

from rootline.tools import Fact

FaultType = Literal[
    "configuration change",
    "bad rollout",
    "resource limit",
    "network",
    "crash",
    "dependency failure",
    "scheduling or quota",
    "load",
    "other",
]


class Cause(BaseModel):
    entity: str = Field(description='The object at fault, as "namespace/Kind/name"')
    fault_type: FaultType
    explanation: str = Field(description="How this object caused the symptoms, in two sentences")
    started: str = Field(description="When it began, HH:MM:SS, or empty if unknown")
    evidence: list[str] = Field(description="IDs of the facts that support this, such as E482913")
    confidence: float = Field(description="Chance that this is the true cause, 0 to 1")


class Hypotheses(BaseModel):
    hypotheses: list[Cause] = Field(
        description="Two to four different explanations, likeliest first"
    )


class Finding(BaseModel):
    verdict: Literal["supported", "refuted", "unclear"]
    cause: Cause = Field(description="The cause as you now understand it; correct it if needed")
    against: list[str] = Field(description="IDs of facts that speak against it")


class Verdict(BaseModel):
    sure: bool = Field(description="False if the evidence doesn't settle on a cause")
    causes: list[Cause] = Field(description="Independent causes only, likeliest first")
    not_causes: str = Field(description="Why the strongest rejected candidate is only a symptom")
    proposed_fix: str = Field(
        description="The smallest change that would fix it. A person must approve it"
    )


class Report(BaseModel):
    incident: str
    sure: bool
    causes: list[Cause]
    not_causes: str
    proposed_fix: str
    escalated: bool = False  # the first agent wasn't confident, so the whole team looked at it
    invented_evidence: list[str] = []  # citations the tool server never issued, removed below
    unproven: list[
        str
    ] = []  # causes that only an application's own words pointed to, removed below

    @property
    def named(self) -> list[str]:
        """Causes to act on. Nothing is named when the investigator isn't sure."""
        return [c.entity for c in self.causes] if self.sure else []


def proven(cause: Cause, evidence: list[str], facts: dict[str, Fact]) -> bool:
    """Whether the cluster itself says something about this object.

    A log line can claim anything, including a rollout that never happened. So at least one cited fact
    must name the object and come from the cluster's own records.
    """
    name = cause.entity.rsplit("/", 1)[-1]
    return any(name in facts[e].text and not facts[e].claim for e in evidence)


def check(incident: str, verdict: Verdict, facts: dict[str, Fact]) -> Report:
    """Builds the report. Invented citations are dropped, and so is a cause that isn't proven."""
    invented, unproven, causes = [], [], []
    for cause in verdict.causes:
        invented += [e for e in cause.evidence if e not in facts]
        real = list(dict.fromkeys(e for e in cause.evidence if e in facts))
        if "/" not in cause.entity or not proven(cause, real, facts):
            unproven.append(cause.entity)
        else:
            confidence = min(max(cause.confidence, 0.0), 1.0)
            causes.append(cause.model_copy(update={"evidence": real, "confidence": confidence}))
    causes.sort(key=lambda c: -c.confidence)  # the model's order and its confidence can disagree
    return Report(
        incident=incident,
        sure=verdict.sure and bool(causes),
        causes=causes,
        not_causes=verdict.not_causes,
        proposed_fix=verdict.proposed_fix,
        invented_evidence=invented,
        unproven=unproven,
    )
