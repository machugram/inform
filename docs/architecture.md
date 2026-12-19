# `inform` System Architecture Specification

| Document Control | Value |
| :--- | :--- |
| **Architecture Baseline** | `v1.2` (`inform.io/v1alpha1`) |
| **Status** | Hardened `v0.1` Architecture & Provisioning Baseline |
| **Runtime Footprint** | Single Static Go Binary (`CGO_ENABLED=0`, `6.6 MB`, zero external runtime deps) + Go Packages |
| **Primary Specifications** | [RFC-0001 (Architecture & Math Spec)](rfcs/RFC-0001-inform-architecture.md) · [RFC-0002 (Empirical Evals & Gates)](rfcs/RFC-0002-evaluation-and-accuracy-gates.md) · [RFC-0003 (Multi-Adapter & RAG Plugins)](rfcs/RFC-0003-multi-adapter-and-rag-plugins.md) · [RFC-0004 (`ICAP`)](rfcs/RFC-0004-icap-benchmark-standard.md) · [Provisioning Edge Cases](provisioning-edge-cases.md) |

---

## 1. System Context (C4 Level 1)

`inform` sits between **infrastructure/hardware discovery** and **serving runtime deployment** as a deterministic, air-gapped planning control point. It replaces ad-hoc sizing spreadsheets, separate workstation heuristics, and manual engine flag derivation with one verifiable pipeline that serves individual developers, platform engineers, InfoSec/FinOps reviewers, and automated CI gates.

```mermaid
flowchart LR
    DEV["Local Developer (Apple Silicon / Workstation GPU)"] -->|"inform ui / local / probe"| INF
    SRE["Platform / SRE Engineer (Kubernetes / Slurm)"] -->|"inform plan / emit"| INF
    SEC["Governance / InfoSec / FinOps"] -->|"policy.yaml, waivers.yaml, economics.yaml"| INF
    CI["CI/CD & ICAP Harness"] -->|"inform verify --strict"| INF

    subgraph INF_BOX["Air-Gapped Planning Boundary"]
        INF["inform Static Binary & Go SDK"]
    end

    INF -->|"Emits"| OUT_DEV["Local Commands (mlx_lm, llama-server, ollama)"]
    INF -->|"Emits"| OUT_DC["Cluster Manifests (Helm, AIBrix PodAutoscaler / StormService, DAG Stages, Day-0 Eval)"]
    INF -->|"Emits"| OUT_AUD["Audit Pack (plan.lock.json, ADR, TCO, ICAP IR)"]

    HOST["Local Host Probes (sysctl, nvidia-smi, rocm-smi)"] -.->|"Read-Only"| INF
    K8S["Live K8s / Slurm API (Opt-In Only)"] -.->|"--source k8s --redact"| INF
    BENCH["External Runners (vllm bench, guidellm, llama-bench)"] -.->|"--calibration JSON"| INF
```

---

## 2. Container & Trust-Boundary Architecture (C4 Level 2)

Every component inside the **Air-Gapped Core Boundary** executes with **zero outbound network I/O** (`Zero-Egress Default`). Network-facing operations (`--source k8s`, offline mirror sync, or benchmark execution) remain strictly external and opt-in.

