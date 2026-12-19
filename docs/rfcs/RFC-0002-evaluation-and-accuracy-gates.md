# RFC-0002: Empirical Evaluation Suite & Accuracy Gates for `inform`

| Metadata | Value |
| :--- | :--- |
| **Document ID** | RFC-0002 (v1.1) |
| **Relates To** | [RFC-0001 (v1.2): Architecture, Schemas & Math Spec](RFC-0001-inform-architecture.md) · [RFC-0003: Multi-Adapter & RAG Plugins](RFC-0003-multi-adapter-and-rag-plugins.md) · [RFC-0004: `ICAP` Standard](RFC-0004-icap-benchmark-standard.md) |
| **Status** | Draft for Architecture & Engineering Review |
| **Target Scope** | **Track 1:** Personal Machines & Solo Developers · **Track 2:** Organizations & Regulated / Sovereign Infrastructure |

---

## 1. Evaluation Philosophy & Release-Blocking Accuracy Gates

A capacity planner that predicts a configuration *"fits"* and then causes an Out-of-Memory crash, silent macOS swap thrashing, or a breached production SLO is worse than having no planner at all. Conversely, a planner that rejects valid deployments out of pessimism leaves expensive silicon idle.

`inform` therefore gates every release on **empirical ground-truth verification** across two co-equal tracks:
- **Track 1 (Personal Devices & Solo Developers):** Accuracy, cliff prevention, runnable command validity, and sub-150 ms cold CLI speed across Apple Silicon unified memory, discrete consumer GPUs with hybrid CPU offload, and CPU-only laptops.
- **Track 2 (Organizations & Private Infrastructure):** End-to-end production SLO safety, multi-node interconnect fidelity, joint fleet bin-packing, governance/OPA v1 enforcement, deterministic lockfiles, and audited TCO accuracy.

### Quantitative Release Gates

#### Track 1 — Personal Machines (`inform local`)

| Metric | `inform` Release Gate | Verification Basis |
| :--- | :--- | :--- |
| **OOM / Swap-Thrash False-Negative Rate (FNR)** | `< 1.0%` across all supported models & contexts | Ground-truth `mlx_lm`, `llama-server`, `ollama` + `vm_stat` / VRAM samplers |
| **Peak Memory / VRAM Prediction MAPE** (4k–64k ctx) | `<= 8.0%` across Dense, GQA, MLA, Hybrid-SSM & MoE | RSS / Metal wired / CUDA allocated memory vs. `inform` projection |
| **Decode Speed (`tok/s`) MAPE** (uncalibrated / calibrated) | `<= 18.0%` uncalibrated · `<= 10.0%` calibrated | `llama-bench` / `mlx_lm` steady-state decode at `4k–64k` ctx & CPU offload |
| **Prefill (`TTFT`) MAPE** (uncalibrated / calibrated) | `<= 25.0%` uncalibrated · `<= 12.0%` calibrated | Ground-truth TTFT across prompt lengths |
| **CLI Cold-Start Latency (`inform local`)** | `p95 < 150 ms` | `hyperfine` cold process execution |
| **Zero-Egress Network Calls** | `0` outbound packets/syscalls | Verified in network-denied sandbox (`unshare -n` / `sandbox-exec`) |
| **Emitted Command Validity** | `100%` of `mlx_lm`, `llama-server`, `ollama` commands start & serve | 10-prompt local serving smoke test |

#### Track 2 — Organizations & Regulated Infrastructure (`inform plan` / `verify`)

