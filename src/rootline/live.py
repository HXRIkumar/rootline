"""Investigates incidents in a running cluster as they happen.

    python -m rootline.live --out results/live

The tool server must be running with -live.
"""

import argparse
import asyncio
import json
import time
from datetime import UTC, datetime
from pathlib import Path

import grpc

from rootline.investigator.graph import investigate
from rootline.investigator.report import Report
from rootline.llm import Ledger, Luna
from rootline.tools import connect
from rootline.v1 import events_pb2, live_pb2, live_pb2_grpc

# Wait this long after an incident opens. The first signal is often a symptom, and logs, traces and
# metrics take a little time to arrive.
SETTLE = 90


def due(incident: events_pb2.Incident, now: float) -> float:
    """Seconds until an incident should be investigated."""
    return max(0.0, incident.opened.ToDatetime(tzinfo=UTC).timestamp() + SETTLE - now)


def describe(report: Report) -> str:
    if not report.sure:
        return f"{report.incident}: not sure. {report.not_causes}"
    cause = report.causes[0]
    return (
        f"{report.incident}: {cause.entity} ({cause.fault_type}, {cause.confidence:.0%})\n"
        f"  {cause.explanation}\n  Proposed fix, needs approval: {report.proposed_fix}"
    )


async def handle(stub, incident: events_pb2.Incident, out: Path, ledger: Ledger) -> Report:
    await asyncio.sleep(due(incident, time.time()))
    started = time.perf_counter()
    frozen = await stub.Freeze(live_pb2.FreezeRequest(incident=incident), timeout=120)
    froze = time.perf_counter() - started
    model = Luna(ledger, label=f"live/{incident.id}")
    async with connect(frozen.incident) as tools:
        report = await investigate(model, tools, frozen.incident)
        facts = await tools.lookup(sorted({e for c in report.causes for e in c.evidence}))
    row = {
        "investigated_at": datetime.now(UTC).isoformat(timespec="seconds"),
        "signals": incident.signals,
        "freeze_seconds": round(froze, 1),
        "seconds": round(time.perf_counter() - started, 1),
        "usd": round(model.usage.usd, 6),
        "report": report.model_dump(),
        "facts": facts,
    }
    out.mkdir(parents=True, exist_ok=True)

    (out / f"{incident.id}.json").write_text(json.dumps(row, indent=1) + "\n")
    print(describe(report), f"\n  {row['seconds']} s, ${row['usd']:.4f}", flush=True)
    return report


async def follow(address: str, out: Path, ledger: Ledger, stop_after: int) -> None:
    async with grpc.aio.insecure_channel(address) as channel:
        stub = live_pb2_grpc.LiveServiceStub(channel)
        latest: dict[str, events_pb2.Incident] = {}
        tasks: dict[str, asyncio.Task] = {}
        async for update in stub.WatchIncidents(live_pb2.WatchIncidentsRequest()):
            incident = update.incident
            latest[incident.id] = incident
            if incident.id in tasks or incident.closed:
                continue
            print(f"{incident.id} opened: {incident.groups[0].first.title}", flush=True)

            async def later(name: str = incident.id) -> None:
                await asyncio.sleep(due(latest[name], time.time()))
                await handle(stub, latest[name], out, ledger)  # with everything learned by now

            tasks[incident.id] = asyncio.create_task(later())
            if stop_after and len(tasks) == stop_after:
                break
        await asyncio.gather(*tasks.values())


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument(
        "--address", default="127.0.0.1:7070", help="gRPC address of the tool server"
    )
    parser.add_argument("--out", type=Path, default=Path("results/live"))
    parser.add_argument("--data", type=Path, default=Path("data"))
    parser.add_argument(
        "--stop-after", type=int, default=0, help="incidents to handle; 0 is no limit"
    )
    args = parser.parse_args()
    ledger = Ledger(args.data / "ledger.jsonl")
    asyncio.run(follow(args.address, args.out, ledger, args.stop_after))


if __name__ == "__main__":
    main()
