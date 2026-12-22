import asyncio
import json
import time

import pytest
import yaml

from rootline import demo, live
from rootline.evals.score import Answer
from rootline.v1 import events_pb2, live_pb2

FAULT = {
    "name": "bad-limit",
    "what": "somebody sets a limit",
    "inject": ["set resources deployment/cart"],
    "decoy": ["set env deployment/ads"],
    "restore": ["undo cart", "undo ads"],
    "answer": yaml.safe_load(
        "groups: [{id: c, kind: Deployment, namespace: shop, name: cart, root_cause: true}]"
    ),
}


def incident(name="inc-1", at=None, closed=False, revision=1):
    made = events_pb2.Incident(id=name, closed=closed, revision=revision, signals=3)
    seconds = int(at if at is not None else time.time())
    made.opened.FromSeconds(seconds)
    made.updated.FromSeconds(seconds + 1)
    return made


def row(entity="shop/Deployment/cart", sure=True):
    cause = {
        "entity": entity,
        "fault_type": "resource limit",
        "explanation": "too little memory",
        "confidence": 0.9,
    }
    report = {
        "incident": "inc-1",
        "sure": sure,
        "causes": [cause],
        "not_causes": "",
        "proposed_fix": "undo",
    }
    return {"report": report, "seconds": 5, "usd": 0.001}


class Stub:
    """Announces the given incidents once a fault has been injected."""

    def __init__(self, *updates):
        self.updates, self.injected = updates, asyncio.Event()

    async def WatchIncidents(self, _):
        await self.injected.wait()
        for update in self.updates:
            yield live_pb2.WatchIncidentsResponse(incident=update)
        await asyncio.sleep(60)


def play(monkeypatch, tmp_path, stub, answer=None, detect=5):
    """Runs one fault against a pretend cluster, and returns the result and the kubectl calls."""
    calls = []

    def kubectl(command, _):
        calls.append(command)
        if command in FAULT["inject"]:
            stub.injected.set()

    async def investigated(*_, **__):
        if isinstance(answer, Exception):
            raise answer
        return answer or row()

    monkeypatch.setattr(demo, "kubectl", kubectl)
    monkeypatch.setattr(demo, "investigate_incident", investigated)
    monkeypatch.setattr(demo, "DETECT_WITHIN", detect)

    async def go():
        watch = demo.Watch(stub)
        background = asyncio.create_task(watch.run())
        real_sleep = asyncio.sleep
        monkeypatch.setattr(demo.asyncio, "sleep", lambda s: real_sleep(min(s, 0.01)))
        try:
            return await demo.one(FAULT, watch, tmp_path, None, None)
        finally:
            background.cancel()

    return go, calls


def test_a_right_answer_is_scored_and_saved(monkeypatch, tmp_path):
    go, calls = play(monkeypatch, tmp_path, Stub(incident(at=time.time() + 1)))
    got = asyncio.run(go())
    assert got["right"] and got["detected"] and calls[-2:] == FAULT["restore"]
    assert json.loads((tmp_path / "bad-limit.json").read_text())["right"]


def test_blaming_the_decoy_is_wrong(monkeypatch, tmp_path):
    stub = Stub(incident(at=time.time() + 1))
    go, _ = play(monkeypatch, tmp_path, stub, row("shop/Deployment/ads"))
    assert not asyncio.run(go())["right"]


def test_not_sure_is_not_right(monkeypatch, tmp_path):
    stub = Stub(incident(at=time.time() + 1))
    go, _ = play(monkeypatch, tmp_path, stub, row(sure=False))
    assert not asyncio.run(go())["right"]


def test_a_missed_fault_counts_as_wrong(monkeypatch, tmp_path):
    go, calls = play(monkeypatch, tmp_path, Stub(), detect=0.1)
    got = asyncio.run(go())
    assert not got["detected"] and not got["right"] and calls[-2:] == FAULT["restore"]


def test_the_shop_is_repaired_even_if_the_investigation_crashes(monkeypatch, tmp_path):
    stub = Stub(incident(at=time.time() + 1))
    go, calls = play(monkeypatch, tmp_path, stub, RuntimeError("boom"))
    with pytest.raises(RuntimeError):
        asyncio.run(go())
    assert calls[-2:] == FAULT["restore"]


def test_an_old_or_closed_incident_is_not_mistaken_for_the_new_one():
    watch = demo.Watch(None)
    watch.incidents = {
        "old": incident("old", at=1000),
        "closed": incident("closed", at=3000, closed=True),
        "new": incident("new", at=2000),
    }
    assert demo.opened_after(watch, 1500).id == "new"
    assert demo.opened_after(watch, 2500) is None


def test_every_live_fault_is_complete_and_undone():
    with open("faults/live.yaml") as f:
        faults = yaml.safe_load(f)
    assert len({f["name"] for f in faults}) == len(faults) >= 3
    for fault in faults:
        assert Answer.from_yaml(yaml.safe_dump(fault["answer"])).causes
        lasting = [c for c in fault["inject"] if not c.startswith("rollout restart")]
        assert len(fault["restore"]) == len(lasting) + len(fault["decoy"])


def test_evidence_gets_time_to_arrive():
    assert live.due(since=100, now=130) == live.SETTLE - 30
    assert live.due(since=100, now=9999) == 0
