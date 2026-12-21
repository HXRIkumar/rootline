"""Scores named causes against the ITBench-AA answers.

The published leaderboard uses a language model to match names. This matcher is plain code, so scores
are repeatable and free, but not directly comparable with the leaderboard.
"""

import json
import re
from dataclasses import dataclass
from pathlib import Path

import yaml

# Fixed on 22 Dec 2026 by random.Random(20261222), before any investigator existed.
DEV = (4, 6, 11, 14, 15, 23, 26, 31, 35, 37, 40, 83)

# A pod, its ReplicaSet and its Deployment are the same workload for the question "what broke?"
WORKLOADS = {"pod", "deployment", "replicaset", "statefulset", "daemonset"}


@dataclass(frozen=True)
class Entity:
    kind: str
    name: str
    namespace: str = ""

    @classmethod
    def parse(cls, text: str) -> "Entity":
        """Reads "namespace/Kind/name" or "Kind/name"."""
        parts = [p.strip() for p in text.strip().split("/")]
        if len(parts) < 2 or not parts[-1]:
            raise ValueError(f"not an entity: {text!r}")
        return cls(parts[-2], parts[-1], parts[0] if len(parts) > 2 else "")


@dataclass(frozen=True)
class Answer:
    """Groups of names that mean the same thing, and which of them are true causes."""

    groups: tuple[tuple[dict, ...], ...]
    causes: frozenset[int]

    @classmethod
    def from_yaml(cls, text: str) -> "Answer":
        doc = yaml.safe_load(text)
        spec = doc.get("spec", doc)
        merged = {g["id"]: {g["id"]} for g in spec["groups"]}
        for alias in spec.get("aliases") or []:
            joined = set().union(*(merged.get(a, {a}) for a in alias))
            for member in joined:
                merged[member] = joined
        by_id = {g["id"]: g for g in spec["groups"]}
        groups, causes, seen = [], set(), set()
        for gid in by_id:
            if gid in seen:
                continue
            members = [by_id[m] for m in sorted(merged[gid]) if m in by_id]
            seen |= merged[gid]
            if any(m.get("root_cause") for m in members):
                causes.add(len(groups))
            groups.append(tuple(members))
        return cls(tuple(groups), frozenset(causes))

    def match(self, entity: Entity) -> int | None:
        """The group this name belongs to. A true cause wins if a name fits several groups."""
        hits = [i for i, g in enumerate(self.groups) if any(_same(m, entity) for m in g)]
        return min(hits, key=lambda i: i not in self.causes, default=None)

    def mentions(self, fact: str) -> bool:
        """Whether a fact is about the cause or anything the answer says it affected."""
        words = set(re.split(r"[\s/:=,;\"'()\[\]{}<>]+", fact)) - {""}
        return any(_names(m, w) for g in self.groups for m in g for w in words)


def _names(member: dict, name: str) -> bool:
    if member.get("name") == name:
        return True
    # Answers describe pods as "checkout-.*"; a Deployment called "checkout" is the same workload.
    names = [name] + ([f"{name}-x"] if member["kind"].lower() in WORKLOADS else [])
    return any(re.match(f, n) for f in member.get("filter") or [] for n in names)


def _same(member: dict, entity: Entity) -> bool:
    kind, wanted = entity.kind.lower(), member["kind"].lower()
    if kind != wanted and not {kind, wanted} <= WORKLOADS:
        return False
    namespace = member.get("namespace")
    if kind != "namespace" and namespace and entity.namespace and namespace != entity.namespace:
        return False
    return _names(member, entity.name)


@dataclass(frozen=True)
class Score:
    top1: bool  # the first cause named is a true cause
    top3: bool
    precision_at_full_recall: float  # 0 unless every true cause is named


def score(answer: Answer, named: list[str]) -> Score:
    """Scores causes listed from most to least likely. An empty list means "not sure"."""
    matched = []
    for text in named:
        try:
            matched.append(answer.match(Entity.parse(text)))
        except ValueError:
            matched.append(None)
    right = [m in answer.causes for m in matched]
    found = {m for m in matched if m in answer.causes}
    wrong = {t for t, ok in zip(named, right, strict=True) if not ok}
    full = bool(answer.causes) and found == answer.causes
    return Score(
        top1=bool(right[:1]) and right[0],
        top3=any(right[:3]),
        precision_at_full_recall=len(found) / (len(found) + len(wrong)) if full else 0.0,
    )


def load_answers(path: Path, incidents: tuple[int, ...]) -> dict[int, Answer]:
    """Loads answers for the listed incidents only, so test answers are never even parsed."""
    wanted = {f"Scenario-{i}": i for i in incidents}
    answers = {}
    with path.open() as lines:
        for line in lines:
            row = json.loads(line)
            if row["scenario_id"] in wanted:
                answers[wanted[row["scenario_id"]]] = Answer.from_yaml(row["ground_truth_yaml"])
    return answers
