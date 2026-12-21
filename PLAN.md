# Rootline: plan

An AI incident investigator that runs on Kubernetes. It takes in alerts, groups them into incidents,
finds the cause (not the symptoms), shows its evidence, and says so when it isn't sure. It can fix the
problem, but only after a person approves, and the cluster itself enforces that.

Status: 22 Dec 2026. The test system runs on Hari's Mac and passes its checks; no rootline service is
built yet. *Measured* figures were measured on that Mac; *published* ones come from the linked source;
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
| OpenRCA, all 335 cases | 68.65 GB raw; about 8.2 GB as Parquet, estimated from 25 MB samples | measured, estimated |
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
 Person approves in the console ─► operator (Go) ─► applies the fix ◄──┘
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

| # | Build | Done when |
|---|---|---|
| 1 | Test system: shop, Prometheus, Loki, Jaeger, Chaos Mesh, Kafka, Neo4j. **Working** | `scripts/platform-up.sh` then `scripts/platform-check.sh`. Still to do: a run from an empty cluster |
| 2 | Benchmark data: ITBench-AA and all of OpenRCA to Parquet, answers hidden, scorers, trivial baselines | One command prints the baseline table |
| 3 | Protobuf contracts, Go toolserver (MCP + gRPC), saved-incident and live modes | Same tools answer from a file and from the cluster |
| 4 | Investigator: hypotheses, verifier, "not sure", report schema | Development scores and measured cost per run |
| 5 | intake, correlator, mapper, Neo4j memory, exact replay | A replayed incident gives identical inputs |
| 6 | Operator, approval, rollback check, console, KEDA, tracing | Injected fault to approved fix, live, on video |
| 7 | GPU work: open models, ablations, trained small model | Table of every configuration with units used |
| 8 | Full evaluation: ITBench-AA, OpenRCA, own suite (10+ fault types x 8 runs), alert floods, log-injection attacks | README results with intervals, failure taxonomy, and where we lose |

The voice project is separate and can start any time after milestone 4.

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
minutes after start; the numbers will grow with load. It only fits with the other projects' containers
stopped (names in `data/stopped-containers.txt`).

## GPU plan: cap 55 units

Balance is shared with Thread A. Rates are Hari's March 2026 figures; check the real ones in Colab.

| Job | Why it needs a GPU | GPU | Hours | Units |
|---|---|---|---|---|
| G0 Setup and tiny-sample tests | Prove the notebook, checkpoints and resume | T4 (free tier first) | 1 | 1.2 |
| G1 Open-model comparison | Choose between Gemma 4 31B, Qwen3.6-35B-A3B and gpt-oss-20b on 12 development incidents | A100 40 GB | 1.5 | 8.1 |
| G2 Ablations on the winner | 4 configurations x 28 incidents x 2 runs = 224 runs, which $5 of API can't also cover | A100 40 GB | 3 | 16.2 |
| G3 Teacher runs on RCAEval | Correct investigations become training data | A100 40 GB | 1.5 | 8.1 |
| G4 Train a small investigator (about 4B, LoRA) | Can a small model learn the skill and transfer to unseen systems? | L4 | 4 | 6.8 |
| G5 Test the small model | Before and after training, on the ITBench test set | L4 | 2 | 3.4 |
| G6 Hinglish speech comparison (voice project) | Pick speech-to-text on measured error | T4 | 1.5 | 1.8 |
| **Planned** | | | **14.5** | **45.6** |
| **Reserve** | One failed or slow run | | | **9.4** |

- **G2's three hours is a guess** until G1 measures speed. If it is too slow, drop configurations, not
  incidents.
- **No A100?** The two larger models are about 23 GB and don't fit an L4. gpt-oss-20b (13.8 GB) does,
  so it is the fallback.
- **Order of cuts if units run short:** G6, then G3 to G5 together. G1 and G2 stay.
- **Why an open teacher:** its licence is Apache 2.0, which avoids training on OpenAI outputs.
- **Every job:** tiny sample first, balance noted before and after, a checkpoint after every incident,
  resumable, runtime deleted at the end. Units go in `results/gpu-ledger.md`.

## API plan: cap $5, GPT-6 Luna

Price: $0.10 in, $0.01 cached, $0.50 out per million tokens (from Switchboard's config).

| Use | Runs | At $0.013 a run |
|---|---|---|
| Development, about 6 rounds x 12 incidents | 72 | $0.94 |
| ITBench-AA test: single-agent baseline, 28 x 3 | 84 | $1.09 |
| ITBench-AA test: full rootline, 28 x 3 | 84 | $1.09 |
| **Planned from the first $5** | **240** | **$3.12** |
| Reserve (own fault suite, 80 runs = $1.04, and matching) | | $1.88 |
| **OpenRCA, all 335 cases x 1: needs about $5 more** | 335 | $4.36 |

$0.013 is an estimate: about 200k input tokens, mostly cached, and 10k output. The first 12 runs
measure it. The code stops at a hard spending limit.

## Risks

- **Benchmark shortcuts.** Many causes are injected-fault objects. Trivial baselines and our own fault
  suite, with chaos objects hidden from the agent, cover this.
- **Memory under load is unknown.** If alert floods don't fit, the heavy parts run in GitHub Actions or
  on a rented machine for a day, with Hari's approval of the cost.
- **Transfer may fail.** RCAEval names a service; ITBench names a Kubernetes object. A negative result
  still gets published.
- **Public answers.** Models may have seen these incidents in training. We can't rule it out.
- **Weekly usage.** Long runs happen on Colab or as plain scripts, not through Claude.

## Needs Hari

- Start GPU sessions in Colab when asked.
- Approval before creating the GitHub repo (private by default).
- About $5 more API credit before the full OpenRCA run (milestone 8), once the real cost is known.
