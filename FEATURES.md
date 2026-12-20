# Features

`inform` is **Terraform for inference capacity** and **Docker for runnable inference plans**.

You declare fleet, workload, and (optionally) policy/economics. `inform` produces a deterministic plan, then emits commands and manifests you can actually run — from one laptop GPU to an air-gapped multi-zone cluster.

```text
declare  →  plan  →  lock  →  emit / run
fleet.yaml          plan.lock.json     mlx / llama-server / ollama
workload.yaml       (RFC 8785 digest)  vLLM / SGLang Helm / ADR
policy.yaml (opt)                      Day-0 eval pack
```

Related: [docs/architecture.md](docs/architecture.md) · [docs/provisioning-edge-cases.md](docs/provisioning-edge-cases.md) · [docs/adrs/](docs/adrs/README.md)

---

## Positioning (what this is / is not)

| Analogy | What maps |
| :--- | :--- |
| **Terraform** | Declarative inputs, deterministic `plan`, reviewable lock/digest, CI `verify --strict`, no silent drift |
| **Docker** | Plan → portable runnable artifact (local CLI flags or cluster manifests); one engine from laptop to datacenter |

| This is | This is not |
| :--- | :--- |
| Capacity, topology, and governance **planner** | An inference engine or request router |
| Emitter of **run configs** for mlx / llamacpp / ollama / vLLM / SGLang | A weight registry or model hub |
| Air-gapped by default | A live autoscaler (it sizes bounds; it does not mutate replicas) |

---

## Feature matrix by track

| Feature | Local (`inform local`) | Cluster (`inform plan`) | Regulated (`verify --strict`) |
| :--- | :---: | :---: | :---: |
| Zero-config hardware probe | ✓ | opt-in | redacted probe |
| Architecture-exact memory / KV | ✓ | ✓ | ✓ |
| Hybrid GPU+CPU offload (`α_gpu`) | ✓ | — | — |
| CPU-only fallback (`-ngl 0`) | ✓ | ✓ | opt-in |
| Named cliff warnings | ✓ | ✓ | ✓ |
| Emit runnable local commands | ✓ | — | — |
| Concurrent SLO / HA sizing | — | ✓ | ✓ |
| Joint multi-workload packing + backtracking | — | ✓ | ✓ |
| Compound DAG / RAG chains | — | ✓ | ✓ |
| Prefix-routing & P/D guardrails | — | ✓ | ✓ |
| GateList + `below_fp8` eval + waivers | — | optional | required |
| OPA / Rego (v0.2+) | — | optional | required |
| TCO / API break-even | — | optional | typical |
| RFC 8785 `plan.lock.json` | optional | ✓ | ✓ |
| Helm + AIBrix + DAG + Flat Day-0 emit | — | ✓ | ✓ |
| Zero-egress core | ✓ | ✓ | ✓ |

---

## 1. Local workstation (Docker-like run path)

**Goal:** replace ad-hoc guesswork and coarse heuristics with architecture-exact memory, named cliffs, and runnable output — without enterprise YAML.

| Feature | Description | Status |
| :--- | :--- | :--- |
| `inform local` | Probe host → rank models → print table + copy-paste commands | **Shipped (v0.1 core)** |
| Unified-memory ceiling | Apple Silicon usable pool after OS/Metal reserve; swap-thrash guard | **Shipped** |
| Hybrid offload | Exact GPU resident fraction `α_gpu`, `CPU_OFFLOAD_CLIFF`, `-ngl`-style emission | **Shipped** |
| Quant quality floor | Prefer honest Q4/Q6/MLX fits; reject silent Q2 degradation by default | **Shipped** |
| Architecture-exact KV | MHA/GQA, DeepSeek MLA, hybrid SWA/SSM, MoE active vs total params | **Shipped** |
| Local emitters | `mlx_lm`, `llama-server`, `ollama` commands from the plan | **Shipped** |
| Uncertainty labels | Per-row `calibration_status` + band + decode intervals; pruned cliffs listed | **Shipped (v0.1)** |
| Zero-YAML golden path | Probe → table → copy-paste Run command; YAML only for power users / CI | **Shipped (v0.1)** |
| Pruned cliff audit | `UNIFIED_SWAP_CLIFF` / `MEMORY_INFEASIBLE` / `CONTEXT_TOO_SHORT` in candidate audit | **Shipped (v0.1)** |
| Local web UI | `inform ui` — loopback GUI (probe, size, cliffs, copy-paste run) | **Shipped (v0.1)** |
| Interactive TUI | Terminal model browser | **Planned (v0.2)** |
| `inform run` | Optional exec of emitted local command after plan | **Planned (v0.2)** |

---

## 2. Cluster capacity & topology (Terraform-like plan path)

**Goal:** one declarative project → feasible placement under SLOs, interconnect cliffs, and fleet headroom.

