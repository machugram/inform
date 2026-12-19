# `ICAP` (v1.0)

*Inference Capacity & Placement* — open, vendor-neutral benchmark suite and reference scorer for AI inference capacity, placement, topology, and governance planners, specified in [RFC-0004](../../docs/rfcs/RFC-0004-icap-benchmark-standard.md).

## Contents

- [`schemas/problem.schema.json`](schemas/problem.schema.json) — Draft 2020-12 JSON Schema for vendor-neutral `ProblemInstance` definitions (Apple Silicon, NVIDIA, AMD, Google Cloud TPU, CPU).
- [`schemas/submission.schema.json`](schemas/submission.schema.json) — Draft 2020-12 JSON Schema for `PlanSubmission` outputs from any planner or adapter.
- [`scorer.py`](scorer.py) — Reference Python 3 stdlib scorer computing all 6 pillars (Safety, Fidelity, Oracle Cost Regret, Uncertainty Calibration, OOD Generalization, Operational Fidelity).
- [`fixtures/`](fixtures/) — Sample ground truth and submission fixtures (`ground_truth.sample.json`, `submission.sample.json`, `submission.llmfit.sample.json`).

## Tracks & Divisions

- **Tracks:** `A_local` (Personal & Edge Silicon) · `B_cluster` (Multi-GPU / Multi-Node / TPU Serving) · `C_enterprise` (Joint Fleet Bin-Packing, HA, OPA Governance & TCO)
- **Divisions:** `closed_zs` (Zero-Shot) · `closed_cal` (60% Calibration Pack / 40% Held-Out) · `open` (External Simulators, Surrogates, or LLM Agents)

## Quickstart

Score one tool:

```bash
python3 benchmarks/icap/scorer.py \
  --ground-truth benchmarks/icap/fixtures/ground_truth.sample.json \
  --submission benchmarks/icap/fixtures/submission.sample.json
```

Compare **inform vs llmfit** (or any adapters) side-by-side — same ground truth, one markdown table:

```bash
python3 benchmarks/icap/scorer.py \
  --ground-truth benchmarks/icap/fixtures/ground_truth.sample.json \
  --submission benchmarks/icap/fixtures/submission.sample.json \
  --submission benchmarks/icap/fixtures/submission.llmfit.sample.json \
  --format table
```

Repeat `--submission` for Vidur / AIConfigurator / agent adapters once you have PlanSubmission JSON. Eval adapters that produce those records live under [`evals/adapters/`](../../evals/adapters/).
