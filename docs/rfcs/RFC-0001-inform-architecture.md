# RFC-0001: `inform` — Deterministic Capacity, Topology & Governance Planner for Private AI Inference

| Metadata | Value |
| :--- | :--- |
| **Document ID** | RFC-0001 (v1.2) |
| **Project Name** | `inform` *(inference + terraform)* |
| **API Version** | `inform.io/v1alpha1` |
| **Status** | Draft for Architecture & Engineering Review |
| **Implementation** | Go 1.24+ (Static CLI + First-Class Go SDK; optional WASM/JSON-stdio extensibility in v0.3+) |
| **License** | Apache-2.0 |
| **Target Users** | Local / Workstation Developers (Apple Silicon, Consumer/Workstation GPUs), Regulated Enterprises (Governance / Infosec / FinOps), Sovereign AI Platforms, Private Inference Consultancies, Modern Compound Serving Stacks (e.g., Doubleword-style K8s stacks, Baseten-style Truss/Chains) |

---

## 1. Motivation, Goals & Non-Goals

### 1.1 Why Existing Tools Stop Too Early — and Why Enterprise Tools Ignore Local Devs
Workstation sizing utilities such as `llmfit` solve a single-user problem: *"Which GGUF weights fit in local RAM or one GPU?"* Meanwhile, datacenter tools such as `Vidur` (event-driven simulation) and `AIConfigurator` (NVIDIA Dynamo configuration search) require heavy cluster assumptions and Python runtimes, leaving local developers and regulated teams on completely separate toolchains:

1. **Local developers still need accurate memory, quant, and offload math.** Apple Silicon unified memory, discrete GPUs with partial CPU RAM offload, GGUF/MLX quantization trade-offs, and target context lengths (`max_context_len`) determine whether a model runs at 30 tok/s or swaps at 2 tok/s.
2. **Production traffic is concurrent, agentic, and compound.** Sizing in clusters is governed by Time-to-First-Token (`TTFT`) and Inter-Token Latency (`ITL`) SLOs under concurrent arrival rates, growing multi-turn prefix caches, asynchronous batch completion windows (Doubleword pattern), and multi-stage model DAGs (Baseten Chains pattern: `CPU Parser -> Embedder -> Reranker -> LLM`).
3. **Cluster topology creates hard performance cliffs.** Eight PCIe GPUs do not behave like eight NVLink/NVSwitch GPUs under Tensor Parallelism. Mixture-of-Experts (MoE) routing, Multi-Head Latent Attention (MLA), hybrid sliding-window/SSM architectures, and Prefill/Decode (P/D) disaggregation require architecture-exact memory and interconnect math.
4. **Governance and resilience gate deployment before throughput.** Regulated teams cannot deploy the fastest model on paper if its license requires legal waiver, its weights lack SHA-256 provenance, its quantization lacks an accuracy sign-off gate, or the cluster lacks `N+1` failure-domain headroom and hard tenant isolation.
5. **Advisory and engineering teams drift apart.** Consultancies build custom spreadsheets to justify CapEx vs. BYOC vs. managed APIs, then platform engineers re-derive vLLM/SGLang flags and Kubernetes manifests from scratch.

`inform` bridges the entire spectrum with **one progressive analytical engine**: zero-config single-device planning (`inform local`) on a laptop scales seamlessly to air-gapped, policy-gated, multi-node cluster sizing and TCO.

### 1.2 Goals
1. **Progressive complexity (laptop to sovereign cluster):** Run zero-boilerplate single-device checks (`inform local` / `inform probe --local`) on Apple Silicon unified memory or discrete GPUs with hybrid CPU offload (`llamacpp`, `ollama`, `mlx`), or supply full `fleet.yaml`, `workload.yaml`, `policy.yaml`, `waivers.yaml`, and `economics.yaml` manifests for cluster planning.
2. **Deterministic, air-gapped planning:** Given project manifests and a signed offline `catalog` (plus `inform catalog import-hf` for offline model onboarding), produce bit-identical plans with zero outbound network access.
3. **Unified advisory-to-delivery source of truth:** Emit both Architecture & Governance Decision Records (ADRs + TCO at realistic utilization) and ready-to-apply serving configs (`mlx`, `llamacpp`, `ollama`, `vllm`, `sglang`, `trtllm`, Helm values, Baseten Truss/Chains specs).
4. **Resilience & isolation as first-class math:** Bake `N+1` / `2N` failure-domain redundancy, rolling-drain capacity, hard isolation zones, joint multi-workload bin-packing, and stranded-GPU accounting directly into sizing and TCO.
5. **Closed-loop calibration:** Pair analytical roofline modeling with an automated benchmark harness (`vllm bench serve`, `guidellm`, `genai-perf`) to fit empirical hardware/engine multipliers without maintaining an internal inference runtime.
6. **Embeddable Go SDK + safe air-gapped extensibility:** Allow control planes and K8s operators to import the solver directly in Go, with sandboxed WASM (`wazero`) / JSON-stdio hooks in v0.3+ for custom exporters or proprietary TCO models.

### 1.3 Non-Goals
`inform` explicitly **is not**:
- **An inference engine or request router:** It emits configurations for `mlx`, `llamacpp`, `ollama`, `vllm`, `sglang`, `trtllm`, and gateways; it does not serve tokens.
- **A live cluster autoscaler:** It produces capacity plans and scaling bounds for Kubernetes HPA/KEDA/custom controllers; it does not mutate live replica counts at runtime.
- **A model weight registry or artifact store:** It tracks SHA-256 digests and architecture metadata; weights live in Artifactory, OCI registries, or private S3/HF mirrors.
- **A substitute for Day-0 acceptance testing:** Analytical sizing narrows the search space to 1–3 candidates and generates the acceptance test pack; final production sign-off still requires running empirical load and accuracy evals.

---

## 2. System Architecture & Core Invariants

```mermaid
flowchart LR
    F["fleet.yaml or Local/Redacted Probe"] --> P
    C["Signed Offline Catalog + import-hf / --catalog-models"] --> P
    W["workload.yaml (Profiles, Local, DAG Chains)"] --> P
    G["policy.yaml + waivers.yaml (Optional)"] --> P
    E["economics.yaml (Optional)"] --> T

    P["1. Policy Gatekeeper"] --> S["2. Analytical Solver (Memory, Offload, CPU-Only, MIG, Roofline, P/D, Routing, HA, DAG)"]
    S --> J["3. Joint Fleet Bin-Packing + Bounded Backtracking"]
    J --> T["4. TCO and Sensitivity Engine"]
    T --> L["5. plan.lock.json (RFC 8785 Canonical Digest + Signature)"]

    B["Measured Telemetry (vllm bench / guidellm / genai-perf)"] --> CAL["Calibrate (FitByProfile NNLS -> --calibration)"]
    CAL --> S

    L --> AD["Executive Pack (Governance ADR, TCO, Waivers)"]
    L --> EX["Platform Pack (CLI, Helm + SHM/Probes, AIBrix PodAutoscaler/StormService, DAG Stages, Flat Day-0, ICAP IR)"]
```

### Core System Invariants
Every implementation of `inform` **MUST** enforce eight invariants:

1. **Zero-Egress Default:** The binary MUST make zero outbound network calls by default. Network access (e.g., syncing a mirror or querying a live K8s API during `probe`) requires explicit operator opt-in (`--source k8s` or `--allow-network`).
2. **Deterministic Lockfiles:** `deterministic_digest_sha256` MUST be computed over **RFC 8785 (JCS) canonicalized JSON** of `(inputs, catalog_digest, solver_version, policy_evaluation, fleet_allocation_summary, recommendations)`, excluding wall-clock `generated_at` and the cryptographic `signature` envelope. Re-running with identical inputs MUST produce the identical digest.
3. **Hard Isolation Boundaries:** Workloads tagged with different `isolation_zone` values MUST never be bin-packed onto shared nodes or MIG slices. Cross-tenant prefix caching MUST remain disabled in memory/FLOP calculations unless `policy.isolation.allow_cross_tenant_prefix_cache` is explicitly `true`.
4. **Topology-Cliff Awareness:** Any Tensor or Expert Parallelism degree $T > \text{intra\_node.domain\_size}$ (crossing PCIe roots or inter-node fabric) MUST drop the modeled collective link bandwidth to the bottleneck interconnect and emit a `TOPOLOGY_CLIFF` warning. Any hybrid CPU RAM offload ($\alpha_{\text{gpu}} < 1$) MUST emit a `CPU_OFFLOAD_CLIFF` warning.
5. **Resilience-First Costing:** Economics calculations MUST charge the monthly fleet cost of **all allocated GPUs** (`replicas_ha_total * gpus_per_replica + stranded_gpus`), while bounding sustainable token output by the full request-service capacity $\lambda_{\text{cap}}(B^*)$ at realistic utilization $u \cdot R_{\text{active}}$.
6. **Analytical Honesty:** Every performance estimate computed without empirical calibration data MUST set `calibration_status: "uncalibrated"`, report an explicit uncertainty band, and generate the benchmark spec needed to calibrate it.
7. **Joint Fleet Capacity Truth:** Multi-workload plans MUST validate combined allocations across every shared pool ($\sum_{w \in p} \text{Nodes}_{\text{used}}(w) \le \text{pool.total\_nodes}$) and emit `fleet_allocation_summary` (or fail clearly with `FLEET_CAPACITY_EXCEEDED` and the exact node/GPU deficit).
8. **Progressive Complexity:** Local single-device runs (`inform local` or `environment: local_workstation`) MUST execute with zero enterprise boilerplate — `policy.yaml`, `waivers.yaml`, `economics.yaml`, `failure_domains`, and `isolation_zone` are all optional.

---

## 3. ADR-001: Go Core, First-Class Go SDK & Plugin Extensibility

### 3.1 Context
Security and compliance teams in regulated environments routinely reject Python CLI tools whose transitive dependency trees pull hundreds of PyPI wheels and native C extensions. Simultaneously, modern sovereign platforms (Doubleword-style Helm operators, internal AI gateways, Baseten-style orchestrators) are written largely in Go and need to embed sizing/policy logic programmatically rather than shelling out to a black-box binary.

