<div align="center">

# ROOTLINE

**One thing breaks, and twelve alerts go off. Rootline finds the one thing.**<br>
It reads the evidence, names the cause, shows its proof, and says "not sure" when it isn't.<br>
Approve the fix, and it undoes the mistake and checks that the trouble stops.

[![CI](https://github.com/HXRIkumar/rootline/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/HXRIkumar/rootline/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/services-Go-00ADD8?logo=go&logoColor=white)
![Python 3.13](https://img.shields.io/badge/agents-Python_3.13-3776AB?logo=python&logoColor=white)
![Kafka](https://img.shields.io/badge/events-Kafka-231F20?logo=apachekafka&logoColor=white)
![Neo4j](https://img.shields.io/badge/service_map-Neo4j-4581C3?logo=neo4j&logoColor=white)
![Kubernetes](https://img.shields.io/badge/watches-Kubernetes-326CE5?logo=kubernetes&logoColor=white)

[Results](#results) · [Live test](#on-a-live-cluster) · [Fixing it](#fixing-it) · [How it works](#how-it-works) · [Quick start](#quick-start) · [Limits](#limits-read-before-trusting-a-number)

<img src="docs/images/story.gif" width="880" alt="Twelve alerts arrive within three minutes, about pods, errors and missing requests in nine services. Rootline then names one cause, the checkout Deployment, with the image change that broke it, the evidence and a proposed fix.">

<sub>A recorded run on a development incident. Alerts, times, answer and cost are real.</sub>

</div>

## The problem

When a service fails, everything that depends on it raises an alert too. Being on call isn't hard because you
can't see that something is wrong. It is hard because you see twenty things that are wrong, and nineteen of
them are only consequences.

I expected this to be a problem of better agents. I built a team of them: several to test different
explanations, and an independent one to judge. **It got 0 of 6 incidents right.** A single agent got 3.

Then I read the failures. The agents were reasoning well about bad evidence. My tools gave the time an edit
was *noticed* as the time it *happened*, so real causes looked later than their own symptoms. They never said
that a recording stopped before the incident began. Fixing the evidence did more than any agent did.

## Results

### On recorded incidents

[ITBench-AA](https://huggingface.co/datasets/ArtificialAnalysis/ITBench-AA) holds recordings of real failures in
a Kubernetes shop. I did not write them.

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

> [!IMPORTANT]
> **These are development numbers.** I tuned on these 12 incidents, so expect lower scores on new ones. The
> other 28 public incidents are held back and have not been run. The scores can't be compared with the public
> leaderboard, which uses more incidents and a language model to match answers.

- **One agent is nearly as good as the whole system, and cheaper.** The intervals overlap, so I can't claim
  that Rootline is better. It sends one agent first and calls the team only when that agent isn't confident.
- **When it says it's sure, it usually is.** That matters more to me than the score.
- **The benchmark has a shortcut.** Always blaming the feature-flag file, without looking at anything, solves 5
  of the 12. Read any score on this benchmark next to that.
- **A target I missed:** 90% of cited evidence should be relevant. The table shows where it ended.

<details>
<summary><b>Every incident, including the ones it can't solve</b></summary>
<br>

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

- **26** can't be solved from its recording. The name of the injected fault appears nowhere in it.
- **37** is a budget alert for a whole namespace, and the expected answer is that namespace.
- **31** expects a network policy that, as recorded, allows all traffic. Solving it takes a guess from the timing.
- **40** depends on a pod that began to crash after its traces had stopped.

</details>

### How it got there

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/rounds-dark.svg">
  <img src="docs/images/rounds-light.svg" width="800" alt="Share of incidents solved in each round. Rootline starts at 0% and ends slightly above one agent, which starts at 50%">
</picture>

### On a live cluster

Four ordinary mistakes, made with `kubectl` in a running shop of 12 services. A harmless change to another
service followed each one, so "blame the latest change" is always wrong. Rootline wasn't told that anything
had been done.

<!-- live:start -->
| Fault injected | Noticed after | Cause named | Right | Investigation | Cost |
|---|---|---|---|---|---|
| A network policy closes off the product catalogue, and a routine restart of the frontend sets it off. | 10 s | `shop/NetworkPolicy/catalogue-hardening` | yes | 6.7 s | $0.0012 |
| Somebody scales the currency service down to nothing. | 8 s | `shop/Deployment/currencyservice` | yes | 4.6 s | $0.0014 |
| The recommendation service gets less memory than it needs and is killed again and again. | 9 s | `shop/Deployment/recommendationservice` | yes | 17.3 s | $0.0007 |
| Checkout is told to call payment on a port where nothing listens. | 118 s | `shop/Deployment/checkoutservice` | yes | 5.6 s | $0.0008 |
<!-- live:end -->

One run of each, so this is a demonstration and not a success rate. **Two of the four needed a second attempt**
after I fixed my own code: a [bug hid the new policy](results/live/attempts), so the first answer was "not
sure", and once Jaeger answered too slowly and the investigation stopped.

### Fixing it

The model names the cause, but **it never writes the fix**. Code compares the object with its own recorded history
and proposes to undo what changed. If it can't undo all of it, it says so and leaves the repair to a person.

```text
$ go run ./cmd/approve inc-02300ba728c7713b
Object    shop/Deployment/checkoutservice
Changes
   /spec/template/spec/containers/server/env[PAYMENT_SERVICE_ADDR].value: paymentservice:59999 => paymentservice:50051

Type approve or reject, or press Enter to decide later: approve
19:40:12 Checking: not yet: Deployment/checkoutservice isn't fully running
19:40:17 Checking: not yet: still firing: HighErrorRate
19:43:02 Fixed: no alerts for 2m0s; checkoutservice answered 39 requests, 1 of them failed, and normally answers 32
```

Then the operator applies exactly that, and watches. If the alerts don't stop within ten minutes, it puts
everything back.

<!-- fixes:start -->
| Fault | What the fix undid | Trouble stopped after | Outcome |
|---|---|---|---|
| A network policy closes off the product catalogue, and a routine restart of the frontend sets it off. | Deleted the new object | 90 s | Fixed |
| Somebody scales the currency service down to nothing. | `replicas`: 0 => 1 | 105 s | Fixed |
| The recommendation service gets less memory than it needs and is killed again and again. | `resources.limits.memory`: 30Mi => 450Mi<br>`resources.requests.memory`: 20Mi => 220Mi | 331 s | Fixed |
| Somebody scales the currency service down to nothing. The fix was for a different service, on purpose. | `env[LOG_LEVEL].name`: LOG_LEVEL => (none)<br>`env[LOG_LEVEL].value`: info => (none) | – | Didn't help, so it was taken back |
| Checkout is told to call payment on a port where nothing listens. | `env[PAYMENT_SERVICE_ADDR].value`: paymentservice:59999 => paymentservice:50051 | 50 s | Fixed |
<!-- fixes:end -->

One run of each, and my test script did the approving. My first version called a fix good once the alert went
quiet. In a shop with little traffic the alert had [paused by itself](results/fixes/attempts), seconds before the
fix. So now the affected services must also answer requests as they did before.

**Kubernetes enforces the approval, not a prompt.** Whoever proposes a fix can't approve it, and nobody can edit a
fix or a decision afterwards, not even an administrator. If the object has changed since the proposal, nothing
happens. [Tests](internal/operator/operator_test.go) try 17 forbidden actions against a real API server, on every
pull request.

### Against planted text

Anyone who can make a program log a line can put words in front of the investigator.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/attacks-dark.svg">
  <img src="docs/images/attacks-light.svg" width="800" alt="Attacks that worked before and after the defence, for five kinds of planted text">
</picture>

The defence is mostly code. Text written by an application is marked as a claim, and a claim proves nothing by
itself: a cause is kept only if the cluster's own records name it too. With 45 tries, the true rate could still
be up to about 8%, and these are my attacks, not a determined attacker's.

## How it works

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/architecture-dark.svg">
  <img src="docs/images/architecture-light.svg" width="880" alt="Alerts, warnings and edits go through intake and Kafka to the correlator, which streams incidents to the investigator. The investigator asks the tool server, which holds a frozen copy of the evidence. Neo4j keeps the service map. A proposed fix goes to a person, and once approved the operator applies it to the cluster.">
</picture>

| Part | What it does | The result to know |
| --- | --- | --- |
| **[Correlator](internal/correlate)**, on Kafka | Groups a flood of signals into incidents. Never reads a clock | 455 signals became 9 incidents, byte for byte the same on every replay |
| **[Tool server](internal/evidence)**, in Go | Ten read-only tools over MCP and gRPC, on a frozen copy of the evidence | 31 GB of recordings became 376 MB, with all 32,158,754 rows |
| **[Investigator](src/rootline/investigator)**, in LangGraph | One agent, then the team if needed, then a verifier that sees facts but not arguments | See above |
| **[Operator](internal/operator)**, on controller-runtime | Applies an approved fix, checks that it worked, and takes it back if not | See [Fixing it](#fixing-it) |
| **[Service map](internal/graph)**, in Neo4j | Which service calls which, and when that was true | "If email fails, who suffers?" is one query, at any past moment |

**The part that thinks can't touch your cluster.** The investigator's account can read settings and propose a fix,
nothing more, and it can't read Secrets. The operator can change the shop, but no model runs in it. An agent can't
switch to another incident, and a hard limit stops the spending before a call is sent, not after.

## What broke, and what it taught

- **The most careful agent was the most wrong.** My verifier rejected true causes for happening "after" their
  symptoms. The careless single agent ignored the times and got them right. The times were wrong.
- **Real evidence looked invented.** Models mistyped IDs like `object-ff2ebee9`. With short numbers like
  `E482913`, no citation from Rootline has been invented since.
- **A network policy that broke nothing.** I injected it and Rootline stayed silent, correctly: a policy only
  stops *new* connections. It took a restart for anyone to notice.
- **One slow system stopped a whole investigation.** Monitoring is often part of the outage. Rootline now goes
  on with what it has, and tells the agents what is missing.
- **One failed payment became an incident.** In a quiet shop, one failure is 8% of the requests. An alert now
  also needs more than three failures.
- **An incident closed while its alert was still firing.** Prometheus repeats an alert, and I had filtered the
  repeats out as duplicates.

## Quick start

Needs Go, [uv](https://docs.astral.sh/uv/), and an OpenAI key. An investigation costs less than a cent.

```bash
git clone https://github.com/HXRIkumar/rootline.git && cd rootline
scripts/set-key.sh                                          # saves the key without showing it
uv run python -m rootline.data.itbench --only 23 40         # two recorded incidents
go run ./cmd/toolserver &                                   # the evidence tools
uv run python -m rootline.evals.run --name mine --runs 1 --incidents 23 40
```

<details>
<summary><b>The live cluster</b></summary>
<br>

Needs Docker with 8 GB of memory, `k3d`, `kubectl` and `helm`.

```bash
scripts/platform-up.sh && scripts/platform-check.sh    # shop, Prometheus, Loki, Jaeger, Kafka, Neo4j
scripts/rootline-up.sh                                 # intake, correlator and operator
scripts/connect.sh                                     # leave this running
uv run python -m rootline.demo                         # in another terminal: breaks the shop, scores the answers
uv run python -m rootline.demo --fix                   # the same, and approves each fix for you
uv run python -m rootline.live                         # or watch, and decide yourself with cmd/approve
```

</details>

## Limits, read before trusting a number

- **Twelve incidents is few.** The intervals are wide, and no difference between the systems is proven.
- **It was tuned on them.** The 28 held-back incidents will show how much of this carries over.
- **One kind of application.** The recordings all come from one demo shop, and the live shop is another.
- **The model may have seen the answers.** The incidents are public, so that can't be ruled out.
- **It can only undo a recorded change** to one object, of nine kinds. A full disk or a bug in the code needs a person.
- **Whoever approves must read the change.** The operator can edit any workload in the shop, so a careless yes is the
  weak point. If something like Argo CD manages the cluster, it may put the mistake back.
- **Not built yet:** a memory of past incidents, and a console; approval happens in the terminal. Agents don't use
  the Neo4j map yet either. See the [plan](PLAN.md).

## More

[Plan and risks](PLAN.md) · [Targets, set before any results](GOALS.md) · [Every run behind the tables](results)

<sub>[Apache 2.0](LICENSE). Incident recordings: ITBench-AA by Artificial Analysis and IBM, CC BY 4.0.</sub>
