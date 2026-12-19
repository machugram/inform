# Manifest Reference (`*.yaml`)

`inform` uses **one** flat, Compose/Terraform-style YAML schema directly bound to internal structs. Physical topology and governance gates remain explicit where they affect safety; only immutable hardware silicon specs resolve from the pinned catalog.

- **Local devs:** no YAML is required — run `inform ui` or `inform local`.
- **Custom workstations / small clusters:** 2 files (`fleet.yaml` + `workload.yaml`).
- **Regulated production / FinOps CI:** add `inform.yaml`, `policy.yaml`, `waivers.yaml`, and `economics.yaml`.

---

## Global Conventions & Units

| Convention | Rule | Example |
| :--- | :--- | :--- |
| **Percentages (`*_pct`)** | Always `0..100` | `target_headroom_pct: 20`, `wacc_pct: 8.0` |
| **Fractions / rates (`prefix_hit`, `intra_tenant`, `utilization_scenarios`)** | Always `0..1` | `prefix_hit: 0.35`, `utilization_scenarios: [0.15, 0.30]` |
| **Memory & disk capacity** | Decimal GB (`10^9` bytes) | `vram_gb: 128`, `ram_gb: 2048` |
| **NIC link speeds (`nic_gbps`)** | Gbps (`10^9` bits/s) per NIC | `nics: 8, nic_gbps: 400` |
| **Storage read bandwidth (`storage_gbps`)** | Decimal GB/s (`10^9` bytes/s) | `storage_gbps: 24` |
| **Latency & time** | Milliseconds (`*_ms`) or seconds (`*_s`) | `ttft_p95_ms: 800`, `max_cold_start_s: 90` |

### What resolves vs. what stays explicit
- **Catalog silicon lookup (no boilerplate):** Given `gpu.chip` (and optional `form_factor` / `vram_gb`), `vendor`, `memory_architecture`, `vram_gb`, `hbm_bandwidth_gbps`, and `compute_tflops` resolve from the pinned catalog (`inform catalog list`).
- **Domain list derivation (no repetition):** `failure_domains.domains` derives automatically from the `nodes_by_domain` keys across `pools[]` when omitted.
- **Always explicit:** `intra_node` (`type` + `domain_size`) is **required** whenever `gpu.count > 1` so PCIe cliffs cannot hide behind guessed NVLink defaults, and `policy.yaml` spells out every active governance rule directly without hidden preset templates.

---

## 1. `inform.yaml` — Project Root *(optional)*

Ties manifests, pinned catalog ID, and output targets together for `inform plan -f inform.yaml` and `inform verify --strict -f inform.yaml`.

```yaml
name: sovereign-regulated-2026

fleet: ./fleet.yaml
workload: ./workload.yaml
policy: ./policy.yaml                 # Optional
waivers: ./waivers.yaml               # Optional
economics: ./economics.yaml           # Optional
calibration: ./calib.json             # Optional; fitted kappa multipliers (--calibration)

catalog:
  id: inform-official-2026-12
  allow_network_sync: false
  models_overlay: ./models.json       # Optional; imported HF or custom ModelSpec cards (--catalog-models)

output:
  lockfile: ./plan.lock.json
  emit_dir: ./out
  exporters: [adr, sglang-helm, aibrix, day0-eval]
```

| Field | Required | Default | Notes |
| :--- | :---: | :--- | :--- |
| `fleet`, `workload` | Yes | — | Resolved relative to `inform.yaml`'s directory. |
| `policy`, `waivers`, `economics`, `calibration` | No | empty | Omit for permissive/unpriced/uncalibrated planning (or pass via `--calibration`). |
| `catalog.models_overlay` | No | empty | Path to imported HF `config.json` or `ModelSpec[]` JSON (or pass via `--catalog-models`). |
| `catalog.allow_network_sync` | No | `false` | Core planning never makes network syscalls. |

---

## 2. `fleet.yaml` — Hardware Pools & Topology

Minimal workstation example ([`examples/local-workstation/fleet.yaml`](../examples/local-workstation/fleet.yaml)):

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

Multi-pool regulated cluster ([`examples/sovereign-regulated/fleet.yaml`](../examples/sovereign-regulated/fleet.yaml)):

```yaml
name: sovereign-regulated-prod
environment: on_prem_airgapped
jurisdiction: EU
air_gapped: true
failure_domains:
  topology_key: topology.kubernetes.io/zone

pools:
  - id: pool-h200-restricted
    zone: restricted-tier
    provider: on_prem
    nodes_by_domain: { dc-eu-az1: 3, dc-eu-az2: 3 }
    gpu: { chip: H200, form_factor: SXM, count: 8 }     # vendor/141GB from catalog
    cpu: { cores: 128, ram_gb: 2048, numa_nodes: 2 }
    intra_node: { type: nvlink_nvswitch_gen4, domain_size: 8 }
    inter_node: { type: infiniband_ndr, nics: 8, nic_gbps: 400, rdma: true }
    storage_gbps: 24

  - id: pool-cpu-orchestration                          # Omit gpu: for CPU-only pools
    zone: shared-enterprise
    provider: on_prem
    nodes_by_domain: { dc-eu-az1: 4, dc-eu-az2: 4 }
    cpu: { cores: 64, ram_gb: 256, numa_nodes: 2 }
    inter_node: { type: ethernet, nics: 1, nic_gbps: 25, rdma: false }
```

