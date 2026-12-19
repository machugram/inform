# ADR-009: Vendor-Neutral `ICAP` Benchmark IR and 6-Pillar Non-Compensatory Scoring

| Field | Value |
| :--- | :--- |
| **ADR ID** | ADR-009 |
| **Status** | Accepted |
| **Date** | 2026-12-09 |
| **Scope** | Cross-planner evaluation standard (`benchmarks/icap/`, `ICAP`) |
| **Related** | [RFC-0004 (`ICAP` Standard)](../rfcs/RFC-0004-icap-benchmark-standard.md) · [`benchmarks/icap/README.md`](../../benchmarks/icap/README.md) · [`benchmarks/icap/scorer.py`](../../benchmarks/icap/scorer.py) |

## Context

Benchmarking inference capacity planners purely in `inform`'s own manifest format or using cherry-picked mean throughput errors creates credibility problems: external local tools (`llmfit`) and datacenter simulators/configurators (`Vidur`, NVIDIA `AIConfigurator`, Google TPU planners, or frontier LLM planning agents) cannot participate fairly without adopting `inform` YAML, while mean `tok/s` averages mask catastrophic OOMs, macOS swap cliffs, or 4x GPU over-provisioning.

## Decision

Establish **`ICAP`** (*Inference Capacity & Placement*, `icap/v1`) as an open, vendor-neutral benchmark suite and reference scorer with:
1. **Format-Neutral JSON Schemas:** Formal Draft 2020-12 `ProblemInstance` and `PlanSubmission` schemas supporting Apple Silicon, NVIDIA (including `GB200 NVL72`), AMD, Google Cloud TPU (`v5p`/`v6e`), and CPU hosts.
2. **MLCommons-Style Tracks & Divisions:** `A_local`, `B_cluster`, `C_enterprise` × `Closed-ZS`, `Closed-Cal` (60/40 unseen split), `Open`.
3. **Six-Pillar Non-Compensatory Scoring:** Safety & feasibility (`5x` asymmetric OOM FNR penalty), scale-robust fidelity (`sMAPE`, `MALRE`, `P90`, cliff `F1`), empirical **Oracle Cost Regret**, uncertainty interval calibration (`ECR`, Winkler `NWIS`), 3-axis OOD generalization, and operational fidelity (emitted artifact executability, bit determinism, zero egress, runtime p95).
4. **Thin Decoupled Adapters (`evals/adapters/`):** Adapters translate native outputs cleanly without altering solver math.

## Alternatives Considered

| Option | Credibility Across Ecosystem | Anti-Gaming Rigor | Maintenance | Verdict |
| :--- | :--- | :--- | :--- | :--- |
| **Vendor-neutral `ICAP` IR + 6-pillar Pareto scorer** | High — any tool can submit via thin adapter | Scores OOMs, intervals, OOD splits, and Oracle Cost Regret | Pure JSON Schema + stdlib Python scorer | **Chosen** |
| **Composite weighted score in `inform` YAML format** | Low — vendor lock-in & easily gamed weights | Can mask OOMs or over-provisioning | Lower initially | Rejected |

## Consequences

### Positive
- Places `inform` as one reproducible competitor alongside `llmfit`, `Vidur`, `AIConfigurator`, TPU planners, and LLM agents rather than writing self-serving benchmarks.
- `pkg/emit` emits `icap-submission.json` (`icap/v1`) directly on `inform plan --emit`.

### Negative / Trade-offs
- Maintaining cross-vendor oracle sweeps (especially across `GB200` and Cloud TPU pods) requires external hardware partnerships tracked toward `M4` (`v1.0`).

## Verification / Code References
- Specification: [`docs/rfcs/RFC-0004-icap-benchmark-standard.md`](../rfcs/RFC-0004-icap-benchmark-standard.md)
- Reference scorer & schemas: [`benchmarks/icap/scorer.py`](../../benchmarks/icap/scorer.py), [`schemas/`](../../benchmarks/icap/schemas/submission.schema.json)
- Go adapters & emitter: [`evals/adapters/`](../../evals/adapters/inform_adapter.go), [`pkg/emit/emit.go`](../../pkg/emit/emit.go) (`RenderICAPSubmission`)