| Feature | Description | Status |
| :--- | :--- | :--- |
| `fleet.yaml` / `workload.yaml` | Node pools, domains, traffic classes (interactive / agentic / batch) | **Shipped** |
| Roofline + collectives | Prefill/decode, TP/EP/PP comm, Kingman queueing for TTFT/ITL | **Shipped** |
| Topology cliffs | `TOPOLOGY_CLIFF` when TP crosses NVLink/PCIe domain | **Shipped** |
| Prefill/Decode modes | Colocated vs disaggregated P/D RDMA crossover (`PD_CROSSOVER`) | **Shipped** |
| HA / failure domains | `none` / `n_plus_1` / `active_active_2n`, drain-aware replica counts | **Shipped** |
| MIG slice packing | `gpu.mig.profiles` (`3g.71gb` etc.) & `nvidia.com/mig-*` resource limits | **Shipped** |
| Joint bin-packing | Stage B pool capacity, `zone_shared`, bounded multi-pool backtracking & exact deficit | **Shipped** |
| Exact MILP packing (`>12` workloads) | Full MILP solver for massive multi-pool fleets | **Planned (v0.3+)** |
| Compound DAGs | Policy/RAM-gated solver for CPU → embed → rerank → LLM chains (`fits_slo` enforced in `--strict`) | **Shipped** |
| `inform sweep` | Concurrency / fleet sensitivity curves | **Planned (v0.2)** |
| Cluster emitters | vLLM/SGLang Helm values (w/ SHM, probes, airgap, PDB), AIBrix `PodAutoscaler`/`StormService`, DAG stage configs, flat Day-0, ADR | **Shipped** |

---

## 3. Governance, economics & audit

**Goal:** plans that InfoSec and FinOps can sign — same artifact engineers apply.

| Feature | Description | Status |
| :--- | :--- | :--- |
| Zero-egress default | Core `local` / `plan` / `verify` / `calibrate` make no network calls | **Shipped** |
| GateList policy | Uniform allow / waiver_required / deny for license, quant, engine, provenance | **Shipped (v0.1)** |
| Signed expiring waivers | Scoped `(rule, workload, model)` exceptions | **Shipped** |
| OPA v1 / Rego | In-process custom deny rules | **Planned (v0.2)** — not blocking v0.1 |
| `selected` vs `candidate_audit` | Rejected alternatives never fail a clean CI plan | **Shipped** |
| Request-bounded TCO | CapEx/lease, utilization scenarios, API break-even | **Shipped** |
| RFC 8785 lockfile | Bit-identical digests across OS/runs (excludes wall clock) | **Shipped** |
| Redacted K8s/Slurm probe | Topology without hostnames/IPs/labels | **Planned (v0.2)** |
| cosign attestation | Signed lockfiles for air-gapped CI | **Planned (v0.3)** |

---

## 4. Catalog, calibration & benchmarks

| Feature | Description | Status |
| :--- | :--- | :--- |
| Offline catalog | Hardware + model architecture cards, no HF at plan time | **Shipped** |
| `catalog import-hf` & `--catalog-models` | Offline `config.json` (incl. MoE/shared experts/tied embeddings) → model overlay | **Shipped** |
| Catalog freshness SLOs | Separate versioned catalog repo; stale-card CI | **Planned (v0.2)** |
| `inform calibrate` + auto-load | Bounded NNLS `FitByProfile` (`chip\|engine\|arch`) with `--save` to `~/.config/inform/calib.json`; auto-loaded by `local`/`run`/`ui`/`tui` (opt out via `--no-calibration` or UI **Clear**); `plan`/`verify` stay explicit | **Shipped** |
| Closed-loop runners | Automated execution wrappers for `vllm bench` / `guidellm` / `genai-perf` | **Planned (v0.3)** |
| Track 1 empirical evals | OOM FNR, peak mem & decode MAPE; `evals/adapters` for inform + llmfit | **Adapters shipped; hardware gates nightly** |
| ICAP multi-tool scorecard | `scorer.py` with repeated `--submission` → markdown table | **Shipped** |
| ICAP IR | Vendor-neutral problem/submission schemas + scorer | **Scaffold + compare shipped** |

---

## 5. Platform & extensibility

| Feature | Description | Status |
| :--- | :--- | :--- |
| Static Go binary | `CGO_ENABLED=0`, zero runtime deps | **Shipped (~6.6 MB v0.1, incl. embedded UI)** |
| Embeddable Go SDK | Import solver/policy/emit in operators | **Planned (v0.3)** |
| WASM / JSON-stdio hooks | Sandboxed custom exporters & TCO models | **Planned (v0.3+)** |
| Thin Python client | Zero-logic wrapper for notebooks | **Later** |

---

## Explicit non-features (by design)

- Serving tokens or routing requests
- Storing or distributing model weights
- Mutating live replica counts (HPA/KEDA consume plans; inform does not)
- Replacing Day-0 load/accuracy acceptance tests (inform *emits* the pack)

---

## Design fixes baked into this list

These address known gaps vs. heuristic local tools and vs. earlier “spec-first” sprawl:

1. **Local golden path first** — discovery UX and runnable emit before enterprise cosmos.
2. **Named cliffs over composite scores** — no silent Q2 / swap / PCIe lies.
3. **Uncertainty is visible** — uncalibrated estimates always labeled.
4. **GateList before OPA** — compliance story without a 10 MB Rego tax in v0.1.
5. **Narrow emitters** — mlx / llamacpp / ollama + one cluster path first; Truss/TRT/WASM later.
6. **Catalog as a product** — freshness and import-hf are release concerns, not footnotes.
7. **Same engine, progressive inputs** — Terraform-like depth only when you add manifests.
