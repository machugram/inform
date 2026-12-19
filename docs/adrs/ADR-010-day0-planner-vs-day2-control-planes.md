# ADR-010: Day-0/Day-1 Offline Capacity Compiler vs. Day-2 Runtime Control Planes

| Field | Value |
| :--- | :--- |
| **ADR ID** | ADR-010 |
| **Status** | Accepted |
| **Date** | 2026-12-10 |
| **Scope** | Day-0/Day-1 planning & manifest emission (`pkg/solver`, `pkg/emit`) vs. Day-2 cluster orchestration (e.g. AIBrix [`arXiv:2504.03648`](https://arxiv.org/pdf/2504.03648)) |
| **Related** | [System Architecture](../architecture.md) · [Provisioning Edge Cases](../provisioning-edge-cases.md) · [`pkg/emit/emit.go`](../../pkg/emit/emit.go) |

## Context

Cloud-native inference control planes such as AIBrix (`arXiv:2504.03648`), SGLang Router, and `llm-d` solve **Day-2 runtime concerns**: prefix-aware and LoRA-aware request routing, distributed KV offloading, live queue/KV-driven pod autoscaling (`PodAutoscaler`), multi-role disaggregated orchestration (`StormService`), and GPU runtime health diagnostics. Conversely, teams need pre-procurement capacity planning, CapEx/OpEx TCO, air-gapped governance/waivers, local workstation sizing, and deterministic CI lockfiles (**Day-0 / Day-1**) before clusters or workloads exist. Trying to turn `inform` into a live Kubernetes controller would destroy `Zero-Egress Default` and determinism; ignoring how Day-2 gateways work would emit naive `Deployment` configs and over-optimistic cache hit assumptions.

## Decision

Keep `inform` strictly a **Day-0 / Day-1 offline deterministic compiler and CI gate**, while modeling Day-2 runtime dependencies explicitly and emitting downstream control-plane primitives:
1. **Prefix-Aware Routing Realism (`caching.routing`):** Multi-replica cluster placements (`R_active > 1` with `rho_eff >= 0.25`) require prefix-aware routing (`PREFIX_ROUTING_REQUIRED`, `routing.strategy: "prefix_aware"`). When `caching.routing: round_robin` is declared explicitly, `pkg/solver` attenuates effective prefix hit rate (`rho_eff / R_active`) and emits `ROUND_ROBIN_CACHE_DILUTION`.
2. **AIBrix Companion CRDs (`pkg/emit`):** For cluster targets (`environment != local_workstation`, non-CPU-only), `WriteArtifactsWithFleet` emits:
   - `aibrix-podautoscaler.yaml` (`autoscaling.aibrix.ai/v1alpha1` `PodAutoscaler` using `scalingStrategy: APA`, `minReplicas = replicas_active`, `maxReplicas = replicas_ha_total`, `gpu_cache_usage_perc: "0.85"`, and waiting-queue target derived from `target_batch_size`).
   - `aibrix-stormservice.yaml` (`orchestration.aibrix.ai/v1alpha1` `StormService`) with role-isolated `prefill`/`decode` (or gang `worker`) `RoleSets` for `disaggregated_pd` and multi-node deployments.
3. **Hard Runtime Guards in Helm Values:** Automatically inject `shmSizeGi: 16` (`gpus_per_replica > 1`), `startupProbe` sized from `cold_start_s`, `HF_HUB_OFFLINE` / `TRANSFORMERS_OFFLINE` (`air_gapped: true`), `NCCL_IB_DISABLE: "0"` (RDMA), `podDisruptionBudget`, and `topologySpreadConstraints`.

## Alternatives Considered

| Option | Separation of Concerns | Day-1 Deployability | Deterministic Air-Gapped CI | Verdict |
| :--- | :--- | :--- | :--- | :--- |
| **Offline compiler emitting Helm + AIBrix CRDs (`v0.1`)** | Clean (`inform` never mutates pods) | High — ready for K8s + AIBrix | 100% zero-egress & RFC 8785 | **Chosen** |
| **Emit raw flat key-value YAML only** | High | Low — breaks on `/dev/shm`, cold-start, P/D & prefix routing | 100% | Rejected |
| **Embed live K8s reconciler in `inform`** | Conflicted | Couples Day-0 sizing to cluster RBAC | Violates offline CI boundary | Rejected |

## Consequences

### Positive
- Eliminates Day-0 -> Day-2 drift: SLO replica bounds, `target_batch_size` KV saturation guards, and P/D splits flow directly into `PodAutoscaler` and `StormService` specs.
- Prevents false prefix-cache savings under round-robin Kubernetes Services.

### Negative / Trade-offs
- Heterogeneous per-workload GPU mixing (e.g. H200 prefill + L40S decode across distinct pools) remains a future `v0.3+` multi-pool solver enhancement.

## Verification / Code References
- Prefix routing & P/D crossover: [`pkg/solver/solver.go`](../../pkg/solver/solver.go), [`TestPrefixRoutingGuardrailAndDisaggPDCrossover`](../../pkg/solver/provisioning_edge_cases_test.go)
- Helm & AIBrix emitters: [`pkg/emit/emit.go`](../../pkg/emit/emit.go), [`TestWriteArtifactsWithFleetK8sAIBrixChainsAndNoClobber`](../../pkg/emit/emit_test.go)
