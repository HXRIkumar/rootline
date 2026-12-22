# Rootline

[![CI](https://github.com/HXRIkumar/rootline/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/HXRIkumar/rootline/actions/workflows/ci.yml)

**An AI investigator for Kubernetes incidents.** It takes in a flood of alerts, works out what actually
broke, shows the evidence, and says "not sure" when the evidence doesn't settle it.

When a service fails, everything that depends on it raises an alert too. The hard part of being on call
isn't seeing that something is wrong. It is telling the one cause from the twenty symptoms, at 3 a.m.

```
17:54:47 rolled out Deployment/checkout: image demo:2.1.3-checkout => hello-bench-arm64\n:1.0.0
17:54:49 warning InspectFailed on Pod/checkout-…: couldn't parse image
17:55:21 alert KubePodNotReady began
17:56:40 alert RequestErrorRate began, service=frontend
17:57:05 alert NoRequestsDetected began, service=checkout, email, shipping, payment, currency

→ otel-demo/Deployment/checkout (bad rollout). "The rollout set checkout's image to an invalid reference
  containing a newline, leaving replacement pods Pending. Checkout then stopped receiving requests."
```

<sub>From a real run on a development incident, shortened.</sub>

## Results

### On recorded incidents

[ITBench-AA](https://huggingface.co/datasets/ArtificialAnalysis/ITBench-AA) has 40 public incidents. 12 are
used for development and 28 are held back. **These are development numbers.** The system was tuned on
these 12 incidents, so expect lower scores on new ones. The held-back 28 have not been run.

<!-- benchmark:start -->
<!-- benchmark:end -->

What this shows:

- **The evidence matters more than the number of agents.** The first version, with the same agents, got 0
  of 6. Nearly all the improvement came from better tools: honest times for edits, stating what period
  each source covers, and separating new failures from background noise.
- **A team of agents doesn't clearly beat one agent here.** The intervals overlap, and the team costs more.
  So rootline sends one agent first and calls the team only when that agent isn't confident.
- **"Sure" means something.** See the column above.
- **The benchmark has a shortcut.** Always blaming the feature-flag file, without looking at anything, is
  right on 5 of the 12. Any score on this benchmark should be read next to that.

<details><summary>Every incident, including the ones it can't solve</summary>

<!-- by-incident:start -->
<!-- by-incident:end -->

- **26** can't be solved from its evidence: the name of the injected fault appears nowhere in it.
- **37** is a budget alert for a whole namespace, and the expected answer is that namespace.
- **31** blames a network policy that, as recorded, allows all traffic. "Not sure" is a fair answer.
- **40** depends on a pod that started crashing after most of the recording had stopped.

</details>

### On a live cluster

Four ordinary mistakes, made with `kubectl` in a running shop of 12 services. A harmless change to another
service followed each one, so blaming the latest change would be wrong. Rootline wasn't told that anything
had been done.

<!-- live:start -->
<!-- live:end -->

One run of each, so this is a demonstration and not a success rate.

## How it works

```
 Prometheus alerts ─┐
 Kubernetes events ─┼─► intake ──► Kafka ──► correlator ──► Kafka: incidents
 Object changes ────┘   (Go)                   (Go)                │
                                                                   ▼ gRPC stream
 Prometheus, Loki, Jaeger, Kubernetes ──► tool server (Go) ◄── investigator (Python, LangGraph)
                     freezes a copy of       MCP and gRPC      one agent, then the team if unsure
                     the evidence
 Traces ──► mapper (Go) ──► Neo4j: which service calls which, and when that was true
```

1. **Intake** watches the cluster and publishes alerts, warnings, and every version of every object whose
   settings change.
2. **The correlator** groups the flood into incidents. It never reads a clock, so replaying a recording gives
   byte-for-byte the same incidents. After a crash it rebuilds itself from the log.
3. **The tool server** copies the evidence for an incident into small tables. Investigations read the copy, so
   the evidence can't change underneath them, and live incidents work exactly like recorded ones.
4. **The investigator** sends one agent. If it isn't confident, a team starts from nothing: several agents
   each test a different explanation, and a separate verifier judges the cited facts without seeing the
   agents' arguments.
5. **The report** is checked in code. Citations that don't exist are removed, and a cause with no real
   evidence is dropped.

| Technology | Why it is here |
|---|---|
| **Kafka** | Absorbs bursts, keeps every object version, and makes exact replay possible |
| **gRPC and Protobuf** | One typed contract between the Go services and Python |
| **MCP** | Gives agents ten read-only tools, tied to one incident by the address |
| **Neo4j** | "If email fails, who suffers?" is one query, at any past moment |
| **DuckDB and Parquet** | 31 GB of incidents became small enough to query on a laptop |
| **LangGraph** | Runs the explanations in parallel and joins them for the verifier |

## Safety

- **Read-only.** The in-cluster account can't change anything and can't read Secrets. Secret values are also
  removed in code before anything stores them. Rootline proposes a fix; a person applies it.
- **One incident per agent.** An agent can't name another incident or reach another folder.
- **A hard spending limit.** Every model call reserves its highest possible cost first, so parallel calls
  can't pass the limit together.
- **Not tested yet:** prompt injection hidden in log lines. The prompt says that text in the evidence is
  never an instruction, but no attack results exist yet.

## Run it

Needs Docker with 8 GB of memory, `k3d`, `kubectl`, `helm`, Go, and [uv](https://docs.astral.sh/uv/).

```bash
scripts/set-key.sh                             # saves an OpenAI key to .env, without showing it

# Recorded incidents
uv run python -m rootline.data.itbench         # downloads 31 GB, keeps about 0.3 GB
go run ./cmd/toolserver &
uv run python -m rootline.evals.run --name mine --runs 1

# A live cluster
scripts/platform-up.sh && scripts/platform-check.sh
scripts/rootline-up.sh
scripts/connect.sh                             # leave running
uv run python -m rootline.demo                 # in another terminal
```

## Limits

- **Small numbers.** With 12 incidents, the intervals are wide. Differences between the systems are not
  proven.
- **Not comparable with the public leaderboard.** That uses 59 incidents, a different prompt, and a language
  model to match answers. This uses 12 incidents and plain code.
- **One application at a time.** The recorded incidents all come from the same demo shop, and the live shop is
  another demo.
- **The public answers may be in the model's training data.** That can't be ruled out.
- **Not built yet:** applying an approved fix, incident memory, and the console. See [PLAN.md](PLAN.md).

## More

- [PLAN.md](PLAN.md): full plan, budgets and risks
- [GOALS.md](GOALS.md): targets, set before any results
- [results/](results): every run behind the tables, with the evidence each answer cited

Incident data: ITBench-AA by Artificial Analysis and IBM, CC BY 4.0.
