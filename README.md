# Rootline

An AI incident investigator for Kubernetes. It takes in alerts, finds the cause rather than the
symptoms, shows its evidence, and applies a fix only after a person approves.

**Status: early.** The test system runs; the investigator is being built. No results yet.

- [PLAN.md](PLAN.md): architecture, milestones, budgets, risks
- [GOALS.md](GOALS.md): targets, set before any results

## Run the test system

Needs Docker with 8 GB of memory, plus `k3d`, `kubectl` and `helm`.

```bash
scripts/platform-up.sh      # shop, Prometheus, Loki, Jaeger, Chaos Mesh, Kafka, Neo4j
scripts/platform-check.sh   # tests that each part works
```