```mermaid
flowchart TB
    subgraph EXT["External / Explicit Opt-In Boundary (Untrusted / Networked)"]
        EXT_HOST["Host OS Probes (sysctl / nvidia-smi / procfs)"]
        EXT_K8S["Kubernetes / Slurm Control Plane (--source k8s)"]
        EXT_HF["Local HF config.json / Air-Gapped Model Mirror"]
        EXT_BENCH["Telemetry JSON (vllm bench / guidellm / llama-bench)"]
    end

    subgraph CORE["Air-Gapped Static Binary & Go SDK Boundary (CGO_ENABLED=0)"]
        subgraph L1["Layer 1: Ingress, Parsing & Discovery"]
            CLI["cmd/inform (CLI Router)"]
            UI["pkg/ui (Loopback 127.0.0.1 Web Console)"]
            PROJ["pkg/project (inform.yaml Path Resolver)"]
            YAML["pkg/yaml (Zero-Dep YAML Parser)"]
            FLEET["pkg/fleet (Schema, Redactor, ProbeLocal)"]
            WORK["pkg/workload (Profiles, DAG Topo-Sort)"]
        end

        subgraph L2["Layer 2: Offline Truth & Policy"]
            CAT["pkg/catalog (Signed Hardware, Engine & Model Cards + import-hf)"]
            POL["pkg/policy (Uniform GateList, Signed Waivers, OPA v1 Rules)"]
            ECON["pkg/economics (Selector hardware_costs, CapEx/Lease, Baselines)"]
        end

        subgraph L3["Layer 3: Deterministic Analytical Core"]
            STAGE_A["pkg/solver Stage A (Memory, Offload, CPU-Only, MIG, Roofline, MoE, P/D, Routing)"]
            STAGE_B["pkg/solver Stage B (Zone Packing, Multi-Pool Backtrack, Hardened DAG)"]
            TCO["Request-Bounded TCO & Break-Even Calculator"]
        end

        subgraph L4["Layer 4: Audit, Calibration & Emission"]
            CAL["pkg/calibrate (Bounded NNLS Fitter & Profile Loader)"]
            LOCK["pkg/lockfile (RFC 8785 JCS SHA-256 PlanLock)"]
            EMIT["pkg/emit (ADR, Local CLI, Helm, AIBrix CRDs, DAG Stages, Flat Day-0, ICAP)"]
        end
    end

    EXT_HOST -->|"Read-Only Probe"| FLEET
    EXT_K8S -.->|"Opt-In + Redact"| FLEET
    EXT_HF -->|"Offline File"| CAT
    EXT_BENCH -->|"Measured Telemetry"| CAL

    CLI --> PROJ --> YAML
    CLI --> UI
    UI --> FLEET & CAT & STAGE_A & EMIT
    YAML --> FLEET & WORK & POL & ECON
    FLEET & WORK & CAT & POL --> STAGE_A
    CAL -->|"Fitted kappa Multipliers"| STAGE_A
    STAGE_A --> STAGE_B
    ECON --> TCO
    STAGE_B --> TCO --> LOCK --> EMIT
```

### Trust Boundaries & Security Controls

| Boundary Crossing | Control Mechanism | Guarantee |
| :--- | :--- | :--- |
| **External Network -> Core** | Fail-closed `Zero-Egress Default` (`allow_outbound: false`) | Core planning (`ui`, `local`, `plan`, `verify`, `calibrate`, `emit`) performs zero network syscalls. |
| **Local Browser -> `pkg/ui`** | Loopback-only HTTP bind (`127.0.0.1` / `::1`) | Refuses non-loopback addresses (`0.0.0.0`); serves embedded static assets with `Cache-Control: no-store`. |
| **Live Cluster -> `pkg/fleet`** | `inform probe --source k8s --redact` | Strips hostnames, IPs, cluster IDs, and non-allowlisted labels; hashes zone names to `zone-N`. |
| **Model Onboarding -> `pkg/catalog`** | `inform catalog import-hf` + SHA-256 / SBOM gates | Parses `config.json` offline; `policy.yaml` blocks unpinned weights under `--strict`. |
| **Exceptions -> `pkg/policy`** | `waivers.yaml` (`PolicyWaiverSet`) | Every waiver is scoped to `(rule_id, workload_id, model_id)` with mandatory `expires_at` and signature fields. |
| **Solver -> CI Gate** | `selected_plan_status` vs. `candidate_audit` | Rejected alternatives are audited without causing false-positive CI failures on clean plans. |
| **Lockfile -> Auditors** | RFC 8785 JCS Canonical JSON (`pkg/lockfile`) | Excludes wall-clock `generated_at` and `signature`; identical inputs produce bit-identical SHA-256 digests. |

---

## 3. Component & Solver Pipeline Decomposition (C4 Level 3)

The planning core separates **Stage A (per-workload physics and candidate scoring)** from **Stage B (joint multi-workload fleet capacity and DAG convergence)** so multi-workload oversubscription is never hidden by independent per-profile passes.