### 3.2 Decision
Build `inform` in **Go** as:
1. A **static CLI binary** (`CGO_ENABLED=0`) with zero runtime dependencies (running equally well on a developer laptop via `inform local` and in air-gapped CI bastions).
2. An **importable Go SDK** (`pkg/...` and `sdk/go`) exposing stable interfaces for probing, policy evaluation, solving, calibration, and emission.
3. **Sandboxed extensibility (post-v0.2):** Prefer WASM (`wazero`, zero-egress in-process sandbox) or JSON-over-stdio hooks for custom exporters and TCO models; out-of-process gRPC `go-plugin` binaries are deferred past v0.3 because every separate native plugin binary creates InfoSec review and signing overhead in air-gapped environments.

### 3.3 Language Comparison

| Criterion | Go (Chosen) | Rust | Python |
| :--- | :--- | :--- | :--- |
| **Air-Gapped InfoSec** | Single static binary (`CGO_ENABLED=0`), native `GOFIPS140` crypto mode, clean SBOM + `cosign` attestation. | Single static binary, minimal footprint; C-crate wrappers (NVML/OpenSSL) can trigger `glibc` review. | Deep transitive dependency tree (`pip`/wheels) often stalls InfoSec/Artifactory approval. |
| **K8s & Policy Ecosystem** | Native `client-go`, Helm SDK, `llm-d`/Gateway CRDs, and **in-process OPA (`opa/rego`)**. | Community K8s clients; no native Helm SDK or embedded OPA evaluator. | Wrapper clients; weaker compile-time guarantees for complex infra schemas. |
| **Platform SDK Adoption** | Idiomatic library for K8s operators, Terraform providers, and API gateways. | Strong core performance; steeper contributor curve for platform infra teams. | Strong for notebooks; poor as an embeddable systems SDK in Go control planes. |
| **Sandboxed Extensibility** | Go SDK + pure-Go WASM (`wazero`) or JSON-stdio hooks; no CGo or external daemon binaries. | FFI/WASM viable with higher harness boilerplate. | Entry-point discovery fragile across virtualenvs. |

### 3.4 Trade-Offs & Mitigations
- **Binary Size (~18–35 MB with embedded OPA + catalog):** Slightly larger than a minimal Rust binary, negligible for container images and bastion transfers.
- **No Native CUDA Runtime:** `inform` is a planner, not a tensor runtime. `probe` reads `nvidia-smi`, `rocm-smi`, `sysfs`, and Kubernetes node resources; `calibrate` delegates execution to `vllm bench serve`, `guidellm`, or `genai-perf` and parses their JSON telemetry.
- **Notebook Ergonomics:** Consultancies working in Jupyter receive a thin, zero-logic Python client (`inform-py`) that invokes the compiled `inform` binary over local JSON-RPC.

### 3.5 Repository Layout & Public Go SDK Interfaces

```text
inform/
├── cmd/inform/              # CLI binary (`local`, `probe`, `plan`, `verify`, `sweep`, `calibrate`, `emit`, `catalog import-hf`)
├── pkg/
│   ├── fleet/               # Fleet schema, local/K8s/Slurm probes, topology graph, deterministic redactor
│   ├── catalog/             # Signed offline model & accelerator catalog + `import-hf` config.json importer
│   ├── workload/            # Traffic profiles, local concurrency profiles & Compound DAG validator
│   ├── policy/              # Uniform GateList gates, signed waivers & embedded OPA v1/Rego evaluator
│   ├── solver/              # Memory, Offload, Roofline, Interconnect, P/D, HA/DR, DAG & Joint Bin-Packing solver
│   ├── calibrate/           # Benchmark spec emitter + bounded NNLS fitter
│   ├── economics/           # CapEx/OpEx/BYOC TCO, backfill & break-even engine
│   ├── lockfile/            # RFC 8785 JCS canonicalization, SHA-256, cosign envelope
│   └── emit/                # Built-in exporters (ADR, mlx, llamacpp, ollama, vLLM, SGLang, TRT-LLM, Helm, Truss)
├── sdk/
│   ├── go/                  # Versioned Go SDK entrypoints
│   └── wasm/                # Sandboxed WASM (`wazero`) / JSON-stdio hook contracts (v0.3+)
└── catalog/                 # Signed hardware specs & open-weight model architecture cards
```

```go
package sdk

import "context"

// Probe inspects local hosts, K8s clusters, or Slurm partitions to emit a Fleet manifest.
type Probe interface {
    Name() string
    Discover(ctx context.Context, opts ProbeOptions) (*Fleet, error)
}

// CatalogProvider serves verified, offline-first model architecture cards and accelerator specs.
type CatalogProvider interface {
    VerifySignature(ctx context.Context) error
    ListModels(ctx context.Context, filter ModelFilter) ([]ModelSpec, error)
    ResolveAccelerator(ctx context.Context, sel AcceleratorSelector) (*AcceleratorSpec, error)
}

// PolicyEvaluator returns PASS, WAIVER_REQUIRED, or FAIL verdicts with regulatory rule IDs.
type PolicyEvaluator interface {
    Evaluate(ctx context.Context, candidate CandidatePlan, policy *GovernancePolicy) (*PolicyVerdict, error)
}

// Solver computes feasible placements, roofline/KV metrics, P/D split, HA counts, and DAG paths.
type Solver interface {
    Solve(ctx context.Context, req SolveRequest) (*PlanResult, error)
}

// Calibrator emits benchmark job specs and fits bounded NNLS hardware/engine multipliers.
type Calibrator interface {
    EmitBenchmarkSpec(ctx context.Context, rec Recommendation, runner string) ([]byte, error)
    Fit(ctx context.Context, results []BenchmarkResult) (*CalibrationProfile, error)
}

// Exporter renders an audited PlanLock into executive ADRs or engine/orchestrator manifests.
type Exporter interface {
    ID() string
    Emit(ctx context.Context, lock *PlanLock, opts EmitOptions) ([]EmittedFile, error)
}

// StagePlugin extends the Chain DAG solver with custom RAG, ACL, or preprocessing stages
// (see RFC-0003 for TokenInjection coupling and multi-adapter LoRA multiplexing).
type StagePlugin interface {
    Type() string
    Validate(cfg StageConfig) error
    Evaluate(ctx context.Context, req StageEvalRequest) (*StageEstimate, error)
    Emit(ctx context.Context, req StageEmitRequest) ([]EmittedFile, error)
}
```

> **External Operator Boundary:** `inform` and any Kubernetes reconciliation operator remain separate projects. An external operator imports `sdk/go` (`Solver`, `PolicyEvaluator`, `StagePlugin`) as a pure, side-effect-free Go library—or reconciles `plan.lock.json` via GitOps—without `inform` owning CRD controllers or pod lifecycle (see [RFC-0003](RFC-0003-multi-adapter-and-rag-plugins.md)).

---

## 4. Canonical Schema Contracts & Reference Manifests

**Global Unit Convention:** Unless explicitly suffixed otherwise, all capacities and bandwidths in `inform` schemas use **SI decimal units**: `GB` ($10^9$ bytes), `GB/s` ($10^9$ B/s), `TFLOP/s` ($10^{12}$ FLOP/s), `ms`, `s`, and `USD` (or `economics.spec.currency`). Percentage fields named `*_pct` always use `0..100` (e.g., `8.0` for 8%); fraction fields named `*_rate` or `*_ratio` (as well as `utilization_scenarios`) always use `0..1`.

All examples below use the canonical flat YAML format documented in [`docs/manifests.md`](../manifests.md). Examples cover both a **Zero-Config Local Workstation** setup (`examples/local-workstation/`) and a **Regulated Sovereign Production** reference template (`examples/sovereign-regulated/`) across two hard-isolated zones (`restricted-tier` and `shared-enterprise`). Sector-specific regimes (financial services, healthcare, defense, or public sector) attach as composable `policy.yaml` files and OPA packs without altering core `inform`.

### 4.0 `inform.yaml` (`kind: InformProject`)

Optional root project manifest tying together modular input files, offline catalog pinning, waivers, and default emission targets for GitOps/CI runs (`inform plan -f inform.yaml`).

```yaml
name: sovereign-regulated-2026

fleet: ./fleet.yaml
workload: ./workload.yaml
policy: ./policy.yaml                 # Optional; omit for permissive local mode
waivers: ./waivers.yaml               # Optional; required for WAIVER_REQUIRED in --strict mode
economics: ./economics.yaml           # Optional; omit to skip TCO modeling
calibration: ./calib.json             # Optional; fitted kappa multipliers (--calibration)

catalog:
  id: inform-official-2026-12
  allow_network_sync: false
  models_overlay: ./models.json       # Optional; imported HF or custom ModelSpec cards (--catalog-models)

output:
  lockfile: ./plan.lock.json
  emit_dir: ./out
  exporters: [adr, sglang-helm, day0-eval]
```

### 4.0.1 Zero-Config Local Workstation Profile (`inform local`)

Individual developers running models on a laptop or single workstation do **not** need `policy.yaml`, `economics.yaml`, `failure_domains`, or `isolation_zone`. The one-liner `inform local --model Qwen/Qwen2.5-32B-Instruct --ctx 32768` synthesizes the two minimal manifests below from a local hardware probe (`sysctl`/Metal or `nvidia-smi`/`rocm-smi`), or operators can check them into a repo under `examples/local-workstation/`:

```yaml
name: macbook-pro-m4-max
environment: local_workstation

pools:
  - id: local-host
    nodes: 1
    gpu: { chip: M4-Max, vram_gb: 128 }
    cpu: { cores: 16, ram_gb: 128 }
    storage_gbps: 7
```

```yaml
name: local-coding-assistant

profiles:
  - id: local-coder
    class: interactive
    selection_policy: per_model_compare
    traffic: { concurrency: 1 }
    tokens: { input_p50: 4096, input_p95: 16384, output_p50: 512, output_p95: 1024, max_context_len: 32768 }
    slo: { itl_p95_ms: 50 }
    models:
      - Qwen/Qwen2.5-32B-Instruct
      - Qwen/Qwen2.5-Coder-32B-Instruct
      - meta-llama/Llama-3.3-70B-Instruct
```

### 4.1 `fleet.yaml` (`kind: Fleet`)