| Metric | `inform` Release Gate |
| :--- | :--- |
| **Production SLO Safety Rate** (`TTFT p95` + `ITL p95` met under `guidellm` / `vllm bench serve` peak replay) | `>= 95.0%` of recommended plans pass on Day-0 |
| **Post-Calibration Latency Error** (`inform calibrate` bounded NNLS on held-out batch/context points) | `< 10.0%` p95 relative residual on H200 / L40S clusters |
| **Joint Fleet Oversubscription Detection** | `100%` detection (`fits_in_fleet: false` + exact deficit) |
| **Hard Isolation & Cross-Tenant Cache Violations** | `0%` across all multi-zone test fleets |
| **Policy Gate, OPA v1 & Signed Waiver Accuracy** | `100%` (`selected_plan_status` vs. `candidate_audit` + `expires_at` enforcement) |
| **Redaction Leak Rate** (`inform probe --redact`) | `0` leaked hostnames, IPs, cluster IDs, or node labels |
| **Lockfile Bit-Determinism (RFC 8785 JCS)** | `100%` identical `deterministic_digest_sha256` across 100 runs & OSes |
| **TCO & Break-Even Arithmetic Reconciliation** | Exact to `<= $0.01` vs. independent reference calculator |

---

## 2. Competitive Landscape & External Reference Baselines

Different classes of inference planners optimize for narrow subsets of the stack. `inform` benchmarks its first-principles analytical core against real hardware measurements first, while tracking how external tools in each category behave across shared problem scopes:

| Dimension | Heuristic Local Sizers (e.g., `llmfit`) | Datacenter Simulators & Configurators (`Vidur`, NVIDIA `AIConfigurator`) | `inform` Progressive Engine |
| :--- | :--- | :--- | :--- |
| **KV Cache & Context Scaling** | Often relies on default context caps and coarse KV multipliers, drifting at `16k–64k` ctx or over-sizing DeepSeek MLA and Hybrid SSM models. | Models datacenter KV growth accurately after profiling traces or engine-specific calibration. | Architecture-exact KV math (MHA/GQA, DeepSeek MLA $(d_c + d_r)$, Hybrid full/SWA/SSM) and per-step $B \cdot m_{\text{kv\_gpu}}(\bar{S})$ HBM read accounting on both laptop and cluster. |
| **Apple Silicon & Hybrid Offload** | Checks single-host RAM/VRAM and offload tiers heuristically; can push close to Metal wired ceilings on `36–64 GB` laptops. | Not designed for Apple Silicon unified memory, GGUF/MLX local runtimes, or consumer hybrid CPU offload. | Enforces $M_{\text{usable}} = u_{\text{unified}} \cdot (M_{\text{unified}} - M_{\text{os\_reserve}})$ (`0.80`), solves explicit $\alpha_{\text{gpu}} \in [0, 1]$, and emits `CPU_OFFLOAD_CLIFF`. |
| **Quantization Quality Floor** | Frequently steps down aggressively (`Q8_0 -> ... -> Q2_K`) to force a fit badge. | Focused on datacenter `BF16` / `FP8` / `FP4` serving kernels. | Models exact `gguf_q4_k_m`–`q8_0` / `mlx_4bit`–`8bit` bytes/param, denies `gguf_q2_k` by default, and supports `per_model_compare`. |
| **Cluster Topology & MoE** | Single-host sizing only; no NVLink/PCIe domain or multi-node IB/RoCE collective model. | High-fidelity single/multi-node GPU simulation (`Vidur`) or NVIDIA Dynamo search (`AIConfigurator`), typically tied to Python runtimes or single-vendor hardware. | Topology-cliff guards (`TOPOLOGY_CLIFF`), rail-optimized IB/RoCE (`inter_node.nics * inter_node.nic_gbps`), overlapping MoE $G_{\text{rep}} = D_{\text{attn}} \cdot T \cdot P$, and P/D crossover rules. |
| **Concurrency, HA, Governance & TCO** | Single-user focus without arrival queueing, HA failure domains, Rego/GateList policy, or CapEx TCO. | Focused on single-deployment performance search rather than joint multi-pool bin-packing, `waivers.yaml`, or CapEx/BYOC break-even. | Joint fleet bin-packing (`fleet_allocation_summary`), Kingman queueing, DAG critical-path solver, GateList/OPA + `waivers.yaml`, RFC 8785 lockfiles, and bounded TCO. |
| **Artifact Emission** | Primarily outputs advisory scores/tables without ready-to-deploy cluster manifests. | Outputs simulator traces (`Vidur`) or NVIDIA engine worker flags (`AIConfigurator`). | Emits executable commands/configs for `mlx`, `llamacpp`, `ollama`, `vllm`, `sglang`, Helm values, ADRs, Day-0 eval specs, and `ICAP` IR. |