```mermaid
flowchart LR
    F1["1. Zone & Native Context Filter (max_position_embeddings >= max_context_len)"] --> F2["2. Candidate Enumeration (CPU-Only / MIG / GPUs x Engine x D_attn,T,P,E)"]
    F2 --> F3["3. Early Policy Gate (GateList + RequireEvalGateBelowFP8 + OPA + Waivers)"]
    F3 --> F4["4. Memory, Unified Ceiling & Offload (alpha_gpu, moe_expert_offload, B_max)"]
    F4 --> F5["5. Prefill/Decode Roofline, PP/TP/EP Collectives & Kingman Queueing"]
    F5 --> F6["6. Prefix Routing Guardrail, Disagg P/D Crossover & 0.85 B_max"]
    F6 --> F7["7. Deterministic Rank & selection_policy (lowest_cost | per_model_compare)"]
    F7 --> B1["8. Stage B: Zone Packing, Backtracking Fallback & Hardened DAG Chains"]
    B1 --> B2["9. Request-Bounded TCO (lambda_cap) -> fleet_allocation_summary"]
```

### Go Package Architecture & Interface Contracts

| Package | Responsibility | Primary Inputs | Primary Outputs | Enforced Invariants / Failure Modes |
| :--- | :--- | :--- | :--- | :--- |
| `cmd/inform` | CLI (`ui`, `local`, `probe`, `plan`, `verify`, `catalog`, `calibrate`) | CLI flags (`--calibration`, `--catalog-models`), `inform.yaml` | Exit code, stdout summary, loopback UI, `plan.lock.json`, `out/` | `--strict` exits non-zero on `selected_waiver_count > 0`, `!fits_in_fleet`, `!chain.fits_slo`, or `0` recs. |
| `pkg/ui` | Embedded loopback-only local web console (`net/http`) | `GET /api/{health,probe,catalog}`, `POST /api/local` | Interactive local hardware/model/cliff UI + run commands | Rejects non-loopback binds (`127.0.0.1` / `::1` only); zero external asset calls. |
| `pkg/yaml` | Zero-dependency YAML parser & JSON-tag struct decoder | Raw YAML bytes | Typed Go structs | Deterministic parsing; handles nested flow maps and block scalars. |
| `pkg/project` | Root `InformProject` loader (`inform.yaml`) | File path | Resolved manifest, calibration, and overlay paths | Resolves paths relative to project root; keeps policy/economics/calibration optional. |
| `pkg/fleet` | Fleet schema, domain derivation, redaction & `ProbeLocal()` | `fleet.yaml` or OS probes | Validated `Fleet` | Rejects simultaneous `nodes` + `nodes_by_domain`; requires `intra_node.domain_size >= 1` for multi-GPU. |
| `pkg/catalog` | Offline hardware/engine/model cards + `ImportHFConfig` / overlay loader | `AcceleratorSelector`, `config.json`, overlay JSON | `AcceleratorSpec`, `ModelSpec`, `EnginePrior` | `ImportHFConfig` handles `top_k_experts`, `n_shared_experts`, `tie_word_embeddings`; `MergeModels` updates catalog SHA-256. |
| `pkg/workload` | Traffic/resilience inheritance, `caching.routing` & DAG validation | `workload.yaml` | Effective profiles & acyclic DAGs | Rejects duplicate IDs, out-of-range bounds, `input_p95 + output_p95 > max_context_len`, and DAG cycles. |
| `pkg/policy` | Declarative `GateList`, expiring waivers & OPA v1 rules | `CandidateInput`, `GovernancePolicy`, `PolicyWaiverSet` | `Verdict` (`PASS`, `WAIVER_REQUIRED`, `FAIL`, `WaiverUsed`) | `deny` overrides all; `require_eval_gate_below_fp8` enforced; expired/unsigned waivers rejected. |
| `pkg/economics` | Selector pricing matcher, CapEx annuity, lease (`node_hourly_rate`) & baselines | `economics.yaml`, `NodePool` | `MonthlyNodeCost`, `BlendedAPICostPer1M` | Ambiguous `hardware_costs` ties & negative CapEx/lease values fail validation; all `*_pct` strictly `0..100`. |
| `pkg/solver` | Stage A physics/CPU-only/MIG/offload/P-D/routing + Stage B backtracking & DAGs | `SolveRequest` (w/ `Calibration`) | `PlanResult` (`Recommendations`, `ChainRecommendations`, `FleetAllocation`, `CandidateAudit`) | Carries `max_context_len`; prevents multi-pool starvation via Stage B backtracking; fails infeasible DAG stages cleanly (`STAGE_INFEASIBLE` / `STAGE_POLICY_BLOCKED`). |
| `pkg/calibrate` | Bounded NNLS fitter & profile loader (`chip\|engine\|arch`) | `Sample[]` telemetry JSON | `CalibMultipliers` ($\kappa \in [0.5, 2.5]^4$, p95 residual) | Fails on 0 valid samples (`measured_ms > 0`); `FitByProfile` & `LoadProfiles` power `--calibration`. |
| `pkg/lockfile` | RFC 8785 JCS canonicalization & SHA-256 lockfile builder | `InputsSummary`, `PlanResult` | `PlanLock` JSON | Excludes `generated_at` and signature from `deterministic_digest_sha256`. |
| `pkg/emit` | Multi-target emitters (local CLI, Helm, AIBrix CRDs, DAG stages, flat Day-0, `ICAP`) | `PlanLock` / `Fleet` / `Recommendation` | `*-values.yaml`, `aibrix-{podautoscaler,stormservice}.yaml`, `chains/*`, `day0-acceptance-bench.yaml`, `adr-plan.md`, `icap-submission.json` | Emits exact `max_context_len`, valid engine dtypes/flags, `shmSizeGi: 16`, `startupProbe`, `HF_HUB_OFFLINE`, and unique `per_model_compare` filenames. |

