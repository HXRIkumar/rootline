# Rootline: plan

An AI incident investigator that runs on Kubernetes. It takes in alerts, groups them into incidents,
finds the cause (not the symptoms), shows its evidence, and says so when it isn't sure. It can fix the
problem, but only after a person approves, and the cluster itself enforces that.

Status: 22 Dec 2026, after the first night. Milestones 1 to 4 work, and so does most of 5 and 6. The results are in
the [README](README.md). *Measured* figures were measured on that Mac; *published* ones come from the linked source;
the rest are estimates.

## The question

Do a live service map, incident memory and an independent verifier find the right cause more often
than one agent with a shell, and are they worth their cost?

## What we know

| Fact | Value | Source |
|---|---|---|
| ITBench-AA public set | 40 saved incidents, 31.1 GB | measured |
| Best published score, all 59 tasks | 56.2% | [leaderboard](https://artificialanalysis.ai/evaluations/itbench-aa) |
| One large incident's traces, TSV to Parquet | 251 MB to 7.7 MB | measured |
| Query over its 180,013 spans | 4 ms; peak memory of the conversion script 1.0 GB | measured |
| "Always answer flagd-config", no investigation | right on 5 of 12 development incidents | measured |
| RCAEval | 735 labelled failures, 3.4 GB | [README](https://github.com/phamquiluan/RCAEval) |
| OpenRCA, all 335 cases | 68.65 GB raw became 7.2 GB of Parquet, with 523,947,689 rows | measured |
| Shop + Prometheus + Chaos Mesh on k3d | shop's 12 pods, Prometheus and Chaos Mesh, about 1.0 GiB of pod memory | measured |
| 800 ms delay injected into the product catalogue | storefront went to 0.83 s, then recovered | measured, 6 requests each |
| This Mac | M4, 24 GB memory, 87 GB free disk | measured |

What follows from this:

1. **Everything stays in scope.** Kubernetes, Kafka, gRPC, Neo4j, both benchmarks in full.
2. **OpenRCA fits.** Download one file, convert it, delete the raw copy, repeat. DuckDB reads from disk
   under a fixed memory limit, so 32 GB of memory isn't needed.
3. **The headline benchmark score alone is not trustworthy.** A constant guess does well on our
   development incidents. We always print that baseline and report flagd and non-flagd incidents
   separately.

## Architecture

```
 Prometheus alerts ─┐
 Kubernetes events ─┼─► intake (Go) ─► Kafka ─► correlator (Go) ─► Kafka: incidents
 Deploys ───────────┘                    │                             │
                                  recorded for replay                  ▼
 Traces + pod state ─► mapper (Go) ─► Neo4j ◄──────────── investigator (Python, LangGraph)
                                                           one agent per hypothesis + verifier
 Prometheus, Loki, Jaeger, Kubernetes ◄─ toolserver (Go) ◄──── MCP (agents), gRPC (services)
                                                                       │ report + proposed fix
 Person approves (terminal now, console later) ─► operator (Go) ─► applies the fix ◄──┘
```

| Part | Job | Why this technology |
|---|---|---|
| intake, correlator (Go) | Take in alert floods and merge them into incidents | Kafka absorbs bursts and lets evals replay the exact same input |
| Protobuf + gRPC | One typed contract between the Go services and Python; streams evidence and progress | A schema change breaks the build, not a live incident |
| toolserver (Go, client-go) | Read-only metrics, logs, traces and cluster tools with size limits, over MCP and gRPC | One implementation serves both the agents and the other services |
| mapper + Neo4j | Service map and incident memory, with valid-from and valid-to on every link | Multi-step dependency questions, and spotting memory that has gone stale |
| investigator (LangGraph) | Hypotheses in parallel, saved state, independent verifier, schema-checked report | Survives a crash halfway; pauses for approval |
| operator (Go, custom resources) | Runs an approved fix, then checks recovery and rolls back if it failed | The investigator's account *cannot* write to the cluster, whatever a prompt says |
| KEDA | Adds investigators when incidents queue up in Kafka | Measured in the alert-flood test |
| OpenTelemetry | Traces rootline itself: time, tokens and cost per step | Shows where an investigation spent its time |
| Helm + GitHub Actions on k3d | One-command install; real-cluster test on pull requests | Runs from a fresh clone |
| Console (TypeScript) | Live incident, evidence and approval | The demo |

Every part also has a simpler version as an ablation (JSONL instead of Kafka, no graph, no memory, one
agent). The full system ships either way, and the README says which parts earned their place.

## Evaluation rules

- **Split, fixed before any tuning** (seed 20261222). Development: 4, 6, 11, 14, 15, 23, 26, 31, 35,
  37, 40, 83. The other 28 are the test set: no reading their answers, no tuning on them.
- **Hide the answers.** `ground_truth.yaml` sits inside each incident folder. The agent works from a
  copy without it, and a test fails the build if it is ever reachable.
- **Score:** precision when every true cause is found, otherwise 0. Our matcher is code first, so our
  score is *not* directly comparable with the leaderboard, which uses GPT-5.5 as matcher and 59 tasks.
- **Also report:** right cause at top 1 and top 3, pass^3, evidence precision, calibration, time, cost.
- **Baselines:** constant guess; "search for injected-fault objects"; one agent with a shell.
- **28 test incidents is small.** Intervals will be roughly ±18 points, so we compare systems on the
  same incidents and claim only differences the interval supports.

- **OpenRCA:** all 335 cases, scored with its own rules, development cases fixed before tuning.

## Milestones

| # | Build | State |
|---|---|---|
| 1 | Test system: shop, Prometheus, Loki, Jaeger, Chaos Mesh, Kafka, Neo4j | **Done.** Not yet tried from an empty cluster |
| 2 | Benchmark data to Parquet, answers hidden, scorers, trivial baselines | **ITBench-AA done.** **OpenRCA converted**, all 162 files; it has no scorer yet |
| 3 | Protobuf contracts, Go tool server over MCP and gRPC, recorded and live | **Done** |
| 4 | Investigator: hypotheses, verifier, "not sure", report checks, injection defence | **Done**, tuned on 12 incidents |
| 5 | Intake, correlator, exact replay, service map in Neo4j | **Done.** Still to do: incident memory, and giving agents the map from Neo4j |
| 6 | Operator, approval, rollback check, console, KEDA, tracing | **Operator, approval and rollback done**, approving in the terminal. The rest not started |
| 7 | GPU work: open models, ablations, trained small model | Not started |
| 8 | Full evaluation: held-back ITBench-AA, OpenRCA, own fault suite (10+ types x 8 runs), alert floods | Not started. Injection attacks: first set done |

**Memory, measured 22 Dec 2026** with every platform part running and rootline alone in Docker:

| Part | Pod memory |
|---|---|
| Shop (12 services) | 998 MiB |
| Neo4j | 570 MiB |
| Kafka | 371 MiB |
| Prometheus, Loki, Alloy, Jaeger, kube-state-metrics | 491 MiB |
| Chaos Mesh, Kubernetes add-ons | 116 MiB |
| **Total** | **2,546 MiB** |

Docker's 7.7 GB still had 3.6 GB available for rootline's own services. This is an idle reading a few
minutes after start; the numbers will grow with load.

## Risks

- **Benchmark shortcuts.** Many causes are injected-fault objects. Trivial baselines and our own fault
  suite, with chaos objects hidden from the agent, cover this.
- **Memory under load is unknown.** If alert floods don't fit, the heavy parts run in GitHub Actions or
  on a rented machine for a day.
- **Transfer may fail.** RCAEval names a service; ITBench names a Kubernetes object. A negative result
  still gets published.
- **Public answers.** Models may have seen these incidents in training. We can't rule it out.