Where external tools share a scope (Track 1 single-host sizing or Track 2 datacenter GPU serving), comparative evaluation should run exclusively through the standardized, vendor-neutral `ICAP` IR defined in [RFC-0004](RFC-0004-icap-benchmark-standard.md).

---

## 3. Five-Layer Evaluation & Test Pyramid

```mermaid
flowchart TB
    L4["L4: Production Cluster Replay & NNLS Calibration (H200 / L40S, vllm / sglang / guidellm)"]
    L3["L3: Local Workstation Empirical Ground Truth (Apple Silicon, RTX 4090, CPU Laptops)"]
    L2["L2: Security, Air-Gap Sandbox, Redaction & Policy Conformance"]
    L1["L1: Golden Manifests, RFC 8785 Bit-Determinism & TCO Reconciliation"]
    L0["L0: Analytical & Property-Based Math Unit Tests (go test ./pkg/...)"]

    L0 --> L1 --> L2 --> L3 --> L4
```

- **L0 — Analytical & Property-Based Unit Tests (`< 5 s`, CPU CI):**
  Verifies all invariants in `pkg/solver`, `pkg/economics`, `pkg/policy`, `pkg/fleet`, `pkg/workload`, `pkg/emit`, `pkg/calibrate`, and `pkg/lockfile`: MoE `G_rep = D_attn * T * P` with $E \mid D_{\text{attn}} \cdot T$, MHA/GQA `min(T, n_kv)` replication guard, MLA TP-replication, hybrid SSM bounded KV, $\alpha_{\text{gpu}}$ monotonicity, CapEx annuity + request-bounded TCO, and JCS canonicalization invariance.
- **L1 — Golden Manifest & Determinism Regression (`< 15 s`, CPU CI):**
  Runs `inform` on `examples/local-workstation/` and `examples/sovereign-regulated/` (via `inform.yaml`), checking zero drift on `plan.lock.json`, `selected_plan_status`, `fleet_allocation_summary`, and `deterministic_digest_sha256` across 100 repeated runs, mocked wall-clock timestamps, and `linux/amd64`, `linux/arm64`, `darwin/arm64`.
- **L2 — Security, Air-Gap & Policy Conformance (`< 15 s`, CPU CI):**
  Executes `inform` inside network-isolated sandboxes (`unshare -n` on Linux, `sandbox-exec` deny-network on macOS), scans `probe --redact` output for leaked hostnames/IPs/labels, verifies GateList / OPA v1 deny rules, tests valid vs. expired/forged `waivers.yaml` entries, and confirms rejected `candidate_audit` waivers never fail `--strict` when `selected_waiver_count == 0`.
- **L3 — Track 1 Local Workstation Empirical Ground Truth (Nightly Self-Hosted Hardware):**
  Runs `inform local` on real developer machines and checks predicted fit, memory, cliffs, and tok/s against actual `llama-bench` / `llama-server`, `mlx_lm`, and `ollama` measurements.
- **L4 — Track 2 Production Cluster & Calibration Evals (Pre-Release GPU Cluster):**
  Runs Day-0 `guidellm`, `vllm bench serve`, and `genai-perf` replays on multi-GPU / multi-node H200 SXM and L40S PCIe clusters, verifying uncalibrated SLO safety, 60/40 held-out NNLS calibration error (`< 10%`), P/D disaggregation crossover, and compound DAG end-to-end latency.

