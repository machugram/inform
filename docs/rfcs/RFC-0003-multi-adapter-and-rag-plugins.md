# RFC-0003: Multi-Adapter Serving, Extensible RAG Plugins & External Operator Seam

| Metadata | Value |
| :--- | :--- |
| **Document ID** | RFC-0003 (v1.0) |
| **Extends** | [RFC-0001: `inform` Architecture, Schemas & Math Spec](RFC-0001-inform-architecture.md) · [ADR-010: Day-0 Compiler vs. Day-2 Control Planes](../adrs/ADR-010-day0-planner-vs-day2-control-planes.md) |
| **API Version** | `inform.io/v1alpha1` |
| **Status** | Draft for Architecture & Engineering Review |
| **Scope** | Multi-LoRA Adapter Multiplexing, Custom RAG `StagePlugin` Contract, External Kubernetes Operator Integration Seam |

---

## 1. Motivation & Project Boundary

Organizations running private or sovereign AI rarely deploy twelve separate 70B models—they deploy **one audited base model** paired with **dozens of domain-fine-tuned LoRA/DoRA adapters**, fronted by **custom RAG pipelines** (proprietary hybrid search, document entitlement/ACL filters, PII scrubbers, and rerankers).

### Architectural Boundary: `inform` vs. External Kubernetes Operator
`inform` and any Kubernetes reconciliation operator are **strictly separate projects**:
- **`inform` (this project):** Owns offline discovery (`probe`), governance evaluation (`policy`), memory/roofline/swap/DAG math (`solver`), calibration (`calibrate`), TCO (`economics`), and deterministic emission (`plan.lock.json`, engine configs, manifests).
- **External Kubernetes Operator (separate repo):** Owns Custom Resource controllers (`BaseModelPool`, `ModelAdapter`, `InferencePipeline`), pod lifecycle, dynamic LoRA loading/unloading calls, and adapter-aware gateway routing.

```mermaid
flowchart LR
    subgraph EXT["External K8s Operator Project"]
        OP["Controller Loop (controller-runtime)"]
        GW["Adapter-Aware Gateway (llm-d / Envoy)"]
    end

    subgraph INF["inform Project (Pure Go SDK or CLI)"]
        SDK["sdk/go (Solve, EvaluatePolicy, PackAdapters)"]
        PLUG["StagePlugin Registry (Custom RAG Plugins)"]
        LOCK["plan.lock.json (GitOps Audit Artifact)"]
    end

    OP -- "1. In-process Go call (no CLI/FS)" --> SDK
    SDK -- "2. Evaluates custom RAG stages" --> PLUG
    SDK -- "3. Returns packing, KV budget, HA & swap risk" --> OP
    LOCK -. "Alternative: GitOps CI hand-off" .-> OP
    OP -- "4. Reconciles LoRA pods & routes" --> GW
```

To support this clean separation without duplicating math or policy logic, `inform` exposes two integration seams:
1. **Pure In-Process Go SDK (`sdk/go`):** Side-effect-free `Solve`, `EvaluatePolicy`, and `PackAdapters` entrypoints with zero CLI, `stdout`, or local filesystem assumptions so an operator can `go get` `inform` directly.
2. **GitOps Artifact Hand-Off:** CI pipelines run `inform plan` + `inform emit`, writing a signed `plan.lock.json` and engine/CRD manifests for GitOps controllers to reconcile.

---

## 2. Multi-Adapter (Multi-LoRA) Schema Extensions

### 2.1 `workload.yaml` (`spec.adapter_groups[]`)

**Contract & Validation Invariants:**
- Every adapter in a group MUST share `base_model`, `base_model_sha256`, and `isolation_zone`.
- `routing.adapter_affinity_hit_rate` ($p_{\text{hit, gpu}} \in [0, 1]$) models the gateway's ability to route requests for an adapter to replicas where that adapter is already hot in HBM.
- `max_gpu_loras` MUST be $\ge 1$ and $\le \text{len}(\text{adapters})$.

```yaml
name: multi-adapter-enterprise-workloads

defaults:
  resilience:
    availability_tier: n_plus_1
    failure_domain_scope: zone
    target_headroom_pct: 20
    max_cold_start_s: 90
    kv_sizing_quantile: p95

adapter_groups:
  - id: qwen72b-domain-suite
    zone: restricted-tier
    base_model: "Qwen/Qwen2.5-72B-Instruct"
      base_model_sha256: "9f8e7d6c5b4a...1122"
      quantization: fp8
      kv_cache_dtype: fp8
      routing:
        adapter_affinity_hit_rate: 0.96   # Gateway sticky/prefix-aware adapter routing
        max_gpu_loras: 12                 # Hot HBM slots per replica
        max_cpu_loras: 32                 # Warm host RAM slots per replica
      adapters:
        - id: contract-extractor-v3
          adapter_sha256: "1a2b3c4d...aa01"
          rank: 32
          target_modules: ["q", "k", "v", "o", "gate", "up", "down"]
          arrival_rate_rps: 0.5
          peak_multiplier: 1.5
          tokens:
            input_p50: 4096
            input_p95: 16384
            output_p50: 512
            output_p95: 1536
            max_context_len: 32768
          prefix_cache_hit_rate: 0.35
          slo:
            ttft_p95_ms: 800
            itl_p95_ms: 35
          data_classification: confidential
        # ... 11 additional rank-32 adapters totaling 6.0 req/s steady (9.0 req/s peak)
```

