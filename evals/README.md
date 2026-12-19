# `inform` Evaluation Suite

This directory holds the empirical evaluation catalog and execution runbooks specified in [RFC-0002: Empirical Evaluation Suite & Accuracy Gates](../docs/rfcs/RFC-0002-evaluation-and-accuracy-gates.md).

## Contents

- [`scenarios.yaml`](scenarios.yaml) — Machine-readable catalog of all 22 scenarios (`EVAL-DEV-01`..`EVAL-DEV-10` for personal machines and edge silicon, and `EVAL-ORG-01`..`EVAL-ORG-12` for organizational clusters, governance, and TCO).
- [`adapters/`](adapters/) — Normalized prediction adapters:
  - `inform_adapter.go` — `PlanResult` / `plan.lock.json` / `inform local --json` → `PredictionRecord`
  - `llmfit_adapter.go` — pinned `llmfit recommend --json` → `PredictionRecord` (parse-only; does not alter llmfit math)

## Running Evals (Target CLI Workflows)

### 1. Offline PR Gate (`L0`–`L2`, CPU-Only)
Runs analytical math property tests, golden manifest determinism (`examples/local-workstation/` and `examples/sovereign-regulated/`), zero-egress sandbox checks, redaction leak scans, and GateList / waiver conformance:

```bash
go test ./pkg/... ./evals/...
inform verify --strict -f examples/sovereign-regulated/inform.yaml
```

### 2. Track 1: Local Workstation Empirical Ground Truth (`L3`)
Requires at least one local runtime (`mlx_lm`, `llama-bench`/`llama-server`, or `ollama`) with cached GGUF/MLX weights:

```bash
# Execute Track 1 scenarios on the local machine against empirical runtime telemetry
inform eval run --suite evals/scenarios.yaml --track personal_dev --out evals/reports/
```

Every `EVAL-DEV-*` run executes inside a zero-network environment, captures `predicted_*` vs. `actual_*` memory, swap, decode `tok/s`, and `TTFT`, and verifies all non-compensatory accuracy and latency gates (OOM FNR, Memory MAPE, Decode MAPE, cliff detection, runnable commands, and CLI p95 latency).

### 3. Track 2: Cluster Replay & Closed-Loop Calibration (`L4`)
Requires multi-GPU / multi-node H200 or L40S nodes with `vllm bench serve` / `guidellm`:

```bash
# Run Day-0 replay, validate SLO safety rate >= 95%, and verify <10% held-out NNLS residual
inform eval run --suite evals/scenarios.yaml --track org_infra --out evals/reports/
```

For cross-tool external comparisons using vendor-neutral `ProblemInstance` / `PlanSubmission` schemas, use [`benchmarks/icap/`](../benchmarks/icap/README.md).
