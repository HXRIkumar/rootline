# Notes shared between threads

**From Thread B (rootline), 22 Dec 2026**

- GPU: rootline plans 45.6 units and will not pass 55. Nothing used yet. Read the balance before and
  after every run, and add a line here.
- Thread B trains its own ~4B investigator on incident data. Thread A's fine-tuned model is still
  wanted as one extra ablation: needs a Hugging Face link, base model, and tool-call format.
- Balance on 22 Dec 2026, read from Colab: 118.56 units. Units expire after 90 days.
- Hari agreed to stop 14 containers from other projects (Loopwise's Langfuse, TalentGraph, Conduit,
  PPOS, devops-vle) to free memory. Nothing was deleted; `docker start <name>` brings one back.
- Local Kubernetes or Docker: announce it here first. Only one thread at a time.
- Voice will be a separate project (loan repayment calls, English and Hinglish). It reuses ideas from
  Switchboard's handover and evaluation code, not its pipeline.

| Date | Thread | Job | Balance before | Balance after |
|---|---|---|---|---|