### 2.2 `policy.yaml` (`spec.multi_adapter`)

**Contract & Validation Invariants:**
- `allow_shared_base_across_zones: false` is a hard default; multiplexing adapters across different `isolation_zone`s is forbidden unless explicitly overridden.
- `require_parent_base_sha256_match: true` prevents an unpinned base-model upgrade from silently invalidating fine-tuned adapter weights.

```yaml
spec:
  multi_adapter:
    allow_shared_base_within_zone: true
    allow_shared_base_across_zones: false
    require_parent_base_sha256_match: true
    max_adapters_per_replica: 16
    require_eval_gate_per_adapter: true
    allow_untrusted_adapter_weights: false
```

### 2.3 `plan.lock.json` (`adapter_group_recommendations[]`)

Captures the shared base placement, GPU/CPU LoRA slot memory budget, swap-miss latency impact, and concrete GPU/TCO savings relative to dedicated single-model deployments:

```json
{
  "adapter_group_recommendations": [
    {
      "group_id": "qwen72b-domain-suite",
      "adapter_count": 12,
      "base_model": "Qwen/Qwen2.5-72B-Instruct",
      "base_model_sha256": "9f8e7d6c5b4a...1122",
      "placement": {
        "pool_id": "pool-h200-restricted",
        "isolation_zone": "restricted-tier",
        "engine": "vllm",
        "parallelism": { "tp": 2, "pp": 1, "ep": 1, "dp": 1 },
        "gpus_per_replica": 2,
        "replicas_active": 4,
        "replicas_ha_total": 8,
        "total_gpus_allocated": 16,
        "max_gpu_loras": 12,
        "max_cpu_loras": 32
      },
      "memory_per_gpu_gb": {
        "usable_vram": 126.90,
        "base_weights": 37.08,
        "hot_adapters_hbm": 5.05,
        "activations": 2.00,
        "runtime_overhead": 3.50,
        "kv_cache_pool": 79.27,
        "max_concurrent_seqs_p95": 76
      },
      "performance_estimate": {
        "ttft_p95_ms": 768,
        "itl_p95_ms": 27.6,
        "swap_penalty_p95_ms": 0.0,
        "sgmv_decode_overhead_ms": 1.6
      },
      "multiplexing_savings": {
        "dedicated_gpus_equivalent": 48,
        "shared_base_gpus": 16,
        "gpu_savings_pct": 66.7,
        "monthly_dedicated_cost_usd": 86661.75,
        "monthly_shared_cost_usd": 28887.25,
        "monthly_tco_savings_usd": 57774.50
      }
    }
  ]
}
```

---

## 3. Exact Multi-Adapter Mathematical Specification

### 3.1 Per-Adapter Memory & Three-Tier Slot Hierarchy

For a LoRA adapter $a$ with rank $r_a$, precision $b_{\text{lora}}$ (`2.0` bytes for BF16/FP16), and adapted linear projections $\mathcal{M}_a$ across $L$ layers, each projection $m \in \mathcal{M}_a$ adds $r_a (d_{\text{in}, m} + d_{\text{out}, m})$ parameters ($A \in \mathbb{R}^{d_{\text{in}} \times r_a}$, $B \in \mathbb{R}^{r_a \times d_{\text{out}}}$). Sharded across $(T, P)$:

$$M_{\text{lora}, a} = \frac{L \cdot r_a \cdot b_{\text{lora}}}{T \cdot P} \sum_{m \in \mathcal{M}_a} \left( d_{\text{in}, m} + d_{\text{out}, m} \right)$$

The serving engine reserves $K_{\text{gpu}}$ (`max_gpu_loras`) hot slots in GPU HBM and $K_{\text{cpu}}$ (`max_cpu_loras`) warm slots in host RAM:

$$M_{\text{lora\_hbm}} = K_{\text{gpu}} \cdot \max_{a \in \mathcal{G}} M_{\text{lora}, a}, \qquad M_{\text{lora\_ram}} = K_{\text{cpu}} \cdot T \cdot P \cdot \max_{a \in \mathcal{G}} M_{\text{lora}, a}$$

