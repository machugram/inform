# ADR-006: Stage B Joint Bin-Packing — Deterministic Greedy Default with Exact Fallback

| Field | Value |
| :--- | :--- |
| **ADR ID** | ADR-006 |
| **Status** | Accepted (Greedy + Bounded Backtracking in `v0.1`; Optional MILP for `>12` Workloads in `v0.3+`) |
| **Date** | 2026-12-09 |
| **Scope** | Multi-workload fleet allocation (`pkg/solver`) |
| **Related** | [System Architecture](../architecture.md) · [`pkg/solver/solver.go`](../../pkg/solver/solver.go) · [`pkg/solver/dag.go`](../../pkg/solver/dag.go) |

## Context

Sizing workloads independently hides cluster oversubscription when multiple profiles and compound DAGs share a finite zone pool. Conversely, solving global multi-pool bin-packing as a Mixed Integer Linear Program (MILP) pulls in heavy native/CGO solver libraries (violating `CGO_ENABLED=0`) and risks non-deterministic tie-breaking or slow tail solve times on interactive requests.

## Decision

Split the solver into two deterministic stages:
1. **Stage A (Per-Workload Physics & Scoring):** Enumerate and rank feasible candidates per workload profile (`sortRecommendations`).
2. **Stage B (Deterministic Greedy + Bounded Multi-Pool Backtracking + Hardened DAGs):** Allocate workloads in canonical declaration order across matching isolation-zone pools (`dedicated` vs. `zone_shared`, respecting `require_dedicated_mig_or_node`), pack multi-stage DAG stages cleanly (marking infeasible stages with `STAGE_INFEASIBLE`/`STAGE_POLICY_BLOCKED`), and run bounded multi-pool backtracking (up to 12 `lowest_cost` workloads) whenever greedy assignment overflows a scarce pool.
3. Reserve **optional full MILP packing (`v0.3+`)** strictly for massive fleets exceeding bounded backtracking bounds (`>12` coupled workloads).

## Alternatives Considered

| Option | Solve Latency | `CGO_ENABLED=0` & Determinism | Optimality on Tight Fleets | Verdict |
| :--- | :--- | :--- | :--- | :--- |
| **Deterministic greedy (`v0.1–v0.2`) + optional exact (`v0.3+`)** | `< 1 ms` | 100% pure Go & bit-identical | Optimal on standard zones; explicit deficit on contention | **Chosen** |
| **External MILP solver (`HiGHS`/`CBC`)** | Variable | Breaks `CGO_ENABLED=0` or adds binary deps | Global optimum | Rejected for core |
| **Per-workload independent sizing (no Stage B)** | `< 1 ms` | Trivial | Hides multi-workload cluster OOMs / shortages | Rejected |

## Consequences

### Positive
- Keeps the entire sovereign 3-profile + 4-stage DAG solve at `~2.8 ms/op` with bit-identical RFC 8785 digests, while preventing false `FLEET_CAPACITY_EXCEEDED` starvation on small-to-medium heterogeneous clusters.
- Guarantees `verify --strict` catches aggregate fleet oversubscription and `chain.fits_slo == false` before hardware procurement.

### Negative / Trade-offs
- For massive clusters with `>12` coupled `lowest_cost` workloads competing across multiple zone pools, greedy packing falls back to explicit deficit reporting rather than exponential search.
- **Revisit trigger (`v0.3+`):** Add optional exact branch-and-bound / MILP when `>12` coupled workloads contend in one zone.

## Verification / Code References
- Stage B implementation: [`Solve` Stage B](../../pkg/solver/solver.go) & [`solveChains`](../../pkg/solver/dag.go)
- Tests: [`TestJointFleetOversubscriptionDetected`](../../pkg/solver/solver_test.go), [`TestStageBMultiPoolBacktrackingPreventsStarvation`](../../pkg/solver/provisioning_edge_cases_test.go), [`TestZoneSharedPackingVsRequireDedicatedMIGOrNode`](../../pkg/solver/provisioning_edge_cases_test.go)