---

## 4. Runtime Execution Sequences

The diagram below shows how the same core engine serves three distinct operational workflows without diverging math paths:

```mermaid
sequenceDiagram
    actor User as Developer / Platform / CI
    participant CLI as cmd/inform
    participant Probe as pkg/fleet + pkg/catalog
    participant Gate as pkg/policy
    participant Solver as pkg/solver + pkg/economics
    participant Out as pkg/lockfile + pkg/emit

    Note over User,Out: Flow A: Zero-Config Local Workstation (inform local)
    User->>CLI: inform local [--model ...] [--ctx 32768] [--catalog-models ...]
    CLI->>Probe: ProbeLocal() + LoadModelCards() + ResolveAccelerator()
    Probe-->>CLI: Local Fleet (unified, discrete, or CPU-only + RAM)
    CLI->>Solver: Solve(policy=nil, economics=nil, availability_tier=none)
    Solver-->>CLI: Per-model memory, alpha_gpu / -ngl 0, tok/s, cliff warnings
    CLI->>Out: LocalCommand(mlx_lm / llama-server / ollama, exact max_context_len)
    Out-->>User: Ranked table + runnable commands (<15 ms)

    Note over User,Out: Flow B: Regulated Sovereign CI Gate (inform plan + verify --strict)
    User->>CLI: inform verify --strict -f inform.yaml [--calibration calib.json]
    CLI->>Gate: Early GateList + RequireEvalGateBelowFP8 + waivers.yaml expiry
    Gate-->>CLI: candidate_audit + clean PASS preference
    CLI->>Solver: Stage A + Stage B (Backtrack / DAGs) + Bounded TCO
    Solver-->>CLI: PlanResult (fleet_allocation_summary + chain_recommendations)
    CLI->>Out: RFC 8785 PlanLock + Helm + AIBrix (APA/StormService) + Chains + Flat Day-0
    Out-->>User: Exit 0 iff fits_in_fleet && selected_waiver_count == 0 && chains fit_slo

    Note over User,Out: Flow C: Closed-Loop Calibration (inform calibrate fit -> inform plan)
    User->>CLI: inform calibrate fit --bench telemetry.json --out calib.json
    CLI->>Solver: FitByProfile -> kappa in [0.5, 2.5]^4 per chip|engine|arch
    User->>CLI: inform plan -f inform.yaml --calibration calib.json
    Solver-->>User: Calibrated plan replacing +/-18% uncalibrated band with empirical p95 residual
```

---

## 5. Progressive Complexity Matrix