**Contract & Validation Invariants:**
- `pools[].id` is required; `zone` (`isolation_zone`) is required whenever `environment != local_workstation` (or `policy.isolation.enforce_zone_boundaries == true`).
- Each pool specifies either `nodes_by_domain` (with `failure_domains.domains` auto-derived from the keys if omitted, and total nodes derived as $\sum_d \text{nodes\_by\_domain}[d]$) or flat `nodes` for single-domain / local fleets — never both.
- Omit `gpu` for CPU-only pools. When `gpu` is set, `chip` is required; `vendor`, `form_factor`, `memory_architecture`, `vram_gb`, and silicon compute/bandwidth resolve from the signed offline catalog whenever omitted, `count` defaults to `1`, and custom hardware may supply `spec_overrides`.
- **Explicit multi-GPU topology:** When `gpu.count > 1`, `intra_node` (`type`, `domain_size >= 1`) is **required** so PCIe cliffs cannot be masked by implicit interconnect assumptions.
- Optional `gpu.mig` (`mode: disabled | fixed | auto`, plus `profiles: [...]` when `fixed`) replaces bare nullable strings so the solver knows whether MIG slicing is permitted.
- Inter-node bandwidth is declared explicitly via `inter_node.nics` and `inter_node.nic_gbps` (preventing 8x rail-vs-node ambiguity).

```yaml
name: sovereign-regulated-prod
snapshot_timestamp: "2026-12-09T12:00:00Z"
labels:
  org: enterprise-ai-platform
  profile: sovereign-private-inference

environment: on_prem_airgapped        # local_workstation | on_prem_airgapped | sovereign_byoc | hybrid
jurisdiction: EU
air_gapped: true
redacted: true                        # Set by `inform probe --redact`
failure_domains:
  topology_key: topology.kubernetes.io/zone

pools:
  - id: pool-h200-restricted
    zone: restricted-tier
    provider: on_prem
    nodes_by_domain: { dc-eu-az1: 3, dc-eu-az2: 3 }
    gpu: { chip: H200, form_factor: SXM, count: 8 }     # vendor/141GB resolved from catalog
    cpu: { cores: 128, ram_gb: 2048, numa_nodes: 2 }
    intra_node: { type: nvlink_nvswitch_gen4, domain_size: 8 }
    inter_node: { type: infiniband_ndr, nics: 8, nic_gbps: 400, rdma: true }
    storage_gbps: 24

  - id: pool-l40s-shared
    zone: shared-enterprise
    provider: on_prem
    nodes_by_domain: { dc-eu-az1: 3, dc-eu-az2: 3 }
    gpu: { chip: L40S, count: 4 }                       # vendor/PCIe/48GB resolved from catalog
    cpu: { cores: 64, ram_gb: 512, numa_nodes: 2 }
    intra_node: { type: pcie_gen4, domain_size: 1 }     # Explicit: TP > 1 crosses PCIe switches
    inter_node: { type: roce_v2, nics: 1, nic_gbps: 100, rdma: true }
    storage_gbps: 7

  - id: pool-cpu-orchestration
    zone: shared-enterprise
    provider: on_prem
    nodes_by_domain: { dc-eu-az1: 4, dc-eu-az2: 4 }
    cpu: { cores: 64, ram_gb: 256, numa_nodes: 2 }
    inter_node: { type: ethernet, nics: 1, nic_gbps: 25, rdma: false }
```

### 4.2 `workload.yaml` (`kind: WorkloadSpec`)

