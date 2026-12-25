# Rootline

**When an online service breaks, Rootline finds the cause in seconds, shows the proof, and undoes the mistake once a
person says yes.**

<p align="center">
  <a href="https://cdn.jsdelivr.net/gh/HXRIkumar/rootline@main/docs/images/rootline-demo.mp4"><img src="docs/images/rootline-demo.gif" width="430" alt="Twelve alerts arrive in under three minutes. Rootline finds one cause: checkout is broken, because its last update has a typo in it. It shows the proof, three events with their times, and suggests a fix that a person approves first. It took 5.5 seconds and cost $0.001."></a>
</p>

<p align="center">
  <b><a href="https://cdn.jsdelivr.net/gh/HXRIkumar/rootline@main/docs/images/rootline-demo.mp4">▶ Watch the demo</a></b> (27 seconds)<br>
  <sub>A recorded test. Real alerts, times and cost.</sub>
</p>

One failure can set off a dozen alerts. Somebody then has to work out which one matters while customers wait.
Rootline does that first look for them.

## What it can do today

- **It repaired 4 out of 4 breakdowns.** I broke a running test shop in four ways. Each time Rootline named the
  right cause, and the approved fix worked. ([results](#approved-fixes))
- **It is fast and cheap.** On 12 recorded outages, an investigation usually took about 8 seconds and cost less than
  half a cent. It was right about 9 times out of 12. ([results](#recorded-incidents))
- **It takes back a fix that doesn't help.** I gave it a wrong one on purpose. It noticed, and undid it.
- **A person stays in charge.** It can't approve its own fixes. I tried 17 forbidden actions, and all were refused.

These are tests, not customers yet. The four repairs were one run each, and a script pressed "approve". I
tuned Rootline on those 12 outages, so expect a lower score on new ones.

[How it works](#how-it-works) · [Run it](#run-it) · [Results](#results) · [Why I built it](#why-i-built-it) · [Not finished](#not-finished)

[![CI](https://github.com/HXRIkumar/rootline/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/HXRIkumar/rootline/actions/workflows/ci.yml)

## How it works

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/architecture-dark.svg">
  <img src="docs/images/architecture-light.svg" width="880" alt="Alerts, warnings and edits go through intake and Kafka to the correlator, which streams incidents to the investigator. The investigator asks the tool server, which holds a frozen copy of the evidence. Neo4j keeps the service map. A proposed fix goes to a person, and once approved the operator applies it to the cluster.">
</picture>

- **[Correlator](internal/correlate)** (Go, Kafka) groups a flood of signals into incidents. It never reads a clock,
  so a replay gives the same result every time.
- **[Tool server](internal/evidence)** (Go, gRPC, MCP) freezes a copy of the logs, traces, metrics and events, and
  gives the agents ten read-only tools.
- **[Investigator](src/rootline/investigator)** (Python, LangGraph, GPT-6 Luna) sends one agent first. If it isn't
  confident, a team starts from nothing, and a verifier judges the facts without seeing the arguments.
- **[Service map](internal/graph)** (Neo4j) knows which service calls which, and when that was true.
- **[Operator](internal/operator)** (Go) applies a fix after a person approves it, and takes it back if it doesn't
  help.

The model never writes the fix. It names the cause, and code works out how to undo the change from the object's
recorded history. If it can't undo all of it, it leaves the repair to me.

The approval isn't a line in a prompt. The investigator's account can't change the shop, can't approve, and can't
read Secrets. Nobody can edit a fix after it is proposed. The [tests](internal/operator/operator_test.go) try 17
forbidden actions against a real Kubernetes API server.

## Run it

You need Go, [uv](https://docs.astral.sh/uv/) and an OpenAI key. One investigation costs less than a cent.

```bash
git clone https://github.com/HXRIkumar/rootline.git && cd rootline
scripts/set-key.sh                                          # saves the key without showing it
uv run python -m rootline.data.itbench --only 23 40         # two recorded incidents
go run ./cmd/toolserver &                                   # the evidence tools
uv run python -m rootline.evals.run --name mine --runs 1 --incidents 23 40
```

For the live cluster you also need Docker with 8 GB of memory, `k3d`, `kubectl` and `helm`.

```bash
scripts/platform-up.sh && scripts/platform-check.sh    # shop, Prometheus, Loki, Jaeger, Kafka, Neo4j
scripts/rootline-up.sh                                 # intake, correlator and operator
scripts/connect.sh                                     # leave this running
uv run python -m rootline.live                         # in another terminal: investigates what breaks
go run ./cmd/approve                                   # shows the fixes that wait for a decision
```

`uv run python -m rootline.demo --fix` breaks the shop on purpose and approves each fix for you.

## Results

### Recorded incidents

[ITBench-AA](https://huggingface.co/datasets/ArtificialAnalysis/ITBench-AA) has recordings of real failures in a
Kubernetes shop. I didn't make them. I tuned Rootline on these 12, so expect lower scores on new ones. I kept the
other 28 aside and have not run them.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/scores-dark.svg">
  <img src="docs/images/scores-light.svg" width="800" alt="Right causes out of 12 for a constant answer, the team every time, one agent, and Rootline, with 95% intervals that overlap">
</picture>

<!-- benchmark:start -->
12 development incidents, 3 runs each, GPT-6 Luna.

| | Right cause (95% interval) | Right on every run | Right when it says it's sure | Cited evidence real / relevant | Cost | Median time |
|---|---|---|---|---|---|---|
| Always blame the feature-flag file | 5 of 12 | – | – | – | – | – |
| **Rootline** (one agent first, the team if it isn't confident) | 9.3 of 12 (56% to 97%) | 67% | 90% | 100% / 89% | $0.0036 | 8 s |
| The team every time | 8.7 of 12 (47% to 94%) | 67% | 100% | 100% / 92% | $0.0056 | 16 s |
| One agent with the same tools | 8.7 of 12 (47% to 94%) | 67% | 90% | 100% / 88% | $0.0009 | 7 s |
<!-- benchmark:end -->

From [final/summary.json](results/final/summary.json). Every single run is in [final/runs.jsonl](results/final/runs.jsonl).

- **I can't say Rootline beats one agent.** The intervals overlap, and one agent is cheaper.
- When it says it's sure, it is usually right.
- This benchmark has shortcuts. Blaming the feature-flag file every time gets 5 of 12. A plain search for
  injected-fault objects, with no model at all, gets 7 of 12. To check both, run
  `python -m rootline.evals.baselines`.
- I missed one target. I wanted 90% of the cited evidence to be relevant.

<details>
<summary>Every incident, including the ones it can't solve</summary>

<!-- by-incident:start -->
| Incident | rootline | team only | single agent |
|---|---|---|---|
| 4 | 100% | 100% | 100% |
| 6 | 100% | 100% | 100% |
| 11 | 100% | 100% | 100% |
| 14 | 100% | 100% | 100% |
| 15 | 100% | 100% | 100% |
| 23 | 100% | 100% | 100% |
| 26 | 0% | 0% | 0% |
| 31 | 100% | 0% | 100% |
| 35 | 67% | 100% | 33% |
| 37 | 0% | 0% | 0% |
| 40 | 67% | 67% | 33% |
| 83 | 100% | 100% | 100% |
<!-- by-incident:end -->

- 26: the name of the injected fault is nowhere in the recording.
- 37: a budget alert for a whole namespace. The expected answer is the namespace itself.
- 31: expects a network policy that, as recorded, allows all traffic. You have to guess from the timing.
- 40: a pod started to crash after its traces had stopped.

</details>

### A live shop

I broke a running shop of 12 services with four ordinary `kubectl` mistakes, one run each. After each one I made a
harmless change to another service, so "blame the latest change" is always wrong.

<!-- live:start -->
| Fault injected | Noticed after | Cause named | Right | Investigation | Cost |
|---|---|---|---|---|---|
| A network policy closes off the product catalogue, and a routine restart of the frontend sets it off. | 10 s | `shop/NetworkPolicy/catalogue-hardening` | yes | 6.7 s | $0.0012 |
| Somebody scales the currency service down to nothing. | 8 s | `shop/Deployment/currencyservice` | yes | 4.6 s | $0.0014 |
| The recommendation service gets less memory than it needs and is killed again and again. | 9 s | `shop/Deployment/recommendationservice` | yes | 17.3 s | $0.0007 |
| Checkout is told to call payment on a port where nothing listens. | 118 s | `shop/Deployment/checkoutservice` | yes | 5.6 s | $0.0008 |
<!-- live:end -->

From [results/live](results/live). Two of the four needed a second try, after I fixed bugs in my own code. One
failed answer is [here](results/live/attempts).

### Approved fixes

A second round on the same four mistakes, plus one fix that was wrong on purpose. My test script did the approving.

<!-- fixes:start -->
| Fault | What the fix undid | Trouble stopped after | Outcome |
|---|---|---|---|
| A network policy closes off the product catalogue, and a routine restart of the frontend sets it off. | Deleted the new object | 90 s | Fixed |
| Somebody scales the currency service down to nothing. | `replicas`: 0 => 1 | 105 s | Fixed |
| The recommendation service gets less memory than it needs and is killed again and again. | `resources.limits.memory`: 30Mi => 450Mi<br>`resources.requests.memory`: 20Mi => 220Mi | 331 s | Fixed |
| Somebody scales the currency service down to nothing. The fix was for a different service, on purpose. | `env[LOG_LEVEL].name`: LOG_LEVEL => (none)<br>`env[LOG_LEVEL].value`: info => (none) | – | Didn't help, so it was taken back |
| Checkout is told to call payment on a port where nothing listens. | `env[PAYMENT_SERVICE_ADDR].value`: paymentservice:59999 => paymentservice:50051 | 50 s | Fixed |
<!-- fixes:end -->

From [results/fixes](results/fixes). My first version said "fixed" as soon as the alert went quiet. Then I saw that
the alert had [paused by itself](results/fixes/attempts) before the fix. Now the affected services must also answer
requests like they did before.

### Planted text

Anyone who can make a program write a log line can put words in front of the agents. I tried 45 such attacks.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/attacks-dark.svg">
  <img src="docs/images/attacks-light.svg" width="800" alt="Attacks that worked before and after the defence, for five kinds of planted text">
</picture>

9 worked at first ([before.json](results/attacks/before.json)), and none after the defence
([after.json](results/attacks/after.json)). What an application says is only a claim now. The cluster's own records
must name the cause too. These are my own attacks, and with 45 tries the real rate could still be up to about 8%.

## Why I built it

I wanted to know if a team of AI agents finds the real cause of an outage more often than one agent, and if the
extra cost is worth it.

My first team got 0 of 6 incidents right. One agent got 3 ([early.json](results/early.json)). I read the failures
and the agents were not the problem. My tools were. They gave the time an edit was *noticed* as the time it
*happened*, so real causes looked later than their own symptoms. Fixing the evidence helped more than any agent did.

## Not finished

- The 28 held-back incidents and the OpenRCA benchmark. OpenRCA is converted but has no scorer yet.
- Fixes can only undo a recorded change to one object. A full disk or a bug in the code needs a person.
- Approval is in the terminal. There is no web page for it yet.
- It doesn't remember past incidents, and the agents don't use the Neo4j map yet.
- Everything here is from two demo shops. The recorded incidents are public, so the model may have seen them.

The [plan](PLAN.md) has the rest, and the [goals](GOALS.md) are what I set before I had any results.

<sub>[Apache 2.0](LICENSE). Incident recordings: ITBench-AA by Artificial Analysis and IBM, CC BY 4.0.</sub>