| Capability | Track A: Local Workstation (`inform local`) | Track B: Datacenter Cluster | Track C: Regulated Sovereign (`--strict`) |
| :--- | :--- | :--- | :--- |
| **`fleet.yaml`** | Optional (`ProbeLocal()` auto-synthesizes `local_workstation`) | Required (`nodes_by_domain` or `nodes`, rail NICs, intra-node domain) | Required + `isolation_zone` + `probe --redact` |
| **`workload.yaml`** | Optional (`--model`, `--ctx`, `concurrency: 1`) | Required (`interactive`, `agentic`, `batch`, `chains[]`) | Required + `baseline_refs` + `selection_policy` |
| **`policy.yaml` & `waivers.yaml`** | **Bypassed** (except default `Q2_K` safety floor) | Optional | **Required** (`GateList`, OPA v1, active signed waivers) |
| **`economics.yaml`** | **Bypassed** | Optional (`hardware_costs` CapEx/lease + request-bounded TCO) | **Required** for FinOps ADR & API break-even |
| **HA / Failure Domains** | `availability_tier: none` (`R_total = 1`) | `dev`, `n_plus_1`, or `active_active_2n` | `require_ha_tier_min: n_plus_1` + rolling drain |
| **Primary Memory & Solver Features** | Unified OS reserve, hybrid CPU offload (`alpha_gpu`), GGUF/MLX | Overlapping MoE, MLA/SSM KV, `TOPOLOGY_CLIFF`, P/D crossover, DAGs | Stage B joint pool bin-packing + cross-tenant cache isolation |
| **Primary Emitters** | `mlx_lm.server`, `llama-server`, `ollama` | `vllm`, `sglang`, `trtllm`, Helm, `ICAP` IR | `plan.lock.json` (RFC 8785 JCS), `adr-plan.md`, `day0-eval` |

---

## 6. Candidate Lifecycle, Cliff Guards & Diagnostic Taxonomy

Every `(pool, model, quantization, kv_dtype, engine, parallelism)` tuple traverses a strict state machine so invalid configurations fail early and physical cliffs are never silent:

```mermaid
stateDiagram-v2
    [*] --> CandidateEnumerated: "Zone & max_context_len OK (GPU, MIG, or CPU-Only)"
    CandidateEnumerated --> Blocked: "Policy FAIL (GateList / OPA v1)"
    CandidateEnumerated --> WaiverRequired: "Unwaived WAIVER_REQUIRED or Below-FP8 Eval"
    CandidateEnumerated --> PolicyPassed: "Clean PASS or Active Waiver"
    WaiverRequired --> PolicyPassed: "Fallback Only (if no clean PASS)"

    PolicyPassed --> MemoryFeasible: "Fits VRAM, MIG, Unified, or Host RAM Ceiling"
    PolicyPassed --> OffloadCliff: "Discrete Local + CPU RAM Headroom"
    PolicyPassed --> SwapCliff: "Unified Memory >90% Physical"
    OffloadCliff --> MemoryFeasible: "Emit CPU_OFFLOAD_CLIFF / MOE_EXPERT_OFFLOAD"

    MemoryFeasible --> SLOVerified: "TTFT_p95 & ITL_p95 Met (Colocated or P/D Crossover)"
    MemoryFeasible --> SLOMissed: "per_model_compare Local (Emit SLO_MISSED)"
    SLOVerified --> RoutingGuard: "Multi-Replica rho_eff >= 0.25"
    SLOVerified --> TopologyWarning: "TP/EP > domain_size or PP > 1"
    RoutingGuard --> TopologyWarning: "PREFIX_ROUTING_REQUIRED or ROUND_ROBIN_CACHE_DILUTION"
    TopologyWarning --> StageARanked: "Emit TOPOLOGY_CLIFF / PD_CROSSOVER"
    SLOVerified --> StageARanked: "Single Domain Colocated"
    SLOMissed --> StageARanked

    StageARanked --> JointlyAllocated: "Stage B: Greedy, zone_shared, or Bounded Backtracking"
    StageARanked --> FleetOversubscribed: "Pool Capacity Exceeded After Backtracking"
    FleetOversubscribed --> [*]: "FLEET_CAPACITY_EXCEEDED + Exact Deficit"
    JointlyAllocated --> Locked: "RFC 8785 JCS Digest + CLI / Helm / AIBrix / DAG Emit"
    Locked --> [*]
```