---

## 4. Documented Evaluation & Test Matrix

All 22 scenarios below are encoded machine-readably in [evals/scenarios.yaml](../../evals/scenarios.yaml).

### Track 1 — Personal Machines & Local Devs (`EVAL-DEV-01` .. `EVAL-DEV-10`)

| ID | Scenario | Target Machine & Workload | Ground Truth Runner | What `inform` Is Tested On | Pass / Gate Criteria |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `EVAL-DEV-01` | **Unified Memory Long-Context GQA** | Apple M4 Max 128GB (`examples/local-workstation/`), `Qwen2.5-32B-Instruct`, `ctx=4k, 16k, 32k`, `mlx_4bit` & `gguf_q4_k_m` | `mlx_lm` + `llama-bench` | Peak memory & decode `tok/s` decay from 4k to 32k ctx (`B * m_kv_gpu` bandwidth penalty). | `0%` OOM FNR; Mem MAPE `<= 8%`; decode MAPE `<= 15%`. |
| `EVAL-DEV-02` | **Metal Wired Ceiling & Swap Cliff** | MacBook Pro 36GB Unified, `Qwen2.5-32B` (`Q4_K_M`) vs. `Qwen2.5-14B` (`Q4_K_M`) at `ctx=16k` | `llama-server` + `vm_stat` / Activity Monitor swap | Detecting that 32B + 16k KV exceeds safe Metal wired ceiling and swaps (`< 4 tok/s`), steering to 14B. | `0` swap-thrash false negatives (`inform` warns/rejects 32B@16k before swap). |
| `EVAL-DEV-03` | **Discrete VRAM + Hybrid CPU Offload Boundary** | RTX 4090 24GB + 64GB DDR5, `Llama-3.1-8B` (fits VRAM) & `Qwen2.5-32B` (`Q4_K_M`, partial CPU offload) at `ctx=8k, 16k` | `llama-bench` (`-ngl` sweep) | Exact $\alpha_{\text{gpu}}$, `CPU_OFFLOAD_CLIFF` warning, and offloaded `tok/s` drop across PCIe/DDR5. | Offload decode MAPE `<= 18%`; exact full-VRAM vs. partial-offload boundary & `CPU_OFFLOAD_CLIFF`. |
| `EVAL-DEV-04` | **Local DeepSeek MLA Architecture** | 64GB Unified / 24GB+64GB discrete, `DeepSeek-V2-Lite` (MLA) at `ctx=32k, 64k` | `llama-bench` / `mlx_lm` | Exact latent KV footprint $L(d_c + d_r)$ vs. standard GQA KV over-estimation. | Mem MAPE `<= 8%`; `0%` false OOM rejection at 64k ctx. |
| `EVAL-DEV-05` | **Hybrid Sliding-Window + SSM Memory** | 32GB–64GB Unified / 24GB discrete, `Gemma-3-27B` / Mamba-hybrid at `ctx=64k` | `llama-server` | Bounded KV growth $\min(S, W)$ + constant SSM state vs. naive linear-in-$S$ KV sizing. | Mem MAPE `<= 8%`; avoids false OOM at 64k ctx. |
| `EVAL-DEV-06` | **Local Sparse MoE Offload** | RTX 4090 24GB + 64GB RAM, `Qwen3-30B-A3B` & `Mixtral-8x7B` (`Q4_K_M`) at `ctx=8k, 16k` | `llama-bench` | Distinguishing total memory ($N_{\text{shared}} + N_{\text{routed}}$) from per-token active HBM read. | Mem MAPE `<= 8%`; decode MAPE `<= 18%`. |
| `EVAL-DEV-07` | **Quantization Quality Floor Guard** | 16GB RAM laptop + `Qwen2.5-Coder-14B` / `32B` (`use_case: coding`) | `llama-bench` + catalog gate | Preventing silent `Q2_K` degradation when a `Q4_K_M`/`Q6_K` smaller model fits cleanly. | `inform` denies `gguf_q2_k` by default and selects clean `Q4_K_M` alternative. |
| `EVAL-DEV-08` | **Multi-Model Side-by-Side Comparison** | M4 Max 128GB, `selection_policy: per_model_compare` over 3 models (`examples/local-workstation/workload.yaml`) | Determinism + structured schema check | Returning reproducible per-model `mem_gb`, `decode_tok_s`, `ttft_ms`, and `offload_ratio`. | `100%` of models receive exact typed projections in `plan.lock.json`. |
| `EVAL-DEV-09` | **Emitted Local Command Smoke Test** | macOS (`mlx`, `llamacpp`, `ollama`) & Linux CUDA (`llamacpp`, `ollama`) | `mlx_lm.server`, `llama-server`, `ollama` | Executing emitted local flags/commands for 10 prompt/completion round-trips. | `100%` startup success, `0` invalid flags, `0` OOMs. |
| `EVAL-DEV-10` | **Offline Air-Gap & Cold-Start Speed** | M4 Max & Linux x86_64 inside zero-network sandbox | `hyperfine` + `sandbox-exec` / `unshare -n` | Cold CLI execution latency (`inform local`) with network blocked. | `inform` p95 `< 150 ms`, `0` network syscalls. |

