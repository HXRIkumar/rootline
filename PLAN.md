# Rootline: plan

An AI incident investigator. Given an incident, it names the cause (not the symptoms), shows the
evidence, and says so when it isn't sure. Fixes happen only after a person approves them.

Status: plan only, 22 Dec 2026. Nothing below is built. Figures marked *measured* were measured on
Hari's Mac today; *published* ones come from the linked source; the rest are estimates.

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
| OpenRCA | recommends 80 GB disk, 32 GB memory | [README](https://github.com/microsoft/OpenRCA) |
| This Mac | M4, 24 GB memory, 89 GB free disk, already swapping | measured |

Two consequences:

1. **No cluster is needed for the first results.** The incidents are files.
2. **The headline score alone is not trustworthy.** A constant guess does well on our development
   incidents. We always print that baseline and report flagd and non-flagd incidents separately.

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

## Milestones

| # | Build | Done when |
|---|---|---|
| 1 | Converter, answer-hiding, scorer, two trivial baselines | One command prints the baseline table from a fresh clone |
| 2 | One Luna agent with short, typed tools (alerts, events, objects, logs, traces, metrics) | Development score and measured cost per run |
| 3 | Service map, one agent per hypothesis, verifier, "not sure" | Each part's effect shown on development incidents |
| 4 | GPU: open models, ablations, trained small model | Table of all configurations with units used |
| 5 | Test set, run once per final configuration | README results with intervals and where we lose |
| – | **Pause for the voice project** | – |
| 6 | Live system: k3d, Online Boutique, Prometheus, Loki, a trace store, Chaos Mesh | Fits the memory gate below |
| 7 | Go MCP server (read-only), Kafka intake and replay, Neo4j with valid-from/valid-to memory | A replayed incident gives identical inputs |
| 8 | Own fault suite, 10 fault types x 8 runs; memory ablation; log-injection attacks | Published with a failure taxonomy |
| 9 | OpenRCA, one system only, if disk allows | Result, or a stated reason for skipping |

**Memory gate (milestone 6):** not measured yet. Add components one at a time, record each, and stop
at 12 GB in total. Never run while the other thread has Docker or a cluster running.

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
| Test: single-agent baseline, 28 x 3 | 84 | $1.09 |
| Test: full rootline, 28 x 3 | 84 | $1.09 |
| **Planned** | **240** | **$3.12** |
| **Reserve** (voice tests, cause matching) | | **$1.88** |

$0.013 is an estimate: about 200k input tokens, mostly cached, and 10k output. The first 12 runs
measure it. The code stops at a hard spending limit.

## Each technology's job

| Technology | Job | Simpler option it must beat |
|---|---|---|
| DuckDB + Parquet | Query saved incidents on a laptop | – |
| Go MCP server | Read-only, size-limited tools over a live cluster | Python functions |
| Kafka | Take in alerts, group floods, replay exactly | A JSONL file |
| Neo4j | Service map and memory that knows when a fact expired | An in-memory graph (used until milestone 7) |
| LangGraph | Parallel hypotheses, saved state, human approval | A plain loop |

If the simpler option wins, the README says so.

## Risks

- **Benchmark shortcuts.** Many causes are injected-fault objects. Trivial baselines and our own fault
  suite, with chaos objects hidden from the agent, cover this.
- **Transfer may fail.** RCAEval names a service; ITBench names a Kubernetes object. A negative result
  still gets published.
- **Public answers.** Models may have seen these incidents in training. We can't rule it out.
- **Weekly usage.** Long runs happen on Colab or as plain scripts, not through Claude.

## Needs Hari

- Sign in to Colab, and start GPU sessions when asked.
- A separate OpenAI key for rootline with a $5 limit, placed in `.env` by Hari.
- Approval before creating the GitHub repo (private by default).