### Diagnostic Codes & Physical Cliff Reference

| Code | Severity | Trigger Condition | Behavioral Effect |
| :--- | :--- | :--- | :--- |
| `TOPOLOGY_CLIFF` | Warning | `TP > intra_node.domain_size` or `EP > intra_node.domain_size` | Drops collective link bandwidth & latency to PCIe or `inter_node.nics * inter_node.nic_gbps`. |
| `CPU_OFFLOAD_CLIFF` | Warning | Discrete local GPU fits only with $\alpha_{\text{gpu}} < 1.0$ | Splits $t_{\text{mem, dec}}$ across HBM and host DDR/LPDDR bandwidth; sets `hybrid_offload` or `moe_expert_offload`. |
| `MOE_EXPERT_OFFLOAD` | Warning | Discrete local GPU keeps shared/KV weights resident and spills routed MoE experts to RAM | Sets `execution_mode: moe_expert_offload`; emits `llama-server -ngl 999 -ot ".ffn_.*_exps.=CPU"`. |
| `UNIFIED_SWAP_CLIFF` | Prune / Warning | Unified host pool exceeds `90%` physical memory | Prevents silent macOS swap thrashing on laptops. |
| `CPU_ONLY_FALLBACK` | Warning | Host or pool has no GPU (`gpu == nil`) | Sizes `llamacpp`/`ollama` (`-ngl 0`) against host RAM ceiling and DDR bandwidth. |
| `PREFIX_ROUTING_REQUIRED` | Warning | Multi-replica cluster (`R_active > 1`) relies on `rho_eff >= 0.25` | Preserves full prefix cache hit assuming a prefix-aware gateway (AIBrix / SGLang Router); sets `routing.strategy: prefix_aware`. |
| `ROUND_ROBIN_CACHE_DILUTION` | Warning | Multi-replica cluster sets `caching.routing: round_robin` with `rho_eff >= 0.25` | Attenuates effective prefix cache hit rate by `1 / R_active` and re-sizes prefill/replicas. |
| `PD_CROSSOVER` | Info | RDMA long-prompt cluster where disaggregated prefill/decode outperforms colocated | Splits prefill/decode replicas (`execution_mode: disaggregated_pd`) and emits AIBrix `StormService`. |
| `SLO_MISSED` | Warning | Local `per_model_compare` fits memory but exceeds `slo.itl_p95_ms` | Surfaces speed deficit in comparison tables while preferring SLO-compliant models first. |
| `FLEET_CAPACITY_EXCEEDED` | Hard Error (`--strict`) | Stage B $\sum_{w \in p} \text{Nodes}_{\text{used}}(w) > p.\text{total\_nodes}$ | Sets `fits_in_fleet: false`, reports exact `nodes_short` & `gpus_short`, fails `verify --strict`. |
| `CHAIN_SLO_INFEASIBLE` | Error | DAG critical-path $\sum (L_v^{\text{p95}} + t_{\text{rpc}, v}) > \text{SLO}_{\text{e2e}}$ | Prevents emitting non-compliant compound pipeline configs. |
| `WAIVER_REQUIRED` | Gate Error (`--strict`) | Selected plan relies on unwaived / expired waiver | Fails CI gate unless covered by unexpired signed entry in `waivers.yaml`. |

---

## 7. Quality Attributes & Architecture Decision Register

### System-Level Quality Targets

| Attribute | Target | Verification Mechanism |
| :--- | :--- | :--- |
| **Single-Device Local Latency** | `p95 < 150 ms` end-to-end (measured `~6–8 ms` Apple M3 Pro CLI) | `EVAL-DEV-10` & `inform local` |
| **Enterprise Fleet Solve Time** | `< 5 ms` per multi-pool sovereign plan (measured `2.81 ms/op`) | `BenchmarkSolveSovereignRegulated` |
| **JCS Canonicalization Speed** | `< 10 µs/op` (measured `3.5 µs/op`) | `BenchmarkDigestJCS` |
| **Bit-Level Reproducibility** | `100%` identical SHA-256 across 100 repeated runs & OSes | `TestJCSBitDeterminism100Runs` & `EVAL-ORG-11` |
| **Static Binary Footprint** | `< 20 MB` (`6.6 MB` zero-dep `v0.1` build incl. embedded `pkg/ui`; `~13–35 MB` w/ embedded OPA) | `CGO_ENABLED=0 go build -ldflags="-s -w"` |
| **Zero-Egress Compliance** | `0` outbound packets/syscalls during planning | Network-namespace isolation (`unshare -n` / `sandbox-exec`) |