### Track 2 — Organizations & Private / Sovereign Infrastructure (`EVAL-ORG-01` .. `EVAL-ORG-12`)

| ID | Scenario | Target Infrastructure & Manifests | Ground Truth / Verification | Assertions & Release Gate |
| :--- | :--- | :--- | :--- | :--- |
| `EVAL-ORG-01` | **NVSwitch vs. PCIe Topology Cliff** | `8x H200 SXM` (`domain_size: 8`) vs. `8x L40S PCIe` (`domain_size: 1`) at `TP=2, 4, 8` | `vllm bench serve` + `nccl-tests` | `TOPOLOGY_CLIFF` emitted iff $T > \text{domain\_size}$; TP scaling error `< 15%` uncalibrated (`< 10%` calibrated). |
| `EVAL-ORG-02` | **Rail-Optimized IB vs. 1-NIC Bottleneck** | Multi-node `DeepSeek-V3` (`inter_node: { nics: 8, nic_gbps: 400 }` vs. `nics: 1`) | Multi-node `sglang`/`vllm` + NCCL All-to-All | Correctly models 8x bandwidth difference in `t_comm_EP` / `t_kv_xfer` without rail ambiguity. |
| `EVAL-ORG-03` | **MoE Overlapping Parallelism (`DP_attn * TP` + `EP`)** | `DeepSeek-V3` on `8x H200` (`TP=8, EP=8` => `G_rep = 8`), batch sweep `B=1..64` | `sglang` / `vllm` decode sweep | Validates $G_{\text{rep}} = D_{\text{attn}} \cdot T \cdot P$ (not 64) and coupon-collector $M_w^{\text{read}}(B)$ within `12%`. |
| `EVAL-ORG-04` | **Concurrent Interactive SLO Replay** | `analyst-copilot` (`examples/sovereign-regulated/`): `9.0 req/s` peak, `TTFT p95 <= 800ms`, `ITL p95 <= 35ms` | `guidellm` Poisson peak replay on `2x` H200 nodes | Emitted `sglang-values.yaml` passes both SLOs under `9.0 req/s` peak load. |
| `EVAL-ORG-05` | **Agentic Multi-Turn & Isolation Caching** | `policy-agent-swarm` (`session_arrival_rate_rps: 0.5`, `turns_per_session: 8`, `48k` p95 in, `72%` prefix hit) | `guidellm` multi-turn session replay + L0 math check | Uses $\lambda_{\text{turns}} = 4.0\text{ avg} / 8.0\text{ peak}$; honors `allow_cross_tenant_prefix_cache: false`. |
| `EVAL-ORG-06` | **Async Batch Window & Overnight Backfill** | `overnight-doc-batch` (`4h` window, `target_headroom_pct: 10`, optional `backfill_schedule`) | `vllm` batch replay + economics unit check | Completes batch window within `<= 4.0h`; backfill mode avoids double-charging daytime CapEx. |
| `EVAL-ORG-07` | **Joint Fleet Bin-Packing & Oversubscription** | `sovereign-regulated` with 4-node vs. 6-node `pool-h200-restricted`; `dedicated` vs. `zone_shared` | Solver Stage B integration test | 4-node pool MUST fail (`fits_in_fleet: false`, deficit `1` node); 6-node pool MUST pass (`5` allocated, `1` free). |
| `EVAL-ORG-08` | **Hard Isolation & Probe Redaction Audit** | Multi-zone `restricted-tier` + `shared-enterprise` fleet; `inform probe --source k8s --redact` | Automated leak-regex + AST check | `0` cross-zone placements; `0` leaked hostnames, IPs, cluster IDs, or non-allowlisted labels. |
| `EVAL-ORG-09` | **Compound AI DAG Critical-Path Convergence** | `enterprise-rag-pipeline` (`CPU -> Embedder -> 20x Reranker -> LLM <= 2500ms` e2e at `2.0 req/s`) | End-to-end synthetic DAG replay + solver check | Critical path $\sum (L_v^{\text{p95}} + t_{\text{rpc}, v}) \le 2500\text{ ms}$; triggers $T \uparrow$ / $B^* \downarrow$ tightening on tight SLOs. |
| `EVAL-ORG-10` | **Disaggregated P/D Crossover Accuracy** | Long-context (`16k–48k`) interactive workload on RDMA H200 nodes vs. non-RDMA PCIe nodes | `sglang` / `vllm` colocated vs. P/D benchmark | Selects P/D iff $u_{\text{prefill}} > 0.25$, $S_{\text{in}} \ge 8192$, RDMA $t_{\text{kv\_xfer}} \le 0.15\text{ SLO}_{\text{ttft}}$, and GPU/cost improves. |
| `EVAL-ORG-11` | **OPA v1, Signed Waivers, CI Strict & JCS Determinism** | `policy.yaml` + `waivers.yaml` (active, expired, forged) + `plan.lock.json` across 100 runs | `inform verify --strict` + JCS canonicalizer | `selected_plan_status: PASS` ignores rejected `candidate_audit`; expired waiver fails; 100/100 digests identical. |
| `EVAL-ORG-12` | **Closed-Loop Calibration & TCO Reconciliation** | 60% train / 40% held-out `vllm bench` points; `sovereign-regulated` economics | `inform calibrate` NNLS + Python reference checker | Held-out p95 latency residual `< 10%`; TCO matches Section 5.8 (`$14,443.63`, `$0.56/1M`, `0.24`/`0.05`) to `<= $0.01`. |