**Constraints:**
1. **KV Pool Deduction:** $M_{\text{kv\_pool}} = M_{\text{usable}} - M_w - M_{\text{lora\_hbm}} - M_{\text{act}} - M_{\text{ovh}}$ (directly reducing $B_{\max}$).
2. **Host RAM Ceiling:** $M_{\text{lora\_ram}}$ per node MUST satisfy $N_{\text{rep/node}} \cdot M_{\text{lora\_ram}} \le u_{\text{ram}} \cdot M_{\text{sys\_ram}}$ (default $u_{\text{ram}} = 0.50$).

### 3.2 Adapter Swap Penalty ($\Delta \text{TTFT}_{\text{swap}}$)

Let $p_{\text{hit, gpu}}$ be `adapter_affinity_hit_rate` and $p_{\text{hit, cpu}}$ be the warm host-RAM hit rate among HBM misses:
- **Warm swap (Host RAM $\to$ HBM over PCIe):** $t_{\text{pcie}} = \dfrac{M_{\text{lora}, a}}{\text{BW}_{\text{pcie}} \cdot \eta_{\text{pcie}}}$
- **Cold swap (NVMe $\to$ Host RAM $\to$ HBM):** $t_{\text{nvme}} = \dfrac{T \cdot P \cdot M_{\text{lora}, a}}{\text{BW}_{\text{nvme}}} + t_{\text{pcie}}$

Expected swap penalty added to mean TTFT:
$$\mathbb{E}[\Delta\text{TTFT}_{\text{swap}}] = (1 - p_{\text{hit, gpu}}) \cdot \left[ p_{\text{hit, cpu}} \cdot t_{\text{pcie}} + (1 - p_{\text{hit, cpu}}) \cdot t_{\text{nvme}} \right]$$

**p95 Tail Rule:** If $(1 - p_{\text{hit, gpu}}) \ge 0.05$ (i.e., miss rate exceeds 5%), the solver adds the full unamortized $t_{\text{pcie}}$ (or $t_{\text{nvme}}$ if $(1 - p_{\text{hit, gpu}})(1 - p_{\text{hit, cpu}}) \ge 0.05$) directly to $\text{TTFT}_{\text{p95}}$; otherwise $\Delta\text{TTFT}_{\text{swap, p95}} = 0$ (as when $p_{\text{hit, gpu}} = 0.96$).

### 3.3 Heterogeneous Batch Decode Overhead (SGMV / Punica)

When a batch of size $B$ spans $K_{\text{batch}} \le \min(B, K_{\text{gpu}})$ distinct active adapters, segmented gather matrix-vector (SGMV) kernels add non-coalesced adapter reads and kernel dispatch overhead:

$$\Delta\text{ITL}_{\text{lora}}(B, K_{\text{batch}}) = \kappa_{\text{lora}} \cdot \left( K_{\text{batch}} \cdot t_{\text{sgmv\_launch}} + \frac{K_{\text{batch}} \cdot M_{\text{lora, avg}}}{\text{BW}_{\text{eff}}} \right)$$

$$\text{ITL}_{\text{multi\_lora}}(B) = \text{ITL}_{\text{colocated}}(B) + \Delta\text{ITL}_{\text{lora}}(B, K_{\text{batch}})$$

`inform calibrate` fits $\kappa_{\text{lora}}$ from empirical multi-LoRA telemetry alongside $(\kappa_{\text{comp}}, \kappa_{\text{mem}}, \kappa_{\text{comm}}, \kappa_{\text{ovh}})$.

### 3.4 Worked Verification Check (`qwen72b-domain-suite`)

Using `Qwen/Qwen2.5-72B-Instruct` (`L=80, H=8192, I=29568, n_q=64, n_kv=8, d_h=128`, `tp=2`) on `pool-h200-restricted` (`NVIDIA H200 SXM 141GB`, `$14,443.63 / node/mo` per RFC-0001 Section 5.8):
- **All-linear rank-32 LoRA (`q,k,v,o,gate,up,down`):** $\sum (d_{\text{in}} + d_{\text{out}}) = 51{,}200 + 113{,}280 = 164{,}480$ per layer $\implies M_{\text{lora, gpu}} = \frac{80 \times 32 \times 164{,}480 \times 2}{2} = 421.07\text{ MB/GPU}$.
- **12 Hot HBM Slots:** $M_{\text{lora\_hbm}} = 12 \times 0.42107 = 5.05\text{ GB/GPU}$.
- **Remaining KV Pool:** $126.90 - 37.08 - 5.05 - 2.00 - 3.50 = 79.27\text{ GB/GPU} \implies B_{\max} = 76$ p95 seqs.
- **Multiplexed vs. Dedicated:** Serving all 12 adapters (`0.5 req/s` each $\implies 6.0\text{ req/s}$ steady, `9.0 req/s` peak) on one shared base pool requires `4 active / 8 HA replicas = 16 GPUs (2 nodes = $28,887.25/mo)`. Deploying 12 isolated `n_plus_1` base pools requires at least `2 active/HA replicas x 2 GPUs x 12 = 48 GPUs (6 nodes = $86,661.75/mo)`, yielding **66.7% GPU reduction (`$57,774.50/mo` savings)**.

