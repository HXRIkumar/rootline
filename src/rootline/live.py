"""Investigates incidents in a running cluster as they happen.

    python -m rootline.live --out results/live

Needs scripts/connect.sh in another terminal.
"""

import argparse
import asyncio
import json
import time
from collections.abc import Callable
from datetime import UTC, datetime
from pathlib import Path

import grpc

from rootline.investigator.graph import investigate
from rootline.llm import Ledger, Luna
from rootline.tools import connect
from rootline.v1 import events_pb2, live_pb2, live_pb2_grpc

# Wait this long after an incident opens. The first signal is often a symptom, and logs, traces and
# metrics take a little time to arrive.
SETTLE = 90


def due(since: float, now: float) -> float:
    """Seconds until something that began at `since` should be investigated."""
    return max(0.0, since + SETTLE - now)


def describe(report: dict, fix: dict | None = None) -> str:
    if not report["sure"]:
        return f"{report['incident']}: not sure. {report['not_causes']}"
    cause = report["causes"][0]
    text = (
        f"{report['incident']}: {cause['entity']} ({cause['fault_type']}, {cause['confidence']:.0%})\n"
        f"  {cause['explanation']}\n  Suggestion: {report['proposed_fix']}"
    )
    if fix and "name" in fix:
        changes = "".join(f"\n    {change}" for change in fix["changes"])
        text += f"\n  To review and approve: go run ./cmd/approve {fix['name']}{changes}"
    elif fix:
        text += f"\n  No automatic fix: {fix['none']}"
    return text


async def propose(
    stub: live_pb2_grpc.LiveServiceStub, incident: events_pb2.Incident, cause: str, why: str
) -> dict:
    """Asks for a fix. The cluster's own history says how to undo the cause; no model writes it."""
    request = live_pb2.ProposeFixRequest(incident=incident, cause=cause, why=why)
    try:
        reply = await stub.ProposeFix(request, timeout=60)
    except grpc.aio.AioRpcError as e:  # the diagnosis is still worth reading
        return {"none": f"it could not be proposed: {e.details()}"}
    if reply.no_fix:
        return {"none": reply.no_fix}
    return {"name": reply.name, "changes": list(reply.changes)}


async def investigate_incident(
    stub: live_pb2_grpc.LiveServiceStub,
    latest: Callable[[], events_pb2.Incident],
    ledger: Ledger,
    settle_from: float,
    mcp: str = "http://127.0.0.1:7171",
    address: str = "127.0.0.1:7170",
) -> dict:
    """Waits for the evidence to arrive, freezes it, and investigates the copy."""
    await asyncio.sleep(due(settle_from, time.time()))
    incident = latest()  # with every signal received by now
    started = time.perf_counter()
    frozen = await stub.Freeze(live_pb2.FreezeRequest(incident=incident), timeout=180)
    froze = time.perf_counter() - started
    model = Luna(ledger, label=f"live/{incident.id}")
    async with connect(frozen.incident, mcp, address) as tools:
        report = await investigate(model, tools, frozen.incident)
        cited = sorted({e for c in report.causes for e in c.evidence})
        facts = {k: f.text for k, f in (await tools.lookup(cited)).items()}
    seconds = round(time.perf_counter() - started, 1)
    fix = None
    if report.named:
        # The latest version again: the change that caused this may have been recorded meanwhile.
        fix = await propose(stub, latest(), report.named[0], report.causes[0].explanation)
    return {
        "incident": incident.id,
        "investigated_at": datetime.now(UTC).isoformat(timespec="seconds"),
        "signals": incident.signals,
        "freeze_seconds": round(froze, 1),
        "seconds": seconds,
        "waited": round(model.usage.waited, 1),
        "usd": round(model.usage.usd, 6),
        "report": report.model_dump(),
        "facts": facts,
        "fix": fix,
    }


async def follow(address: str, out: Path, ledger: Ledger) -> None:
    """Investigates every incident once, as it opens."""
    async with grpc.aio.insecure_channel(address) as channel, asyncio.TaskGroup() as tasks:
        stub = live_pb2_grpc.LiveServiceStub(channel)
        latest: dict[str, events_pb2.Incident] = {}

        async def handle(name: str) -> None:
            opened = latest[name].opened.ToMilliseconds() / 1000
            row = await investigate_incident(stub, lambda: latest[name], ledger, opened)
            out.mkdir(parents=True, exist_ok=True)
            (out / f"{name}.json").write_text(json.dumps(row, indent=1) + "\n")
            print(
                f"{describe(row['report'], row['fix'])}\n  {row['seconds']} s, ${row['usd']:.4f}",
                flush=True,
            )

        async for update in stub.WatchIncidents(live_pb2.WatchIncidentsRequest()):
            incident = update.incident
            known = incident.id in latest
            latest[incident.id] = incident
            if not known and not incident.closed:
                print(f"{incident.id} opened: {incident.groups[0].first.title}", flush=True)
                tasks.create_task(handle(incident.id))


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument(
        "--address", default="127.0.0.1:7170", help="gRPC address of the tool server"
    )
    parser.add_argument("--out", type=Path, default=Path("results/live"))
    parser.add_argument("--data", type=Path, default=Path("data"))
    parser.add_argument(
        "--stop-after", type=int, default=0, help="incidents to handle; 0 is no limit"
    )
    args = parser.parse_args()
    ledger = Ledger(args.data / "ledger.jsonl")
    asyncio.run(follow(args.address, args.out, ledger))


if __name__ == "__main__":
    main()
