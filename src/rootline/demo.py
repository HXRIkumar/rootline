"""Breaks the live shop on purpose, one fault at a time, and scores what rootline says.

    scripts/connect.sh            in one terminal
    python -m rootline.demo       in another

Rootline is never told which fault was injected, or that one was.

With --fix it also approves the proposed fix, in place of a person, and waits to see what happens.
With --fix-the-wrong-thing it approves undoing the harmless change instead, which must be taken back.
"""

import argparse
import asyncio
import json
import os
import re
import subprocess
import time
from pathlib import Path

import grpc
import yaml

from rootline.evals.score import Answer, score
from rootline.live import describe, investigate_incident, propose
from rootline.llm import Ledger
from rootline.v1 import events_pb2, live_pb2, live_pb2_grpc

NAMESPACE = "shop"
DETECT_WITHIN = 420  # seconds
QUIET_WITHIN = 1800


def kubectl(command: str, kubeconfig: Path) -> str:
    """Runs one kubectl command. A manifest after "<<" goes to its standard input."""
    line, _, manifest = command.partition("<<")
    done = subprocess.run(
        ["kubectl", "-n", NAMESPACE, *line.split()],
        input=manifest or None,
        capture_output=True,
        text=True,
        timeout=120,
        env={**os.environ, "KUBECONFIG": str(kubeconfig)},
    )
    if done.returncode:
        raise RuntimeError(f"kubectl {line.strip()}: {done.stderr.strip()}")
    return done.stdout.strip()


class Watch:
    """The latest version of every incident, kept up to date in the background."""

    def __init__(self, stub: live_pb2_grpc.LiveServiceStub) -> None:
        self.stub, self.incidents = stub, {}
        self._news = asyncio.Condition()

    async def run(self) -> None:
        async for update in self.stub.WatchIncidents(live_pb2.WatchIncidentsRequest()):
            async with self._news:
                self.incidents[update.incident.id] = update.incident
                self._news.notify_all()

    async def until(self, ready, timeout: float):
        async with self._news:
            await asyncio.wait_for(self._news.wait_for(ready), timeout)
        return ready()


def opened_after(watch: Watch, moment: float) -> events_pb2.Incident | None:
    fresh = [
        i for i in watch.incidents.values() if i.updated.ToSeconds() >= moment and not i.closed
    ]
    return min(fresh, key=lambda i: i.opened.ToNanoseconds(), default=None)


def save(row: dict, out: Path) -> None:
    out.mkdir(parents=True, exist_ok=True)
    (out / f"{row['fault']}.json").write_text(json.dumps(row, indent=1) + "\n")


def carry_out(name: str, kubeconfig: Path) -> dict:
    """Approves a fix the way a person would, waits for the outcome, and reads it from the cluster."""
    command = ["go", "run", "./cmd/approve", "-kubeconfig", str(kubeconfig), name]
    done = subprocess.run(command, input="approve\n", capture_output=True, text=True, timeout=1200)
    print("   " + done.stdout.strip().replace("\n", "\n   "), flush=True)
    if done.returncode:
        raise RuntimeError(f"approve: {done.stderr.strip()}")
    return json.loads(kubectl(f"-n rootline get fix {name} -o json", kubeconfig))["status"]


def decoy_object(fault: dict) -> str:
    return f"{NAMESPACE}/Deployment/{re.search(r'deployment/(\S+)', fault['decoy'][0])[1]}"


async def fix_wrong_thing(watch: Watch, incident: str, fault: dict) -> dict:
    """Skips the investigation and blames the harmless change, as a wrong diagnosis would."""
    await asyncio.sleep(60)  # as long as an investigation waits, so that the alerts have arrived
    cause = decoy_object(fault)
    why = "Test: this blames the wrong object on purpose."
    return {"fix": await propose(watch.stub, watch.incidents[incident], cause, why)}