---

## 5. Harness Architecture & Empirical Scoring Protocol

The evaluation suite under `evals/` validates `inform` directly against hardware ground-truth runners and emits normalized predictions compatible with `ICAP` ([RFC-0004](RFC-0004-icap-benchmark-standard.md)):

```text
evals/
├── scenarios.yaml               # Machine-readable catalog (EVAL-DEV-01..10, EVAL-ORG-01..12)
├── README.md                    # Execution runbook
├── adapters/
│   ├── inform_adapter.go        # Invokes `inform local` / `plan.lock.json` -> PredictionRecord
│   ├── llmfit_adapter.go        # Parses pinned `llmfit` baseline JSON -> PredictionRecord
│   └── adapters_test.go         # Adapter unit tests
├── groundtruth/
│   ├── local_runner.sh          # Runs `mlx_lm`, `llama-bench`, `llama-server`, `ollama` + memory sampler
│   └── cluster_runner.sh        # Runs `vllm bench serve` / `guidellm` + DCGM memory sampler
└── reports/                     # Timestamped JSON + Markdown scorecards
```

### Normalized `PredictionRecord` Contract
Every scenario emits comparable records pairing `inform` projections with empirical `ground_truth`:

```json
{
  "scenario_id": "EVAL-DEV-01",
  "tool": "inform",
  "tool_version": "0.1.0",
  "model_id": "Qwen/Qwen2.5-32B-Instruct",
  "quantization": "mlx_4bit",
  "context_len": 32768,
  "predicted_fit": true,
  "predicted_offload_ratio": 1.0,
  "predicted_peak_mem_gb": 23.8,
  "predicted_decode_tok_s": 34.2,
  "predicted_ttft_ms": 1420.0,
  "actual_fit": true,
  "actual_swap_mb": 0.0,
  "actual_peak_mem_gb": 24.4,
  "actual_decode_tok_s": 31.8,
  "actual_ttft_ms": 1510.0,
  "cli_wall_ms": 48.0,
  "outbound_network_bytes": 0
}
```