**Contract & Validation Invariants:**
- `defaults` defines fleet-wide `deployment_sharing` (`dedicated` | `zone_shared`), `selection_policy` (`lowest_cost` | `per_model_compare`), and `resilience` defaults; individual `profiles[]` and `chains[]` inherit them and may override any field (subject to `policy.yaml` minimums such as `require_ha_tier_min`). When `fleet.environment == local_workstation`, `resilience.availability_tier` defaults to `none`.
- Every profile and chain must specify a `zone` (`isolation_zone`) matching `fleet.yaml` whenever zone boundaries are enforced.
- Traffic must specify one of: `rps` (`arrival_rate_rps`, interactive), `session_arrival_rate_rps` + `turns_per_session` (agentic), `total_requests_per_window` + `completion_window_hours` (batch), or `concurrency` (`local_workstation`).
- `tokens.input_p95 + tokens.output_p95 <= tokens.max_context_len` must hold, and any candidate model whose native catalog `max_position_embeddings < tokens.max_context_len` is pruned before sizing.
- Profiles and `model_llm` DAG stages share the same `caching` (`prefix_hit`, `intra_tenant`, `routing: prefix_aware | round_robin`) and structured `slo` (`ttft_p95_ms`/`itl_p95_ms` or `budget_p95_ms`, defined as the stage's p95 compute+queueing budget excluding `rpc_overhead_ms`) sub-blocks.
- `chains[].stages` must form an acyclic directed graph (validated via topological sort with unique stage IDs); `end_to_end_slo_ms` must be $> 0$, and `inform verify --strict` fails if any chain violates `end_to_end_slo_ms` (`fits_slo == false`) or contains a `STAGE_INFEASIBLE` / `STAGE_POLICY_BLOCKED` stage.
- `kv_sizing_quantile` defaults to `p95` (sizing KV capacity for tail context safety; `p50` is permitted only in `dev` or `local_workstation`).

```yaml
name: regulated-inference-workloads

defaults:
  deployment_sharing: dedicated
  selection_policy: per_model_compare
  resilience:
    availability_tier: n_plus_1
    failure_domain_scope: zone
    target_headroom_pct: 20
    max_cold_start_s: 90
    kv_sizing_quantile: p95

profiles:
  - id: analyst-copilot
    class: interactive
    zone: restricted-tier
    selection_policy: lowest_cost
    baseline_refs: [sovereign-managed-api-70b, frontier-proprietary-api]
    traffic: { rps: 6.0, peak: 1.5 }
    tokens: { input_p50: 4096, input_p95: 16384, output_p50: 512, output_p95: 1536, max_context_len: 32768 }
    caching: { prefix_hit: 0.35, intra_tenant: 1.0 }
    slo: { ttft_p95_ms: 800, itl_p95_ms: 35 }
    capabilities_required: [tool_calling, structured_json]
    models:
      - meta-llama/Llama-3.3-70B-Instruct
      - Qwen/Qwen2.5-72B-Instruct
      - deepseek-ai/DeepSeek-V3

  - id: policy-agent-swarm
    class: agentic
    zone: restricted-tier
    baseline_refs: [sovereign-managed-api-70b, frontier-proprietary-api]
    traffic: { session_arrival_rate_rps: 0.5, turns_per_session: 8, peak: 2.0 }
    tokens: { input_p50: 12000, input_p95: 48000, output_p50: 600, output_p95: 2048, max_context_len: 65536 }
    caching: { prefix_hit: 0.72, intra_tenant: 1.0 }
    slo: { ttft_p95_ms: 1500, itl_p95_ms: 40 }
    capabilities_required: [tool_calling]
    models:
      - Qwen/Qwen2.5-72B-Instruct
      - deepseek-ai/DeepSeek-V3

  - id: overnight-doc-batch
    class: batch
    zone: shared-enterprise
    baseline_refs: [sovereign-managed-api-70b]
    resilience: { target_headroom_pct: 10, max_cold_start_s: 300 }
    traffic: { total_requests_per_window: 80000, completion_window_hours: 4.0 }
    tokens: { input_p50: 2500, input_p95: 8000, output_p50: 400, output_p95: 1024, max_context_len: 16384 }
    caching: { prefix_hit: 0.60, intra_tenant: 0.85 }
    slo: { ttft_p95_ms: 15000, itl_p95_ms: 120 }
    capabilities_required: [structured_json]
    models:
      - Qwen/Qwen2.5-32B-Instruct
      - meta-llama/Llama-3.1-8B-Instruct

chains:
  - id: enterprise-rag-pipeline
    zone: shared-enterprise
    entry_arrival_rate_rps: 2.0
    end_to_end_slo_ms: 2500
    stages:
      - id: query-parser
        type: cpu_logic
        depends_on: []
        fanout_multiplier: 1.0
        cpu_cores_per_replica: 2
        ram_gb_per_replica: 4.0
        estimated_latency_p95_ms: 15
        replica_rps_capacity: 120
        rpc_overhead_ms: 2

      - id: query-embedder
        type: model_embedding
        depends_on: [query-parser]
        fanout_multiplier: 1.0
        models: [BAAI/bge-large-en-v1.5]
        tokens_per_call: 256
        slo: { budget_p95_ms: 80 }
        rpc_overhead_ms: 4

      - id: chunk-reranker
        type: model_reranker
        depends_on: [query-embedder]
        fanout_multiplier: 20.0
        models: [BAAI/bge-reranker-v2-m3]
        tokens_per_call: 512
        slo: { budget_p95_ms: 180 }
        rpc_overhead_ms: 6

      - id: answer-generator
        type: model_llm
        depends_on: [chunk-reranker]
        fanout_multiplier: 1.0
        models: [Qwen/Qwen2.5-32B-Instruct]
        tokens: { input_p50: 4096, input_p95: 6144, output_p50: 384, output_p95: 512, max_context_len: 16384 }
        caching: { prefix_hit: 0.25, intra_tenant: 0.85 }
        slo: { budget_p95_ms: 1900 }
        rpc_overhead_ms: 5
```

### 4.3 `policy.yaml` (`kind: GovernancePolicy`)

**Contract & Validation Invariants:**
- Optional in `local_workstation` mode; required when running `inform verify --strict`.
- Every governance control (`network`, `licensing.spdx`, `provenance`, `quantization`, `isolation`, `deployment`, `opa_rules`) is explicit in `policy.yaml` (no hidden preset magic) so InfoSec reviewers can audit the exact rule set directly from the diff.
- Every declarative gate uses the uniform `GateList` schema (`allow`, `waiver_required`, `deny`). `deny` takes precedence over `allow` and `waiver_required`.
- Any candidate matching `waiver_required` receives status `WAIVER_REQUIRED`; CI/CD gates (`inform verify --strict`) fail if the **selected** plan relies on any unwaived `WAIVER_REQUIRED` candidate (`selected_waiver_count > 0`) unless an active, unexpired signed waiver in `waivers.yaml` covers it.
- Embedded `opa_rules` execute in-process against `package inform.policy` using **OPA v1 (`import rego.v1`)** with no external HTTP or filesystem access, supporting either inline `rego` or external `file` paths loaded prior to evaluation.

```yaml
name: regulated-sovereign-policy-v1
framework_refs: [ISO-42001, EU-AI-ACT, NIST-AI-RMF, SOC2-TYPE2]

network:
  allow_outbound: false
  require_signed_catalog: true

licensing:
  spdx:
    allow: [Apache-2.0, MIT, BSD-3-Clause]
    waiver_required: [Llama-3.3-Community, Llama-3.1-Community]
    deny: [CC-BY-NC-4.0, Proprietary-NonCommercial]

provenance:
  regions: { allow: [US, EU, UK, CH, JP] }
  require_pinned_sha256: true
  require_model_sbom: true

quantization:
  weight_formats:
    allow: [bf16, fp8]
    waiver_required: [awq_int4, gptq_int4, nvfp4]
    deny: [gguf_q2_k, int2]
  require_eval_gate_below_fp8: true
  kv_dtypes: { allow: [bf16, fp8] }

isolation:
  enforce_zone_boundaries: true
  allow_cross_tenant_prefix_cache: false
  require_dedicated_mig_or_node: true

deployment:
  engines: { allow: [vllm, sglang, trtllm] }
  require_ha_tier_min: n_plus_1

opa_rules:
  - id: gov-max-moe-uncalibrated
    description: "Require empirical calibration for MoE models >200B total params in restricted zones"
    rego: |
      package inform.policy
      import rego.v1

      deny contains msg if {
        input.model.architecture == "moe"
        input.model.total_params_b > 200
        input.plan.calibration_status == "uncalibrated"
        input.workload.isolation_zone == "restricted-tier"
        msg := sprintf("MoE model %s (>200B) requires empirical calibration in restricted-tier", [input.model.id])
      }
```

### 4.3.1 `waivers.yaml` (`kind: PolicyWaiverSet`)

Signed exception manifest consumed by `inform verify --strict`. Waivers are scoped to `(rule_id, workload_id, model_id)` and carry mandatory `expires_at` timestamps; expired or signature-invalid waivers are rejected by `PolicyEvaluator`.

```yaml
name: sovereign-waivers-2026-q4

waivers:
  - id: waiver-2026-001
    rule_id: licensing.spdx.waiver_required
    scope:
      workload_id: analyst-copilot
      model_id: meta-llama/Llama-3.3-70B-Instruct
    approver: legal-ai-review-board@enterprise.example
    justification: "Approved fallback candidate under Enterprise Llama Community License review #LR-4821."
    issued_at: "2026-12-01T00:00:00Z"
    expires_at: "2027-06-01T00:00:00Z"
    signature:
      algorithm: ecdsa-p256-sha256
      key_id: legal-waiver-signer-01
      sig_b64: "MEYCIQCa..."
```

### 4.3.2 Versioned OPA `input` Contract (`inform.policy/v1`)

Custom Rego policies receive a deterministic JSON object with four top-level namespaces:
- `input.model`: `{ id, architecture, total_params_b, active_params_b, license_spdx, origin_region, weights_sha256, weight_format, kv_dtype }`
- `input.workload`: `{ id, class, isolation_zone, availability_tier, max_context_len }`
- `input.fleet_pool`: `{ id, provider, environment, isolation_zone, accelerator_chip, gpus_per_node, memory_architecture }`
- `input.plan`: `{ engine, execution_mode, calibration_status, tp, pp, ep, dp_attn, gpu_offload_ratio }`

### 4.4 `economics.yaml` (`kind: EconomicsSpec`)

**Contract & Validation Invariants:**
- Optional in `local_workstation` mode (or when `--no-economics` is passed).
- `hardware_costs` is a list of selector-based pricing entries matched against each `fleet.yaml` pool with strict precedence: `pool_id` exact match > `(chip, vram_gb)` plus optional discriminators (`form_factor`, `gpus_per_node`, `provider`). Most-specific match wins; ambiguous ties fail validation. `gpus_per_node` is optional on `hourly_lease` entries so per-GPU lease rates apply cleanly across node sizes.
- Each entry declares `pricing_model` (`on_prem_capex` | `hourly_lease`) with a discriminated `capex` or `lease` sub-block.
- Every active pool in `fleet.yaml` (including CPU-only pools) must match an entry in `hardware_costs` when economics calculation is enabled; additional provider entries (e.g. `sovereign_byoc`) enable `inform sweep` comparisons without inventing fake SKUs.
- Optional `backfill_schedule` models shared daytime interactive + overnight batch capacity on the same GPUs; `utilization_scenarios` values must lie strictly in `(0.0, 1.0]`.

```yaml
name: sovereign-tco-2026
currency: USD

capex_defaults:
  depreciation_years: 4
  wacc_pct: 8.0                         # All *_pct fields are 0..100
  annual_hardware_maintenance_pct: 6.0
  pue: 1.35
  electricity_cost_per_kwh: 0.14
  colocation_cost_per_kw_month: 165.0
  ops_fte_annual_cost: 220000.0
  nodes_managed_per_fte: 24

hardware_costs:
  - { chip: H200, vram_gb: 141, form_factor: SXM, gpus_per_node: 8, provider: on_prem, pricing_model: on_prem_capex, capex: { node_purchase_cost: 340000.0, node_tdp_kw: 10.2 } }
  - { chip: L40S, vram_gb: 48, form_factor: PCIe, gpus_per_node: 4, provider: on_prem, pricing_model: on_prem_capex, capex: { node_purchase_cost: 68000.0, node_tdp_kw: 2.2 } }
  - { chip: H200, vram_gb: 141, form_factor: SXM, provider: sovereign_byoc, pricing_model: hourly_lease, lease: { gpu_hourly_rate: 3.15, commitment_discount_pct: 15.0 } }
  - { pool_id: pool-cpu-orchestration, provider: on_prem, pricing_model: on_prem_capex, capex: { node_purchase_cost: 12000.0, node_tdp_kw: 0.5 } }

baselines:
  - { id: sovereign-managed-api-70b, input_per_1m_tokens: 0.70, output_per_1m_tokens: 2.10, cached_input_per_1m_tokens: 0.18 }
  - { id: frontier-proprietary-api, input_per_1m_tokens: 3.00, output_per_1m_tokens: 15.00, cached_input_per_1m_tokens: 0.75 }

utilization_scenarios: [0.15, 0.30, 0.50, 0.75]
```

### 4.5 `plan.lock.json` (Auditable Decision Lockfile)

**Contract & Canonicalization:**
- `deterministic_digest_sha256` hashes the RFC 8785 JCS canonical JSON of all fields except `generated_at` and `signature`.
- `policy_evaluation` separates `selected_plan_status` (which gates `inform verify --strict`) from `candidate_audit` (why non-selected candidates were blocked or flagged for waiver), preventing rejected alternatives from failing CI on an otherwise clean plan.
- `fleet_allocation_summary` reports joint multi-workload utilization and remaining headroom across every pool in `fleet.yaml`.
- Every numerical field below reconciles directly with the Section 5.8 worked derivation.

```json
{
  "schema_version": "inform.io/v1alpha1/lock",
  "tool_version": "0.1.0",
  "solver_version": "analytical-v1.2",
  "generated_at": "2026-12-09T13:05:00Z",
  "deterministic_digest_sha256": "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
  "inputs": {
    "fleet": { "name": "sovereign-regulated-prod", "sha256": "a19f02...8c11" },
    "workload": { "name": "regulated-inference-workloads", "sha256": "b77e41...09fa" },
    "policy": { "name": "regulated-sovereign-policy-v1", "sha256": "c44d19...7e20" },
    "economics": { "name": "sovereign-tco-2026", "sha256": "d82a77...441b" },
    "catalog": { "id": "inform-official-2026-12", "sha256": "f901cc...312e" }
  },
  "policy_evaluation": {
    "selected_plan_status": "PASS",
    "selected_waiver_count": 0,
    "candidate_audit": {
      "blocked": [
        {
          "workload_id": "analyst-copilot",
          "model_id": "deepseek-ai/DeepSeek-V3",
          "status": "FAIL",
          "reasons": [
            {
              "rule_id": "gov-max-moe-uncalibrated",
              "framework": "ISO-42001",
              "message": "MoE model deepseek-ai/DeepSeek-V3 (>200B) requires empirical calibration in restricted-tier"
            }
          ]
        }
      ],
      "waiver_required": [
        {
          "workload_id": "analyst-copilot",
          "model_id": "meta-llama/Llama-3.3-70B-Instruct",
          "status": "WAIVER_REQUIRED",
          "reasons": [
            {
              "rule_id": "licensing.spdx.waiver_required",
              "framework": "EU-AI-ACT",
              "message": "SPDX Llama-3.3-Community requires legal sign-off; Apache-2.0 alternative Qwen/Qwen2.5-72B-Instruct passes cleanly"
            }
          ]
        }
      ]
    }
  },
  "fleet_allocation_summary": {
    "fits_in_fleet": true,
    "pools": [
      {
        "pool_id": "pool-h200-restricted",
        "isolation_zone": "restricted-tier",
        "nodes_total": 6,
        "nodes_allocated": 5,
        "nodes_free": 1,
        "gpus_allocated": 40,
        "gpus_stranded": 0,
        "assigned_workloads": ["analyst-copilot", "policy-agent-swarm"]
      },
      {
        "pool_id": "pool-l40s-shared",
        "isolation_zone": "shared-enterprise",
        "nodes_total": 6,
        "nodes_allocated": 5,
        "nodes_free": 1,
        "gpus_allocated": 20,
        "gpus_stranded": 0,
        "assigned_workloads": ["overnight-doc-batch", "enterprise-rag-pipeline"]
      },
      {
        "pool_id": "pool-cpu-orchestration",
        "isolation_zone": "shared-enterprise",
        "nodes_total": 8,
        "nodes_allocated": 1,
        "nodes_free": 7,
        "gpus_allocated": 0,
        "gpus_stranded": 0,
        "assigned_workloads": ["enterprise-rag-pipeline"]
      }
    ]
  },
  "recommendations": [
    {
      "workload_id": "analyst-copilot",
      "selected_model": {
        "id": "Qwen/Qwen2.5-72B-Instruct",
        "license_spdx": "Apache-2.0",
        "weights_sha256": "9f8e7d6c5b4a...1122",
        "quantization": "fp8",
        "kv_cache_dtype": "fp8"
      },
      "placement": {
        "pool_id": "pool-h200-restricted",
        "isolation_zone": "restricted-tier",
        "engine": "sglang",
        "execution_mode": "colocated",
        "parallelism": { "tp": 2, "pp": 1, "ep": 1, "dp": 1 },
        "gpus_per_replica": 2,
        "replicas_active": 4,
        "replicas_ha_total": 8,
        "nodes_allocated": 2,
        "total_gpus_allocated": 16,
        "stranded_gpus_in_pool": 0
      },
      "memory_per_gpu_gb": {
        "usable_vram": 126.90,
        "weights": 37.08,
        "activations": 2.00,
        "runtime_overhead": 3.50,
        "kv_cache_pool": 84.32,
        "max_concurrent_seqs_p95": 80,
        "target_batch_size": 48
      },
      "performance_estimate": {
        "calibration_status": "uncalibrated",
        "confidence_band_pct": 18,
        "ttft_p50_ms": 180,
        "ttft_p95_ms": 757,
        "itl_p95_ms": 26.0,
        "replica_decode_tok_s": 1846,
        "fleet_active_decode_tok_s": 7384,
        "cold_start_s": 21.1
      },
      "economics_usd": {
        "monthly_node_cost": 14443.63,
        "monthly_total_fleet_cost": 28887.25,
        "effective_cost_per_1m_tokens_by_util": {
          "0.15": 1.12,
          "0.30": 0.56,
          "0.50": 0.34,
          "0.75": 0.22
        },
        "breakeven_utilization_by_baseline": {
          "sovereign-managed-api-70b": 0.24,
          "frontier-proprietary-api": 0.05
        }
      }
    }
  ],
  "emitted_artifacts": [
    { "path": "out/adr-sovereign-plan.md", "sha256": "112233...aabb" },
    { "path": "out/analyst-copilot/sglang-helm-values.yaml", "sha256": "445566...ccdd" },
    { "path": "out/day0-acceptance-bench.yaml", "sha256": "778899...eeff" }
  ],
  "signature": {
    "algorithm": "ecdsa-p256-sha256",
    "key_id": "governance-ci-signer-01",
    "sig_b64": "MEUCIQDx..."
  }
}
```

---

## 5. Mathematical & Algorithmic Specification

### 5.1 Notation

| Symbol | Meaning | Units |
| :--- | :--- | :--- |
| $D_{\text{attn}}, T, P, E$ | Attention DP, Tensor, Pipeline, and MoE Expert Parallelism ($G_{\text{rep}} = D_{\text{attn}} \cdot T \cdot P$; $E \mid D_{\text{attn}} \cdot T$) | integer |
| $M_{\text{vram}}, M_{\text{unified}}, u_{\text{gpu}}$ | Discrete GPU VRAM or unified host memory, and memory utilization ceiling (`0.90` discrete, `0.80` unified) | GB, dimensionless |
| $\alpha_{\text{gpu}}$ | Fraction of model layers placed on discrete GPU vs. host RAM (`1.0` when fully resident) | dimensionless |
| $\lambda_{\text{sessions}}, N_{\text{turns}}$ | Agentic session arrival rate and turns per session ($\lambda_{\text{turns}} = \lambda_{\text{sessions}} \cdot N_{\text{turns}}$) | sess/s, turns |
| $N_{\text{total}}, N_{\text{active}}$ | Total and per-token active parameters | parameters |
| $b_w, b_{\text{kv}}, b_{\text{act}}$ | Effective bytes per parameter (weights, KV cache, activations) | bytes |
| $L, H, I, n_q, n_{\text{kv}}, d_h$ | Layers, hidden dim, FFN intermediate dim, Q heads, KV heads, head dim | integer |
| $S_{\text{in}}, S_{\text{out}}, S$ | Input tokens, output tokens, total sequence length ($S = S_{\text{in}} + S_{\text{out}}$) | tokens |
| $\rho_{\text{eff}}$ | Policy-eligible prefix-cache hit rate ($0 \le \rho_{\text{eff}} < 1$) | dimensionless |
| $B$ | Concurrent active sequences on one replica | sequences |

---

### 5.2 Memory Model per GPU (Discrete, Unified & Hybrid Offload)

1. **Usable Memory Ceiling:**
   - **Discrete GPU (`memory_architecture: discrete`):** $M_{\text{usable}} = u_{\text{gpu}} \cdot M_{\text{vram}}$ (default $u_{\text{gpu}} = 0.90$).
   - **Unified Memory (`memory_architecture: unified`, e.g., Apple Silicon):** Host OS and apps share the physical pool; reserving $M_{\text{os\_reserve}}$ (default `max(8 GB, 0.10 * M_unified)` or Metal wired-memory limit):
$$M_{\text{usable}} = u_{\text{unified}} \cdot \left(M_{\text{unified}} - M_{\text{os\_reserve}}\right), \qquad u_{\text{unified}} = 0.80$$

2. **Weight Memory ($M_w$):**
   - **Dense:** $M_w = \dfrac{N_{\text{total}} \cdot b_w}{D_{\text{attn}} \cdot T \cdot P}$ (attention weights replicated across $D_{\text{attn}}$).
   - **MoE** (shared/attention params $N_{\text{shared}}$ + routed expert params $N_{\text{routed}}$): Expert Parallelism $E$ shares the intra-stage GPU pool $D_{\text{attn}} \cdot T$ rather than multiplying $G_{\text{rep}}$:
$$M_w = \frac{N_{\text{shared}} \cdot b_w}{T \cdot P} + \frac{N_{\text{routed}} \cdot b_w}{E \cdot P}, \qquad E \mid D_{\text{attn}} \cdot T$$

| Weight Format | $b_w$ (bytes/param) | Metadata / Block Overhead |
| :--- | :---: | :--- |
| `bf16` / `fp16` | $2.00$ | Unquantized 16-bit weights |
| `fp8` (E4M3) | $1.02$ | Per-tensor / block scale tensors |
| `gguf_q8_0` / `mlx_8bit` | $1.06$ | 8-bit block-32/64 quant + FP16 scales |
| `gguf_q6_k` | $0.82$ | 6-bit K-quant superblocks |
| `gguf_q5_k_m` | $0.71$ | 5-bit K-quant mixed superblocks |
| `gguf_q4_k_m` | $0.58$ | 4-bit K-quant mixed superblocks |
| `nvfp4` / `mlx_4bit` | $0.56$ | 4-bit payload + E4M3 / group-64 scales |
| `awq_int4` / `gptq_int4` | $0.54$ | 4-bit payload + group-128 FP16 scales + zero points |

3. **Hybrid GPU + CPU RAM Offload (`llamacpp`, `ollama`):** When a discrete local GPU cannot fit all weights ($M_w + M_{\text{act}} + M_{\text{ovh}} + m_{\text{kv\_gpu}}(S_q) > M_{\text{usable}}$) and `cpu.ram_gb` has headroom, `pkg/solver` solves the maximum resident GPU fraction $\alpha_{\text{gpu}} \in [0, 1]$:
$$M_{w,\text{gpu}} = \alpha_{\text{gpu}} \cdot M_w, \qquad M_{w,\text{cpu}} = (1 - \alpha_{\text{gpu}}) \cdot M_w \le u_{\text{cpu}} \cdot M_{\text{ram}} - M_{\text{kv\_cpu}}$$
and sets $M_{\text{kv\_pool}}$ using the remaining GPU budget (or CPU RAM KV spill when `kv_offload: true`).

4. **Architecture-Exact KV Cache per Sequence:** Let $m_{\text{kv\_seq}}(S)$ be unsharded KV bytes for length $S$:
   - **MHA / GQA / MQA:** $m_{\text{kv\_seq}}(S) = 2 \cdot L \cdot n_{\text{kv}} \cdot d_h \cdot S \cdot b_{\text{kv}}$
   - **DeepSeek MLA** (compressed latent $d_c$ + decoupled RoPE $d_r$): $m_{\text{kv\_seq}}(S) = L \cdot (d_c + d_r) \cdot S \cdot b_{\text{kv}}$
   - **Hybrid Sliding-Window + SSM/Mamba** ($L_{\text{full}}$ full layers, $L_{\text{swa}}$ sliding layers of window $W$, $L_{\text{ssm}}$ recurrent layers with constant state $m_{\text{ssm\_state}}$):
$$m_{\text{kv\_seq}}(S) = \left[ 2 L_{\text{full}} n_{\text{kv}} d_h S + 2 L_{\text{swa}} n_{\text{kv}} d_h \min(S, W) \right] b_{\text{kv}} + L_{\text{ssm}} \cdot m_{\text{ssm\_state}}$$

   **TP Sharding Rule:**
   - For MHA/GQA/Hybrid, KV heads cannot be split finer than 1 head per GPU (if $T > n_{\text{kv}}$, KV heads replicate across $T / n_{\text{kv}}$ ranks):
$$m_{\text{kv\_gpu}}(S) = \frac{m_{\text{kv\_seq}}(S)}{P \cdot \min(T, n_{\text{kv}})}$$
   - For **MLA**, the latent vector $(d_c + d_r)$ is replicated across TP ranks and sharded only across PP:
$$m_{\text{kv\_gpu, MLA}}(S) = \frac{m_{\text{kv\_seq}}(S)}{P}$$

5. **Policy-Aware Prefix Caching & PagedAttention Fragmentation:**
If `policy.isolation.allow_cross_tenant_prefix_cache` is `false`, shared-prefix savings apply only to `intra_tenant` ($r_{\text{intra}}$): $\rho_{\text{eff}} = \rho \cdot r_{\text{intra}}$; otherwise $\rho_{\text{eff}} = \rho$. Additionally, when $R_{\text{active}} > 1$ and $\rho_{\text{eff}} \ge 0.25$, default `caching.routing: prefix_aware` emits `PREFIX_ROUTING_REQUIRED` (`routing.strategy: prefix_aware`), whereas explicit `caching.routing: round_robin` attenuates cache reuse across replicas ($\rho_{\text{rr}} = \rho_{\text{eff}} / R_{\text{active}}$) and emits `ROUND_ROBIN_CACHE_DILUTION` ([ADR-010](../adrs/ADR-010-day0-planner-vs-day2-control-planes.md)). With PagedAttention block waste factor $\phi = 1.04$, and sizing KV capacity at `kv_sizing_quantile` ($S_q = S_{\text{in}, q} + S_{\text{out}, q}$, default `p95`), per-sequence unshared length is $S_{\text{priv}} = (1 - \rho_{\text{eff}}) S_{\text{in}, q} + S_{\text{out}, q}$:
$$M_{\text{kv\_pool}} = M_{\text{usable}} - M_w - M_{\text{act}} - M_{\text{ovh}}$$
$$B_{\max} = \left\lfloor \frac{M_{\text{kv\_pool}} - \phi \cdot m_{\text{kv\_gpu}}(\rho_{\text{eff}} S_{\text{in}, q})}{\phi \cdot m_{\text{kv\_gpu}}(S_{\text{priv}})} \right\rfloor$$
where chunked-prefill activations ($C_{\text{chunk}} \in [2048, 8192]$) and runtime overhead are:
$$M_{\text{act}} \approx \frac{C_{\text{chunk}} \cdot (4H + 2I) \cdot b_{\text{act}}}{T} + M_{\text{attn\_ws}}, \qquad M_{\text{ovh}} = M_{\text{cuda\_ctx}} + M_{\text{nccl}}(T, P, E) + M_{\text{cudagraph}}$$
A placement is **memory-infeasible** if $M_{\text{kv\_pool}} \le 0$ or $B_{\max} < 1$.

---

### 5.3 Roofline Performance, Interconnect & Cold-Start Model

Let effective compute be $F_{\text{eff}} = F_{\text{peak}} \cdot \eta_{\text{comp}}$ ($\eta_{\text{comp}} = 0.72$) and effective HBM bandwidth be $\text{BW}_{\text{eff}} = \text{BW}_{\text{hbm}} \cdot \eta_{\text{mem}}$ ($\eta_{\text{mem}} = 0.80$).

#### A. Prefill & TTFT
Newly computed tokens per request: $S_{\text{new}} = (1 - \rho_{\text{eff}}) S_{\text{in}}$.
$$\text{FLOPs}_{\text{prefill}} = 2 N_{\text{active}} S_{\text{new}} + 2 L_{\text{full}} n_q d_h S_{\text{new}} \left( S_{\text{in}} + \rho_{\text{eff}} S_{\text{in}} \right)$$
$$t_{\text{comp, prefill}} = \frac{\text{FLOPs}_{\text{prefill}}}{T \cdot P \cdot F_{\text{eff}}}, \qquad t_{\text{mem, prefill}} = \frac{M_w + m_{\text{kv\_gpu}}(\rho_{\text{eff}} S_{\text{in}})}{\text{BW}_{\text{eff}}}$$

**Collectives (Ring/Tree AllReduce, EP All-to-All, PP P2P):** With $\text{BW}_{\text{inter\_node}} = \text{inter\_node.nics} \cdot \text{inter\_node.nic\_gbps}$ (for rail-optimized multi-NIC topologies):
$$t_{\text{comm, TP}}(X) = 2 L \cdot \left[ \alpha_{\text{lat}}(T) + \frac{2(T - 1)}{T} \cdot \frac{X \cdot H \cdot b_{\text{act}}}{\text{BW}_{\text{link}}(T)} \right]$$
$$t_{\text{comm, EP}}(X) = 2 L_{\text{moe}} \cdot \left[ \alpha_{\text{lat}}(E) + \frac{E - 1}{E} \cdot \frac{X \cdot k_{\text{top}} \cdot H \cdot b_{\text{act}}}{\text{BW}_{\text{link}}(E)} \right], \qquad t_{\text{comm, PP}}(X) = (P - 1) \cdot \left[ \alpha_{\text{inter}} + \frac{X \cdot H \cdot b_{\text{act}}}{\text{BW}_{\text{inter\_node}}} \right]$$
*(Topology Cliff Guard: if $T \le \text{domain\_size}$, use `intra_node` $\text{BW}$ and $\alpha$; if $T > \text{domain\_size}$, drop to bottleneck `pcie` or `inter_node` $\text{BW}$ and $\alpha$.)*

Calibrated prefill service time ($X = S_{\text{new}}$) and Kingman G/G/1 queueing delay ($u_{\text{sys}} = \lambda_{\text{rep}} \cdot \bar{t}_{\text{prefill, svc}} < 1$):
$$t_{\text{prefill, svc}}(S_{\text{in}}) = \kappa_{\text{comp}} \max\!\left(t_{\text{comp, prefill}}, t_{\text{mem, prefill}}\right) + \kappa_{\text{comm}} \sum t_{\text{comm}}(S_{\text{new}}) + \kappa_{\text{ovh}} t_{\text{sched}}$$
$$W_q \approx \left(\frac{c_a^2 + c_s^2}{2}\right) \left(\frac{u_{\text{sys}}}{1 - u_{\text{sys}}}\right) \bar{t}_{\text{prefill, svc}}, \qquad \text{TTFT}_{\text{p95}} \approx t_{\text{prefill, svc}}(S_{\text{in, p95}}) + W_q^{\text{p95}}$$

#### B. Decode Step, Hybrid Offload & ITL
For MoE models with $N_{\text{experts}}$ experts and $k_{\text{top}}$ active experts per token, a batch of $B$ tokens reads an expected fraction of unique experts (coupon-collector bound):
$$M_w^{\text{read}}(B) = \frac{N_{\text{shared}} \cdot b_w}{T \cdot P} + \frac{N_{\text{routed}} \cdot \left[ 1 - \left( 1 - \frac{k_{\text{top}}}{N_{\text{experts}}} \right)^B \right] \cdot b_w}{E \cdot P}$$
(For dense models, $N_{\text{routed}} = 0$ and $M_w^{\text{read}}(B) = M_w$.)

At average context $\bar{S} = \bar{S}_{\text{in}} + \bar{S}_{\text{out}}$, total HBM bytes read per decode step are $M_{\text{step}}(B) = M_w^{\text{read}}(B) + B \cdot m_{\text{kv\_gpu}}(\bar{S})$:
$$t_{\text{mem, dec}}(B) = \frac{\alpha_{\text{gpu}} M_w^{\text{read}}(B) + B \cdot m_{\text{kv\_gpu}}(\bar{S})}{\text{BW}_{\text{eff}}} + \frac{(1 - \alpha_{\text{gpu}}) M_w^{\text{read}}(B)}{\text{BW}_{\text{cpu\_ram}} \cdot \eta_{\text{cpu}}}, \qquad t_{\text{comp, dec}}(B) = \frac{2 B N_{\text{active}} + 2 B L_{\text{full}} n_q d_h \bar{S}}{D_{\text{attn}} \cdot T \cdot P \cdot F_{\text{eff}}}$$
*(When $\alpha_{\text{gpu}} < 1.0$, emit `CPU_OFFLOAD_CLIFF` and apply host DDR/LPDDR bandwidth $\text{BW}_{\text{cpu\_ram}}$ to offloaded layers.)*
$$\text{ITL}(B) = \kappa_{\text{mem}} \max\!\left(t_{\text{mem, dec}}(B), t_{\text{comp, dec}}(B)\right) + \kappa_{\text{comm}} \sum t_{\text{comm}}(B) + \kappa_{\text{ovh}} t_{\text{kernel\_launch}}, \qquad \Theta_{\text{dec}}(B) = \frac{B}{\text{ITL}(B)}$$

#### C. Engine Capability & Uncalibrated Prior Table
Uncalibrated plans filter and differentiate engines via documented catalog priors before `inform calibrate` replaces $\kappa$:

| Engine | Supported Hardware / Offload | Quant Formats | P/D Disagg | Uncalibrated $M_{\text{ovh}}$ / Init Prior |
| :--- | :--- | :--- | :---: | :--- |
| `mlx` | Apple Silicon (`unified`) | `bf16`, `mlx_8bit`, `mlx_4bit` | No | `1.0 GB` / `4 s` Metal shader init |
| `llamacpp` | Discrete + `unified` + CPU offload | `bf16`, `gguf_q8_0`, `gguf_q6_k`, `gguf_q5_k_m`, `gguf_q4_k_m` | No | `1.2 GB` / `5 s` mmap load |
| `ollama` | Discrete + `unified` + CPU offload | GGUF family (`q4_k_m`–`q8_0`), `bf16` | No | `1.5 GB` / `6 s` daemon init |
| `vllm` | Discrete GPU (NVIDIA/AMD) | `bf16`, `fp8`, `awq_int4`, `gptq_int4`, `nvfp4` | Yes | `3.5 GB` / `15 s` + CUDA graphs |
| `sglang` | Discrete GPU (NVIDIA/AMD) | `bf16`, `fp8`, `awq_int4`, `nvfp4` | Yes | `3.5 GB` / `14 s` (RadixAttention priority when $\rho_{\text{eff}} \ge 0.25$) |
| `trtllm` | Discrete GPU (NVIDIA) | `bf16`, `fp8`, `nvfp4` | Yes | `4.5 GB` / `28 s` engine init (lower $\kappa_{\text{ovh}}$ kernel floor) |

#### D. Cold-Start Latency
For scale-to-zero or failover replacement, cold-start time must satisfy `max_cold_start_s`:
$$t_{\text{cold}} = t_{\text{container\_pull}} + \frac{M_{w, \text{node}}}{\text{BW}_{\text{nvme}}} + t_{\text{engine\_init}} \le t_{\text{cold, max}}$$
where $M_{w, \text{node}}$ is total weight bytes loaded from node NVMe and $t_{\text{engine\_init}}$ comes from the engine prior table above.

#### E. Empirical Calibration (`inform calibrate`)
Uncalibrated plans start at $\kappa = (1.0, 1.0, 1.0, 1.0)$ with a $\pm 18\%$ uncertainty band. Given $K$ measured benchmark points $\{(B_i, S_{\text{in}, i}, \bar{S}_i, y_i^{\text{meas}})\}$ from `vllm bench serve`, `guidellm`, or `genai-perf`, `pkg/calibrate` fits $\kappa$ per `(accelerator, engine, model_arch)` via bounded Non-Negative Least Squares:
$$\min_{\kappa \in [0.5,\, 2.5]^4} \sum_{i=1}^{K} \left( \frac{\hat{y}_i(\kappa) - y_i^{\text{meas}}}{y_i^{\text{meas}}} \right)^2$$
and replaces the default $\pm 18\%$ band with the empirical p95 relative residual.

---

### 5.4 Colocated vs. Disaggregated Prefill/Decode (P/D)

1. **Colocated Mode:** Prefill duty cycle $u_{\text{prefill}} = \lambda_{\text{rep}} \cdot \bar{t}_{\text{prefill, svc}}$ preempts decode iterations:
$$\text{ITL}_{\text{colocated}}(B) = \frac{\text{ITL}(B)}{1 - u_{\text{prefill}}}$$
*(Note: Under chunked prefill, $1 / (1 - u_{\text{prefill}})$ is a documented first-order upper-bound approximation prior to calibration; for interactive SLOs, $B^*$ is additionally capped at $\lfloor 0.85 \cdot B_{\max} \rfloor$ as a KV-admission guard against tail-length spikes.)*
2. **Disaggregated P/D Mode:** Dedicated Prefill ($R_P$) and Decode ($R_D$) replicas eliminate interference ($u_{\text{prefill}} \to 0$ on decode nodes), adding inter-node RDMA KV transfer latency to TTFT:
$$t_{\text{kv\_xfer}} = \frac{m_{\text{kv\_seq}}\!\left((1 - \rho_{\text{eff}}) S_{\text{in}}\right)}{\text{BW}_{\text{inter\_node}} \cdot \eta_{\text{rdma}}}, \qquad \text{TTFT}_{\text{disagg}} = \text{TTFT}_{\text{prefill\_pool}} + t_{\text{kv\_xfer}}$$
3. **Selection Rule:** Choose **Disaggregated P/D** iff:
   - Colocated mode degrades $\text{ITL}_{\text{p95}}$ past SLO ($u_{\text{prefill}} > 0.25$ and $S_{\text{in}} \ge 8192$), **and**
   - RDMA exists with $t_{\text{kv\_xfer}} \le 0.15 \cdot \text{SLO}_{\text{ttft}}$, **and**
   - Total GPUs for $(R_P, R_D)$ are $\le$ colocated GPUs (or strictly lower cost per SLO-compliant token).

---

### 5.5 Replica Sizing, HA/DR, Joint Fleet Capacity & Compound DAGs

1. **Active Replicas ($R_{\text{active}}$):** For `interactive`, $\lambda = \text{arrival\_rate\_rps}$; for `agentic`, $\lambda = \lambda_{\text{sessions}} \cdot N_{\text{turns}}$; for `local_workstation`, $B^* = \min(\text{concurrency}, B_{\max})$ and $R_{\text{active}} = 1$. Otherwise, let $B^* \le B_{\max}$ (capped at $\lfloor 0.85 \cdot B_{\max} \rfloor$ for interactive SLOs) be the largest batch satisfying $\text{ITL}_{\text{colocated}}(B^*) \le \text{SLO}_{\text{itl}}$, headroom $h = \text{target\_headroom\_pct} / 100$, and mean dwell time $W_{\text{req}} = \text{TTFT}_{\text{p50}} + \bar{S}_{\text{out}} \cdot \text{ITL}(B^*)$:
$$R_{\text{conc}} = \left\lceil \frac{\lambda \cdot m_{\text{peak}} \cdot W_{\text{req}}}{B^* \cdot (1 - h)} \right\rceil, \qquad R_{\text{tput, stream}} = \left\lceil \frac{\lambda \cdot m_{\text{peak}} \cdot \bar{S}_{\text{out}}}{\Theta_{\text{dec}}(B^*) \cdot (1 - h)} \right\rceil$$
For `batch` workloads finishing $N_{\text{req}}$ requests in $T_{\text{window}}$ hours with $\Theta_{\text{rep, total}}(B^*) = \Theta_{\text{dec}}(B^*) \cdot \frac{(1 - \rho_{\text{eff}})\bar{S}_{\text{in}} + \bar{S}_{\text{out}}}{\bar{S}_{\text{out}}}$:
$$R_{\text{tput, batch}} = \left\lceil \frac{N_{\text{req}} \cdot \left((1 - \rho_{\text{eff}})\bar{S}_{\text{in}} + \bar{S}_{\text{out}}\right)}{T_{\text{window}} \cdot 3600 \cdot \Theta_{\text{rep, total}}(B^*) \cdot (1 - h)} \right\rceil, \qquad R_{\text{active}} = \max(R_{\text{conc}}, R_{\text{tput}}, 1)$$

2. **Failure-Domain HA/DR ($R_{\text{total}}$):** Across $D$ failure domains with $d_{\text{drain}} = \text{max\_concurrent\_drain\_domains}$:
   - **`none` / `dev`:** $R_{\text{total}} = R_{\text{active}}$ (`none` is the default for `local_workstation`)
   - **`n_plus_1`:** $R_{\text{total}} = D \cdot \left\lceil \dfrac{R_{\text{active}}}{\max(D - 1 - d_{\text{drain}},\, 1)} \right\rceil$
   - **`active_active_2n`:** $R_{\text{total}} = 2 \cdot R_{\text{active}}$

3. **Zone Bin-Packing, `deployment_sharing` & Joint Fleet Capacity:** Within a single `isolation_zone` on nodes of $G_{\text{node}}$ GPUs:
   - When `deployment_sharing: dedicated`, each workload allocates dedicated nodes: $\text{Nodes}_{\text{used}}(w) = \left\lceil \frac{R_{\text{total}} \cdot G_{\text{rep}}}{G_{\text{node}}} \right\rceil$.
   - When `deployment_sharing: zone_shared` (and `policy.isolation.require_dedicated_mig_or_node` is `false`), fractional-node GPU workloads in the same zone pack GPUs onto shared pool nodes (`Nodes = ceil(sum GPUs / G_node)`). When `require_dedicated_mig_or_node: true`, non-MIG sharing is overridden to `dedicated`; NVIDIA MIG profiles (`gpu.mig.profiles` e.g. `3g.71gb`) scale compute/bandwidth proportionally (`g/7`) and pack by physical slice count.
   - Across every pool $p$, total allocated nodes must satisfy $\sum_{w \in p} \text{Nodes}_{\text{used}}(w) \le p.\text{total\_nodes}$; when greedy packing overflows a multi-pool zone, Stage B runs bounded backtracking across up to 12 `lowest_cost` workloads before reporting `FLEET_CAPACITY_EXCEEDED` and exact $\text{GPUs}_{\text{stranded}}$ / deficit counts ([ADR-006](../adrs/ADR-006-stage-b-greedy-packing-with-exact-fallback.md)).
   - CPU-only hosts/pools (`gpu == nil`) evaluate `llamacpp`/`ollama` (`-ngl 0`) against host RAM and DDR bandwidth with `CPU_ONLY_FALLBACK`.

4. **Compound DAG (Chains) Critical-Path Solver:** For DAG $G = (V, E)$ with entry rate $\lambda_{\text{entry}}$ and end-to-end budget $\text{SLO}_{\text{e2e}}$:
$$\lambda_v = \left(\sum_{(u \to v) \in E} \lambda_u\right) \cdot f_v, \qquad L_{\text{chain}}^{\text{p95}} = \max_{\pi \in \text{Paths}(G)} \sum_{v \in \pi} \left( L_v^{\text{p95}} + t_{\text{rpc}, v} \right) \le \text{SLO}_{\text{e2e}}$$
If $L_{\text{chain}}^{\text{p95}} > \text{SLO}_{\text{e2e}}$, the solver tightens the bottleneck stage's parallelism ($T \uparrow$) or batch size ($B^* \downarrow$) and re-solves until feasible or reports `CHAIN_SLO_INFEASIBLE`.

---

### 5.6 Economics, Request-Bounded TCO & Break-Even

1. **Monthly Cost per Node ($C_{\text{node, mo}}$):**
   - **On-Prem CapEx:** With $K = \text{capex.node\_purchase\_cost}$, $r = \text{wacc\_pct}/100$, $r_{\text{mo}} = r / 12$, and $m_{\text{maint}} = \text{annual\_hardware\_maintenance\_pct}/100$:
$$C_{\text{capex, mo}} = K \cdot \frac{r_{\text{mo}}(1 + r_{\text{mo}})^{12Y}}{(1 + r_{\text{mo}})^{12Y} - 1}, \qquad C_{\text{opex, mo}} = \frac{K \cdot m_{\text{maint}}}{12} + P_{\text{kw}} \cdot \gamma_{\text{pue}} \cdot (730 \, p_{\text{kwh}} + p_{\text{colo}}) + \frac{C_{\text{fte}}}{12 \, n_{\text{fte}}}$$
$$C_{\text{node, mo}} = C_{\text{capex, mo}} + C_{\text{opex, mo}}$$
   - **Hourly / BYOC Lease:** With $d_{\text{commit}} = \text{commitment\_discount\_pct}/100$: $C_{\text{node, mo}} = 730 \cdot G_{\text{node}} \cdot p_{\text{gpu\_hr}} \cdot (1 - d_{\text{commit}})$ (or $730 \cdot p_{\text{node\_hr}} \cdot (1 - d_{\text{commit}})$ via `node_hourly_rate` for CPU-only pools)
   - **Backfill Sharing:** When `economics.spec.backfill_schedule` pairs an overnight `batch` workload with daytime `interactive` nodes, only incremental energy/opex (not duplicate node CapEx) is charged to the batch tier.

2. **Effective Cost per 1M Blended Tokens at Utilization $u$:**
Rather than scaling decode speed linearly across prefill-heavy prompts, sustainable per-replica request rate is bounded by decode throughput, prefill capacity, and KV concurrency dwell time:
$$\lambda_{\text{cap}}(B^*) = \min\!\left(\frac{\Theta_{\text{dec}}(B^*)}{\bar{S}_{\text{out}}},\; \frac{1}{\bar{t}_{\text{prefill, svc}}},\; \frac{B^*}{W_{\text{req}}}\right), \qquad \Theta_{\text{rep, blended}}(B^*) = \lambda_{\text{cap}}(B^*) \cdot (\bar{S}_{\text{in}} + \bar{S}_{\text{out}})$$
$$C_{\text{fleet, mo}} = \text{Nodes}_{\text{used}} \cdot C_{\text{node, mo}}, \qquad \text{Tokens}_{\text{mo}}(u) = u \cdot R_{\text{active}} \cdot \Theta_{\text{rep, blended}}(B^*) \cdot 2.628 \times 10^6$$
$$\text{Cost per 1M Tokens}(u) = \frac{C_{\text{fleet, mo}}}{\text{Tokens}_{\text{mo}}(u) / 10^6}$$

3. **Break-Even Utilization vs. API Baselines:** Evaluated for every baseline in `workload.baseline_refs` (defaulting to all entries in `economics.spec.baselines`):
$$P_{\text{api}} = \frac{\bar{S}_{\text{in}}(1 - \rho_{\text{eff}}) p_{\text{in}} + \bar{S}_{\text{in}}\rho_{\text{eff}} p_{\text{cached}} + \bar{S}_{\text{out}} p_{\text{out}}}{\bar{S}_{\text{in}} + \bar{S}_{\text{out}}}, \qquad u_{\text{breakeven}} = \frac{C_{\text{fleet, mo}}}{P_{\text{api}} \cdot R_{\text{active}} \cdot \Theta_{\text{rep, blended}}(B^*) \cdot 2.628}$$

---

### 5.7 Solver Search Algorithm & Optimization Objective

`pkg/solver` executes a deterministic two-stage search:

**Stage A — Per-Workload Candidate Generation & Scoring:**
1. **Zone & Context Filter:** Select pools matching `workload.isolation_zone` (or all local pools in `local_workstation` mode); prune candidate models whose native catalog `max_position_embeddings < workload.tokens.max_context_len`.
2. **Candidate Generation:** Enumerate `(model, weight_fmt, kv_dtype, engine, (D_attn, T, P, E), alpha_gpu)` tuples permitted by the Engine Capability Table (Section 5.3C), where $D_{\text{attn}} \cdot T$ divides `gpus_per_node` (or spans nodes) and $E \mid D_{\text{attn}} \cdot T$ for MoE ($E=1$ for dense).
3. **Early Policy Pruning:** If `policy.yaml` is supplied, run `PolicyEvaluator.Evaluate` on static metadata before heavy math, recording `candidate_audit.blocked` and `candidate_audit.waiver_required`.
4. **Memory, Offload & Cold-Start Feasibility:** Compute $B_{\max}$ (plus $\alpha_{\text{gpu}}$ if local offload is enabled) and $t_{\text{cold}}$; prune infeasible tuples.
5. **SLO & Mode Evaluation:** Sweep $B \in [1, B_{\max}]$ (capped at $\lfloor 0.85 B_{\max} \rfloor$ for interactive SLOs) to find $B^*$ meeting $\text{TTFT}_{\text{p95}}$ and $\text{ITL}_{\text{p95}}$ under colocated mode and (if eligible) disaggregated P/D mode; compute $R_{\text{active}}$, $R_{\text{total}}$, and $\text{Nodes}_{\text{used}}$.
6. **Ranking & Selection Policy:** Sort feasible `PASS` candidates by `monthly_total_fleet_cost` ascending (or `itl_p95_ms` ascending when `economics.yaml` is omitted), with deterministic tie-breakers: `ttft_p95_ms` ascending, `stranded_gpus` ascending, engine preference (`sglang` < `vllm` < `trtllm` < `mlx` < `llamacpp` < `ollama` when uncalibrated), and `model.id` lexicographic. Honor `selection_policy`: `lowest_cost` picks the top candidate across all models; `per_model_compare` returns the optimal placement for **each** candidate model.

**Stage B — Joint Fleet Allocation & Zone Bin-Packing:**
Assign Stage A selections across pools while enforcing `deployment_sharing` (`dedicated` vs. `zone_shared`), verifying $\sum_{w \in p} \text{Nodes}_{\text{used}}(w) \le p.\text{total\_nodes}$ for every pool. Emit `fleet_allocation_summary` or fall back to alternative feasible placements (emitting `FLEET_CAPACITY_EXCEEDED` with the exact node/GPU shortfall if no joint packing fits).

---

### 5.8 Worked Verification Check (`analyst-copilot`)

Verifying `Qwen/Qwen2.5-72B-Instruct` (`fp8` weights + `fp8` KV, `sglang`, `tp=2`, $N_{\text{total}} = 72.7\text{B}$, $L=80, n_{\text{kv}}=8, d_h=128$) on `pool-h200-restricted` (`NVIDIA H200 SXM 141GB`, `dc-eu-az1`/`az2`, $D=2, d_{\text{drain}}=0$) reconciles directly to Section 4.5 (`plan.lock.json`):

| Step | Calculation | Result |
| :--- | :--- | :--- |
| **Weights / GPU** | $(72.7 \times 1.02) / 2$ | `37.08 GB` |
| **KV Pool / GPU** | $126.90 - 37.08 - 2.00\text{ (act)} - 3.50\text{ (ovh)}$ | `84.32 GB` |
| **Max Concurrency (p95)** | $m_{\text{kv\_gpu}} = 81{,}920\text{ B/tok}$; $S_{\text{priv}} = 0.65(16384) + 1536 = 12{,}186\text{ tok} \implies 1.038\text{ GB/seq}$ | `80 seqs` |
| **Target Batch & ITL** | At $B^* = 48$, $M_{\text{step}} = 37.08 + 18.12 = 55.20\text{ GB} \implies 14.38\text{ ms}$ HBM + TP/ovh $\approx 16.45\text{ ms}$; with $u_{\text{prefill}} \approx 0.367 \implies 16.45 / (1 - 0.367)$ | `26.0 ms` (`1846 tok/s`) |
| **Active & HA Replicas** | $\lceil (9.0 \times 512)/(1846 \times 0.80)\rceil = 4$ active; $R_{\text{total}} = 2 \cdot \lceil 4 / 1 \rceil$ | `4 active`, `8 total` (`2 nodes`) |
| **Node Monthly Cost** | CapEx annuity $\$8{,}300.39$ + Maint $\$1{,}700.00$ + Power/Colo $\$3{,}679.34$ + FTE $\$763.89$ | `$14,443.63 / node` (`$28,887.25` total) |
| **Cost / 1M Blended Tok** | $\lambda_{\text{cap}} = \min(3.606,\, 6.135,\, 48/13.49) = 3.558\text{ req/s} \implies \Theta_{\text{blended}} = 16{,}394\text{ tok/s}$; at $u = 0.30$: $28{,}887.25 / (0.30 \times 4 \times 16{,}394 \times 2.628)$ | `$0.56 / 1M` (`u_breakeven = 0.24` sovereign, `0.05` frontier) |

---

## 6. Security, Auditability & Consultancy Workflows

| Workflow | Command | Governance / InfoSec Value | Consultancy / Dev Value |
| :--- | :--- | :--- | :--- |
| **Zero-Config Local** | `inform local --model Qwen/Qwen2.5-32B-Instruct` | Runs offline against local Apple Silicon / GPU probe with zero telemetry. | Gives engineers instant quant/offload/tok-s sizing using the same solver. |
| **Offline Model Import** | `inform catalog import-hf --config cfg.json` -> `--catalog-models` | Imports dense/MoE/MLA/SWA metadata (`n_shared_experts`, `tie_word_embeddings`) with explicit SHA-256 pinning for `--strict`. | Unblocks new open-weight releases without waiting for upstream catalog drops. |
| **Sanitized Probe** | `inform probe --redact` *(K8s/Slurm v0.2)* | Strips hostnames, IPs, cluster IDs, and node labels; preserves GPU/NVLink/PCIe/AZ topology. | Enables off-site modeling without customer network exposure. |
| **Strict Policy & DAG Gate** | `inform verify --strict -f inform.yaml` | Blocks unpinned digests, unapproved licenses, below-FP8 eval gaps, expired waivers, pool overflow, or chain SLO breaches. | Catches compliance and capacity blockers in CI rather than week-10 delivery. |
| **Calibration Loop** | `inform calibrate fit --bench telemetry.json --out calib.json` -> `--calibration` | Grounds latency predictions per `"chip\|engine\|architecture"` in internal telemetry before procurement sign-off. | Replaces hand-wavy benchmark spreadsheets with reproducible NNLS profiles. |
| **Multi-Target Emission** | `inform plan -f inform.yaml --emit out/` | Generates Governance ADR, Helm values (`shmSizeGi`, `startupProbe`, `HF_HUB_OFFLINE`), AIBrix `PodAutoscaler`/`StormService`, DAG stage configs, flat Day-0 eval, and `ICAP` IR. | Eliminates advisory-to-platform translation drift ([ADR-010](../adrs/ADR-010-day0-planner-vs-day2-control-planes.md)). |

---

## 7. Phased Roadmap & Open Decisions

> **Product sequencing lives in the repo root:** [ROADMAP.md](../../ROADMAP.md), [MILESTONES.md](../../MILESTONES.md), [FEATURES.md](../../FEATURES.md).  
> Positioning: **Terraform for inference capacity** / **Docker for runnable plans** — local golden path first; enterprise manifests are progressive add-ons on the same engine.

### 7.1 Delivery Milestones (summary)

| Release | Scope | Exit Criteria |
| :--- | :--- | :--- |
| **v0.1** | Static `6.6 MB` Go binary (`CGO_ENABLED=0`); zero-YAML `inform local` + `inform ui` (unified memory, GGUF/MLX, offload, CPU-only fallback); GateList + `require_eval_gate_below_fp8` + waivers; Stage A (MoE, MIG, `PP`, P/D crossover, prefix-routing guardrail) + Stage B (zone packing, bounded backtracking, hardened DAGs); RFC 8785 `plan.lock.json`; `calibrate fit --out` + `--calibration`; `catalog import-hf` + `--catalog-models`; Helm + AIBrix CRDs + DAG stages + flat Day-0 + `ICAP` IR. | Offline `plan` + Section 5.8 math (`~2.8 ms/op`); local `<15 ms`; `verify --strict` chain + policy gates; 0 egress; see [MILESTONES.md](../../MILESTONES.md) M1. |
| **v0.2** | Local TUI / optional `inform run`; `probe --source k8s --redact`; `sweep`; embedded OPA v1; **separate signed catalog repo** + freshness SLOs; Track 1 empirical accuracy (`EVAL-DEV-01..10`) as release gate. | Redaction leak = 0; Track 1 accuracy gates on ground-truth runtimes; see [MILESTONES.md](../../MILESTONES.md) M2. |
| **v0.3** | Automated `calibrate` runner wrappers (`vllm bench` / `guidellm`); heterogeneous per-workload multi-pool P/D split; versioned Go SDK; WASM (`wazero`) / JSON-stdio hooks; cosign lock attestation; optional MILP Stage B for `>12` workloads. | &lt;10% p95 held-out residual on H200/L40S; see [MILESTONES.md](../../MILESTONES.md) M3. |

### 7.2 Decisions

| Topic | Status |
| :--- | :--- |
| **Module path / domain** | Open — confirm org + `inform.io/v1alpha1` module path. |
| **Policy engine** | **Resolved:** GateList + `waivers.yaml` in **v0.1**; embed OPA v1 in **v0.2**. |
| **Catalog repo** | **Resolved:** split signed catalog in **v0.2**; binary pins digest. |
| **Hook transport (v0.3+)** | Prefer **WASM (`wazero`)** with JSON-stdio fallback; defer gRPC `go-plugin`. |
| **Stage B packing** | Greedy + bounded multi-pool backtracking in `v0.1`; optional MILP (`>12` workloads) in `v0.3+` ([ADR-006](../adrs/ADR-006-stage-b-greedy-packing-with-exact-fallback.md)). |