async def one(
    fault: dict, watch: Watch, out: Path, ledger: Ledger, kubeconfig: Path, fix: str = ""
) -> dict:
    print(f"\n== {time.strftime('%H:%M:%S')} {fault['name']}: {fault['what']}", flush=True)
    injected = time.time()
    try:
        for command in fault["inject"]:
            kubectl(command, kubeconfig)
        await asyncio.sleep(8)
        for command in fault["decoy"]:
            kubectl(command, kubeconfig)
        row = {"fault": fault["name"], "what": fault["what"]}
        try:
            incident = await watch.until(lambda: opened_after(watch, injected), DETECT_WITHIN)
        except TimeoutError:
            row |= {"detected": False, "right": False}
            save(row, out)
            return row
        row |= {"detected": True, "detected_after": round(time.time() - injected)}
        print(f"   incident opened after {row['detected_after']} s", flush=True)
        if fix == "wrong":
            row["fault"] = "wrong-on-purpose"
            row["what"] += " The fix was for a different service, on purpose."
            row |= await fix_wrong_thing(watch, incident.id, fault)
            row["outcome"] = await asyncio.to_thread(carry_out, row["fix"]["name"], kubeconfig)
            save(row, out)
            return row
        row |= await investigate_incident(
            watch.stub, lambda: watch.incidents[incident.id], ledger, settle_from=injected
        )
        report = row["report"]
        named = [c["entity"] for c in report["causes"]] if report["sure"] else []
        result = score(Answer.from_yaml(yaml.safe_dump(fault["answer"])), named)
        row |= {"right": result.top1, "precision": result.precision_at_full_recall}
        print(
            f"   {'RIGHT' if result.top1 else 'WRONG'}  {describe(report, row.get('fix'))}",
            flush=True,
        )
        if fix and "name" in (row.get("fix") or {}):
            row["outcome"] = await asyncio.to_thread(carry_out, row["fix"]["name"], kubeconfig)
        save(row, out)
        return row
    finally:
        for command in fault["restore"]:
            kubectl(command, kubeconfig)


async def main_async(args: argparse.Namespace) -> None:
    faults = yaml.safe_load(args.faults.read_text())
    if args.only:
        faults = [f for f in faults if f["name"] in args.only]
    rows = []
    async with grpc.aio.insecure_channel(args.address) as channel:
        watch = Watch(live_pb2_grpc.LiveServiceStub(channel))
        background = asyncio.create_task(watch.run())
        try:
            await asyncio.sleep(5)  # incidents that are already open arrive first
            for fault in faults:
                # Each fault starts from a healthy shop, or its incident would join the last one.
                await watch.until(
                    lambda: all(i.closed for i in watch.incidents.values()) or None, QUIET_WITHIN
                ) if watch.incidents else None
                rows.append(
                    await one(
                        fault,
                        watch,
                        args.out,
                        Ledger(args.data / "ledger.jsonl"),
                        args.kubeconfig,
                        args.fix,
                    )
                )
        finally:
            background.cancel()
    print(
        "\n| Fault | Detected after | Named cause | Right | Time | Cost |\n|---|---|---|---|---|---|"
    )
    for r in rows:
        causes = r.get("report", {}).get("causes") or [{"entity": "–"}]
        print(
            f"| {r['fault']} | {r.get('detected_after', '–')} s | {causes[0]['entity']} "
            f"| {'yes' if r.get('right') else 'no'} | {r.get('seconds', '–')} s | ${r.get('usd', 0):.4f} |"
        )


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--address", default="127.0.0.1:7170")
    parser.add_argument("--faults", type=Path, default=Path("faults/live.yaml"))
    parser.add_argument("--only", nargs="*")
    parser.add_argument("--out", type=Path, default=Path("results/live"))
    parser.add_argument("--data", type=Path, default=Path("data"))
    parser.add_argument("--fix", action="store_const", const="right", default="")
    parser.add_argument("--fix-the-wrong-thing", action="store_const", const="wrong", dest="fix")
    parser.add_argument("--kubeconfig", type=Path, default=Path("data/kubeconfig"))
    asyncio.run(main_async(parser.parse_args()))


if __name__ == "__main__":
    main()