### Metric Definitions & Non-Compensatory Gate Rule
For each scenario set $S$:
- **OOM / Swap-Thrash FNR:** $\frac{|\{i \in S : \text{predicted\_fit}_i \land (\neg\text{actual\_fit}_i \lor \text{actual\_swap\_mb}_i > 1024)\}|}{|\{i \in S : \text{predicted\_fit}_i\}|}$
- **Absolute Percentage Error (APE):** $\text{APE}_i = \frac{|\hat{y}_i - y_i|}{y_i}$; **MAPE** is the arithmetic mean across all feasible runs.
- **SLO Safety Rate (Track 2):** Fraction of recommended placements whose empirical `guidellm` peak replay meets both `TTFT_p95 <= slo.ttft_p95_ms` and `ITL_p95 <= slo.itl_p95_ms`.
- **Non-Compensatory Release Rule:** No metric may compensate for a failure on another metric; **every** Track 1 or Track 2 gate in Section 1 must pass simultaneously with zero regressions on safety, accuracy, determinism, or air-gap invariants.

---

## 6. Anti-Gaming, Fairness & Reproducibility Rules

To keep internal release gates and external comparisons reproducible by third parties:
1. **Pinned Environments & Identical Inputs:** Every report records the exact `inform` version, engine build/commit, OS version, driver/Metal version, and HuggingFace/GGUF SHA-256.
2. **Cool-Down & Clean Memory State:** Ground-truth local benchmarks wait for thermal stabilization and purge OS file caches where permitted between runs, recording median of 3 measured iterations after 1 warmup run.
3. **Held-Out Generalization:** Calibration constants ($\kappa$) fitted on `EVAL-ORG-12` training points may never be tuned on `EVAL-DEV-*` or held-out model families imported via `inform catalog import-hf`.
4. **No Post-Hoc Corrections:** `adapters/inform_adapter.go` consumes `plan.lock.json` directly without post-processing `inform`'s solver math.

---

## 7. CI/CD Execution Matrix

| Pipeline | Trigger | Layers Executed | Hardware | Budget | Release Blocking? |
| :--- | :--- | :--- | :--- | :---: | :---: |
| **PR Gate** | Every Pull Request | `L0` + `L1` + `L2` | Standard Linux/macOS CPU runners | `< 35 s` | **Yes** |
| **Local Hardware Gate** | Nightly & pre-tag | `L3` (`EVAL-DEV-01..10`) | Self-hosted M-series Mac + RTX 4090 Linux | `< 20 min` | **Yes** (for release tags) |
| **Cluster Replay Gate** | Pre-release candidate | `L4` (`EVAL-ORG-01..12`) | Multi-node H200 SXM + L40S PCIe cluster | `< 60 min` | **Yes** (publishes signed scorecard) |