### Architecture Decision Register ([Full ADRs](adrs/README.md))

| ID | Decision | Status | Rationale & Open Trade-Off |
| :--- | :--- | :--- | :--- |
| **[ADR-001](adrs/ADR-001-static-go-binary-and-sdk.md)** | Go `CGO_ENABLED=0` static CLI + embeddable Go SDK | **Accepted** | Eliminates Python transitive wheel audits; integrates natively with K8s/Helm Go ecosystems. |
| **[ADR-002](adrs/ADR-002-structured-hardware-selectors.md)** | Structured hardware selectors (`chip`, `vram_gb`, `form_factor`) over opaque SKU keys | **Accepted** | Decouples hardware identity from CapEx/lease pricing; eliminates magic string parsing. |
| **[ADR-003](adrs/ADR-003-sandboxed-extensibility-wasm-over-grpc.md)** | Sandboxed extensibility via `wazero` WASM / JSON-stdio in `v0.3+` (deferring gRPC `go-plugin`) | **Accepted** | Avoids InfoSec signing overhead of separate native gRPC plugin binaries in air-gapped environments. |
| **[ADR-004](adrs/ADR-004-zero-dependency-yaml-parser.md)** | Zero-dependency YAML subset (`pkg/yaml`) vs. `gopkg.in/yaml.v3` | **Open Review** | Zero-dep keeps binary at `6.6 MB` (incl. embedded UI) with zero external supply chain; `yaml.v3` adds anchors/aliases if needed. |
| **[ADR-005](adrs/ADR-005-phased-opa-embed-gatelist-first.md)** | Full `open-policy-agent/opa/v1/rego` embed timing (`v0.1` vs. `v0.2`) | **Accepted (v0.2)** | Ship declarative `GateList` + `waivers.yaml` in `v0.1`; embed OPA in `v0.2` (~10 MB) when regulated CI demands Rego. See [ROADMAP.md](../ROADMAP.md). |
| **[ADR-006](adrs/ADR-006-stage-b-greedy-packing-with-exact-fallback.md)** | Stage B bin-packing: deterministic greedy + bounded backtracking vs. MILP | **Accepted (Backtracking Shipped; MILP v0.3+)** | Greedy + bounded multi-pool backtracking (`2.81 ms/op`) eliminates pool starvation while preserving `< 5 ms` pure-Go determinism; optional MILP for `>12` workloads later. |
| **[ADR-007](adrs/ADR-007-flat-explicit-yaml-and-non-magic-defaults.md)** | Canonical flat explicit YAML schema + non-magic catalog lookup | **Accepted** | Eliminates legacy envelopes, preset template magic, and implicit `intra_node` guessing; requires explicit multi-GPU topology & rules. |
| **[ADR-008](adrs/ADR-008-loopback-only-embedded-web-ui.md)** | Loopback-only (`127.0.0.1`) embedded web console (`inform ui`) | **Accepted** | Local browser UX with zero external CDN assets, zero background daemon, and strict loopback bind guard. |
| **[ADR-009](adrs/ADR-009-icap-vendor-neutral-benchmark-ir.md)** | Vendor-neutral `ICAP` benchmark IR & 6-pillar non-compensatory scorer | **Accepted** | Lets `inform`, local sizers, cluster simulators, and TPU planners compete through identical schemas without format lock-in. |
| **[ADR-010](adrs/ADR-010-day0-planner-vs-day2-control-planes.md)** | Day-0/Day-1 offline compiler boundary vs. Day-2 runtime control planes (AIBrix / gateways) | **Accepted** | Keeps `inform` zero-egress and deterministic while emitting physics-derived AIBrix `PodAutoscaler` / `StormService` CRDs and enforcing prefix-routing realism (`PREFIX_ROUTING_REQUIRED` / `ROUND_ROBIN_CACHE_DILUTION`). |