| Pool Field | Required | Notes |
| :--- | :---: | :--- |
| `id` | Yes | Unique pool identifier. |
| `zone` | If cluster | Hard-isolates workloads matching `workload.zone`. |
| `nodes` or `nodes_by_domain` | Yes | Specify one, never both. `failure_domains.domains` derives from `nodes_by_domain` keys when omitted. |
| `gpu` | Recommended | Omit `gpu:` entirely for CPU-only pools (`CPU_ONLY_FALLBACK`); requires `chip` when set (`vendor`, `vram_gb` resolve from catalog; `count` defaults to `1`; supports `mig: { mode, profiles }`). |
| `intra_node` (`type`, `domain_size`) | If `gpu.count > 1` | Explicit intra-node fabric & NVLink/PCIe domain size. |
| `inter_node` (`type`, `nics`, `nic_gbps`, `rdma`) | Multi-node | Explicit NIC rail count × Gbps avoids 8x fabric ambiguity. |
| `storage_gbps` | No | Defaults to `7.0` GB/s during cold-start calculation. |

---

## 3. `workload.yaml` — Traffic, SLOs & Compound Chains

Minimal local example ([`examples/local-workstation/workload.yaml`](../examples/local-workstation/workload.yaml)):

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

Production workload classes (see full cluster + DAG file in [`examples/sovereign-regulated/workload.yaml`](../examples/sovereign-regulated/workload.yaml)):

- **`interactive`**: `traffic: { rps: 6.0, peak: 1.5 }`
- **`agentic`**: `traffic: { session_arrival_rate_rps: 0.5, turns_per_session: 8, peak: 2.0 }`
- **`batch`**: `traffic: { total_requests_per_window: 80000, completion_window_hours: 4.0 }`
- **`chains[]`**: Acyclic multi-stage DAGs (`cpu_logic`, `model_embedding`, `model_reranker`, `model_llm`) evaluated for joint pool capacity and `end_to_end_slo_ms`.

| Key Invariant | Rule |
| :--- | :--- |
| Context length | `tokens.input_p95 + tokens.output_p95 <= tokens.max_context_len`; models with smaller native context are pruned. |
| Prefix routing | `caching.routing`: `prefix_aware` (default — emits `PREFIX_ROUTING_REQUIRED` when `replicas_active > 1`) or `round_robin` (attenuates `prefix_hit / replicas_active`, emits `ROUND_ROBIN_CACHE_DILUTION`). |
| Selection policy | `lowest_cost` picks the cheapest compliant plan; `per_model_compare` returns the best placement per model. |
| Resilience inheritance | `defaults.resilience` applies fleet-wide; per-profile `resilience:` overrides individual keys (`n_plus_1` default in cluster, `none` in local). |

---

## 4. `policy.yaml` & `waivers.yaml` — Governance Gates *(optional)*

Every rule in `policy.yaml` is explicit and auditable on the page ([`examples/sovereign-regulated/policy.yaml`](../examples/sovereign-regulated/policy.yaml)):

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
```

**Gate semantics:**
- Uniform `GateList` fields: `allow`, `waiver_required`, `deny` (`deny` wins over all).
- `inform verify --strict` fails **only** if the **selected** plan relies on an unwaived or expired exception (`selected_waiver_count > 0`); rejected alternatives appear in `candidate_audit` without breaking CI.
- Active waivers in [`waivers.yaml`](../examples/sovereign-regulated/waivers.yaml) scope to `(rule_id, workload_id, model_id)` with mandatory `expires_at` (RFC 3339) and `signature`.

---

## 5. `economics.yaml` — Hardware Costs & API Baselines *(optional)*

Matches fleet pools using hardware selectors (`pool_id`, `chip`, `vram_gb`, `form_factor`, `gpus_per_node`, `provider`) rather than rigid SKU strings ([`examples/sovereign-regulated/economics.yaml`](../examples/sovereign-regulated/economics.yaml)):

```yaml
name: sovereign-tco-2026
currency: USD

hardware_costs:
  - { chip: H200, vram_gb: 141, form_factor: SXM, gpus_per_node: 8, provider: on_prem, pricing_model: on_prem_capex, capex: { node_purchase_cost: 340000.0, node_tdp_kw: 10.2 } }
  - { chip: H200, vram_gb: 141, form_factor: SXM, provider: sovereign_byoc, pricing_model: hourly_lease, lease: { gpu_hourly_rate: 3.15, commitment_discount_pct: 15.0 } }
  - { pool_id: pool-cpu-orchestration, provider: on_prem, pricing_model: on_prem_capex, capex: { node_purchase_cost: 12000.0, node_tdp_kw: 0.5 } }

baselines:
  - { id: sovereign-managed-api-70b, input_per_1m_tokens: 0.70, output_per_1m_tokens: 2.10, cached_input_per_1m_tokens: 0.18 }

utilization_scenarios: [0.15, 0.30, 0.50, 0.75]
```

Use `lease.node_hourly_rate` instead of `gpu_hourly_rate` when pricing CPU-only leased pools. Ambiguous `hardware_costs` ties fail validation; every active pool must resolve to a cost rule when `economics.yaml` is supplied.