---

## 4. Extensible Custom RAG `StagePlugin` Architecture

Enterprise RAG architectures vary widely—custom vector/hybrid stores (OpenSearch, Qdrant, Milvus, pgvector), document-level ACL/entitlement filters, PII redaction sidecars, and domain chunkers. Rather than hardcoding RAG types, `inform` models custom pipeline stages via a `StagePlugin` interface (Go SDK in-process, with optional sandboxed WASM via `wazero` or JSON-stdio hooks in `v0.3+` matching RFC-0001 Section 3).

### 4.1 Token-Injection Coupling Contract

A custom RAG stage affects downstream GPU sizing in two ways: it consumes **end-to-end latency budget** and it **injects tokens** into the downstream LLM/adapter prompt. `StagePlugin.Evaluate` returns both resource sizing and a `TokenInjection` delta so the Chain solver updates the downstream LLM's $S_{\text{in}}$ and $\rho_{\text{eff}}$ automatically:

```go
package sdk

import "context"

// StagePlugin extends inform's Chain DAG solver with custom RAG, ACL, or preprocessing stages.
type StagePlugin interface {
    Type() string // e.g. "custom-hybrid-rag", "entitlement-acl-filter", "pii-redactor"
    Validate(cfg StageConfig) error
    Evaluate(ctx context.Context, req StageEvalRequest) (*StageEstimate, error)
    Emit(ctx context.Context, req StageEmitRequest) ([]EmittedFile, error)
}

type StageEstimate struct {
    ReplicasActive      int
    ReplicasHATotal     int
    CPUAllocated        float64
    RAMAllocatedGB      float64
    GPUsAllocated       int
    LatencyP50Ms        float64
    LatencyP95Ms        float64
    RPCOverheadMs       float64
    DownstreamInjection *TokenInjection // nil for pass-through stages
}

type TokenInjection struct {
    InjectedInputP50       int     // Added to downstream LLM input_p50
    InjectedInputP95       int     // Added to downstream LLM input_p95
    DeltaPrefixCacheHit    float64 // Adjustments to downstream prefix_cache_hit_rate
    FanoutMultiplier       float64 // Multiplier applied to downstream arrival rate
}
```

### 4.2 Usage in `workload.yaml` Chains

```yaml
  chains:
    - id: custom-entitled-rag
      isolation_zone: restricted-tier
      entry_arrival_rate_rps: 20.0
      end_to_end_slo_ms: 2200
      stages:
        - id: doc-acl-and-hybrid-retrieve
          type: plugin
          plugin_id: "org/entitled-opensearch-rag:v1.2"
          depends_on: []
          config:
            top_k: 12
            chunk_tokens: 450
            acl_lookup_cache_hit: 0.90
            shards: 6
          slo_budget_ms: 140

        - id: adapter-answer-generator
          type: model_adapter_ref
          depends_on: ["doc-acl-and-hybrid-retrieve"]
          adapter_group: qwen72b-domain-suite
          adapter_id: contract-extractor-v3
          # Downstream input tokens automatically incorporate TokenInjection (+5400 p95 tokens)
          slo_budget_ms: 1850
```

During Chain solving, `inform` computes the critical path across all stages including plugin retrieval, adapter swap risk, and SGMV decode latency:

$$L_{\text{chain}}^{\text{p95}} = \max_{\pi \in \text{Paths}(G)} \sum_{v \in \pi} \left( L_v^{\text{p95}} + t_{\text{rpc}, v} \right) \le \text{SLO}_{\text{e2e}}$$

If increasing `top_k` in the custom RAG plugin pushes `InjectedInputP95` beyond the LLM's KV cache capacity or `SLO_e2e`, `inform` flags the exact coupling bottleneck before deployment.

---

## 5. Open Decisions for RFC-0003

1. **Adapter Grouping Granularity:** Confirm whether an `adapter_group` maps 1:1 to a single serving pool (`BaseModelPool` in external operators) or can span multiple pools during phased migrations.
2. **Default Swap Tail Policy:** Confirm the 5% miss-rate threshold ($(1 - p_{\text{hit, gpu}}) \ge 0.05$) for adding full PCIe/NVMe swap latency to `TTFT_p95`.
3. **Out-of-Process `StagePlugin` Discovery:** Standardize plugin discovery via `INFORM_PLUGIN_PATH` + SHA-256 allowlist in `policy.yaml` (using WASM `wazero` or JSON-stdio matching RFC-0001 Section 7.2) so air-gapped environments never execute unverified stage plugins.
