# RFC-0004: `ICAP` — An Open Industry Standard Benchmark for AI Inference Capacity & Placement Planners

| Metadata | Value |
| :--- | :--- |
| **Document ID** | RFC-0004 (v1.0) |
| **Benchmark Name** | `ICAP` *(Inference Capacity & Placement)* |
| **Relates To** | [RFC-0001 (v1.2): Architecture, Schemas & Math Spec](RFC-0001-inform-architecture.md) · [RFC-0002 (v1.1): Empirical Evaluation Suite & Accuracy Gates](RFC-0002-evaluation-and-accuracy-gates.md) · [RFC-0003: Multi-Adapter & RAG Plugins](RFC-0003-multi-adapter-and-rag-plugins.md) |
| **Status** | Draft for Standards & Research Review |
| **Target Ecosystem** | Local Sizings (`llmfit`, `inform local`), Datacenter Simulators/Searchers (`Vidur`, NVIDIA `AIConfigurator`, `llm-d` planners, `inform`), Hyperscaler/TPU Planners (Google JetStream / vLLM-TPU), and Frontier LLM Planning Agents |

---

## 1. Why the Industry Needs `ICAP`

AI infrastructure has two mature benchmarking pillars today—and one glaring blind spot:

1. **Model Quality Benchmarks** (`SWE-bench`, `MMLU`, `GPQA`) evaluate *what a model knows*.
2. **Runtime Performance Benchmarks** (`MLPerf Inference`, `vllm bench`, `guidellm`) evaluate *how fast an engine runs once already configured and deployed*.
3. **Pre-Deployment Planning Benchmarks (Missing):** Nobody standardizes how well a planning tool, simulator, or agent **chooses and sizes** `(model, quantization, engine, parallelism, batch/offload, HA topology, governance)` *before* hardware is bought or clusters are provisioned.

Ad-hoc comparisons in blogs and papers routinely fail because of five methodological flaws:
- **Vendor & Format Lock-In:** Benchmarks written around one tool's proprietary config format cannot compare `llmfit`, `Vidur`, `AIConfigurator`, TPU planners, and LLM agents fairly.
- **Mean-Error Masking of Safety Cliffs:** Reporting average `tok/s` MAPE hides catastrophic tail failures—OOM crashes, silent macOS swap thrashing, PCIe collective cliffs, or SLO breaches at p95.
- **Trivial Over-Provisioning Gaming:** A planner can achieve `0%` SLO violations simply by recommending 4x too many GPUs unless scored on **Oracle Cost Regret**.
- **Calibration Data Leakage:** Analytical tools and learned surrogates are often evaluated on the exact same models and batch sizes used to tune their constants.
- **Unfalsifiable Point Estimates:** Tools emit confident single numbers without uncertainty bounds, making procurement and Day-0 acceptance sign-off brittle.

**`ICAP`** closes this gap with an open, vendor-neutral, MLCommons-style benchmark built around a normalized Intermediate Representation (IR), an empirical oracle sweep, and a non-compensatory six-pillar scoring protocol.

---

## 2. Benchmark Taxonomy: Tracks & Divisions (MLPerf-Style)

To avoid apples-to-oranges distortion between a 1-GPU laptop sizer and a multi-node cluster planner, submissions declare a **Track** (problem scope) and a **Division** (prior telemetry budget).

### 2.1 Tracks

| Track | Scope & Silicon | Core Planning Decisions | Representative Problems |
| :--- | :--- | :--- | :--- |
| **Track A — Personal & Edge Silicon (`Local`)** | Apple Silicon unified memory (M3/M4 Pro/Max `36–128 GB`), consumer GPUs + hybrid CPU RAM offload (RTX `4090`/`5090`, AMD Radeon / Strix Halo), NVIDIA GB10/DGX Spark, CPU-only laptops. | Quantization selection, Metal/OS wired headroom, hybrid GPU+RAM offload ($\alpha_{\text{gpu}}$), single-user `tok/s` & `TTFT`, executable `mlx`/`llamacpp`/`ollama` flags. | `4k–64k` long-context GQA, DeepSeek MLA, Hybrid Sliding-Window/SSM, sparse MoE offload, `Q2_K` quality-floor guard. |
| **Track B — Datacenter Serving & Multi-Node Fabric (`Cluster`)** | NVIDIA `L40S PCIe`, `H200 SXM`, **`GB200 NVL72`** (NVLink domain `72`, FP4); AMD `MI300X`/`MI325X`; **Google Cloud TPU `v5p` / `v6e (Trillium)`** (2D/3D Torus ICI, JetStream / vLLM-TPU); IB NDR / RoCEv2. | Overlapping parallelism `(D_attn, T, P, E)`, NVSwitch/ICI vs. PCIe cliffs, colocated vs. disaggregated P/D, Kingman queueing under concurrent/agentic/batch/DAG SLOs. | Multi-node `DeepSeek-V3` (`DP_attn * TP` + `EP`), rail-optimized IB vs. 1-NIC bottleneck, compound RAG DAGs (`<= 2500ms` e2e), P/D crossover. |
| **Track C — Regulated Fleet, Resilience & Economics (`Enterprise`)** | Multi-pool, multi-zone enterprise clusters with governance, waivers, air-gapped constraints, and CapEx/BYOC/API TCO models. | Joint multi-workload bin-packing, `N+1` / `2N` / rolling-drain survival, hard zone isolation, OPA v1 / signed expiring waivers, RFC 8785 determinism, TCO break-even. | Fleet oversubscription detection, zero cross-zone cache leakage, rejected-candidate vs. selected-plan CI gating, audited TCO. |

### 2.2 Submission Divisions

| Division | Prior Telemetry Allowed | What It Measures |
| :--- | :--- | :--- |
| **Closed Zero-Shot (`Closed-ZS`)** | **Zero** ground-truth benchmark traces from the target hardware/engine; only public datasheets, `config.json`, and catalog priors. | First-principles analytical fidelity prior to hardware procurement. |
| **Closed Calibrated (`Closed-Cal`)** | Standardized **60% calibration pack** (measured `(B, S_in, S_bar, TTFT, ITL, mem)`) per hardware family; evaluated strictly on the **40% held-out split** (unseen batches, contexts, and unseen model architectures). | Closed-loop adaptation accuracy (`inform calibrate`, surrogate fitters) without overfitting. |
| **Open (`Open`)** | External offline training corpora, discrete-event simulators (`Vidur`), or frontier LLM planning agents permitted; **zero leakage** from the sealed private test split. | Ceiling achievable by learned surrogates, simulators, and agentic systems. |

---

## 3. Vendor-Neutral Problem & Submission IR

Any tool—whether Go, Rust, Python, or an LLM agent—participates through a thin adapter translating between two formal **Draft 2020-12 JSON Schemas** without adopting `inform`'s YAML syntax:
- **Problem IR:** [`benchmarks/icap/schemas/problem.schema.json`](../../benchmarks/icap/schemas/problem.schema.json) (`ProblemInstance` encoding silicon vendor `nvidia`/`amd`/`apple`/`google_tpu`/`cpu`, `memory_architecture`, `interconnect.topology`, model `config.json` architecture metadata, trace corpus, SLOs, and optional governance/economics).
- **Submission IR:** [`benchmarks/icap/schemas/submission.schema.json`](../../benchmarks/icap/schemas/submission.schema.json) (`PlanSubmission` encoding fit verdicts, peak memory, `tok/s`, `TTFT`/`ITL` p95, `90%` prediction intervals, cliff flags, cost, emitted artifact validity, runtime latency, and network egress).

```mermaid
flowchart LR
    PR["ProblemInstance JSON (Track A / B / C)"] --> AD["Tool Adapter (inform / llmfit / Vidur / AIConfigurator / LLM)"]
    CAL["60% Calibration Pack (Closed-Cal Only)"] --> AD
    AD --> SUB["PlanSubmission JSON (Network-Isolated Sandbox)"]
    GT["Empirical Ground Truth + Exhaustive Oracle Sweep"] --> SC["Reference Scorer (scorer.py)"]
    SUB --> SC
    SC --> REP["6-Pillar Scorecard & Pareto Leaderboard"]
```

---

## 4. The Six-Pillar Metric & Scoring Specification

All six pillars are implemented verbatim in [`benchmarks/icap/scorer.py`](../../benchmarks/icap/scorer.py).

### Pillar 1 — Asymmetric Safety & Feasibility
- **OOM / Swap-Thrash False-Negative Rate (`OOM_FNR`):** Fraction of predicted-fit instances that actually crash OOM or swap `> 1024 MB`:
$$\text{OOM\_FNR} = \frac{|\{i : \hat{f}_i \land (\neg f_i \lor \text{swap}_i > 1024)\}|}{|\{i : \hat{f}_i\}|}$$
- **Conservative False-Positive Rate (`OOM_FPR`):** Fraction of actually-feasible instances falsely rejected ($\neg\hat{f}_i \land f_i$).
- **Asymmetric Safety Penalty:** Weights dangerous OOMs `5x` higher than conservative rejections: $\text{ASP} = 5 \cdot \text{OOM\_FNR} + \text{OOM\_FPR}$.
- **SLO Violation Rate (`SVR`) & Goodput Deficit:** For Track B/C feasible plans, fraction violating `TTFT_p95` or `ITL_p95` under replay, plus $\text{GD}_i = \max(0, 1 - \text{goodput}_i / \text{target\_goodput}_i)$.
- **Zero-Tolerance Hard Constraint Gate:** `isolation_violations == 0`, `oversubscription_misses == 0`, `policy_violations == 0`, and `outbound_egress_bytes == 0` on air-gapped instances.

### Pillar 2 — Scale-Robust Predictive Fidelity (Median + Tail)
Across all feasible predictions comparing predicted $\hat{y}_i$ against empirical $y_i$ for Peak Memory (`GB`), Decode Throughput (`tok/s`), and Prefill Latency (`TTFT_p95 ms`):
- **Symmetric MAPE (`sMAPE`):**
$$\text{sMAPE} = \frac{100}{N} \sum_{i=1}^{N} \frac{|\hat{y}_i - y_i|}{(|\hat{y}_i| + |y_i|) / 2}$$
- **Mean Absolute Log-Ratio Error (`MALRE`):** Scale-invariant symmetric order-of-magnitude error across `10 tok/s` local CPUs and `10,000 tok/s` H200 pods:
$$\text{MALRE} = \frac{1}{N} \sum_{i=1}^{N} \left|\ln\!\left(\frac{\hat{y}_i}{y_i}\right)\right|$$
- **P90 Relative Error:** 90th percentile of $|\hat{y}_i - y_i| / y_i$ (exposes tail breakdowns hidden by medians).
- **Cliff Detection `F1`:** Precision and recall on predicting discrete hardware/serving cliffs (`TOPOLOGY_CLIFF`, `CPU_OFFLOAD_CLIFF`, `UNIFIED_SWAP_CLIFF`, `PD_CROSSOVER`).

### Pillar 3 — Decision Optimality & Oracle Cost Regret
For each problem instance $i$, the **Empirical Oracle** $C(\text{oracle}_i)$ is the minimum monthly fleet cost (or minimum quantized memory footprint on Track A) among *all* configurations empirically verified to fit and meet SLOs via exhaustive ground-truth grid sweep:
$$\text{Regret}_i = \frac{C(\text{plan}_i) - C(\text{oracle}_i)}{C(\text{oracle}_i)}$$
Reporting both **Mean** and **P90 Oracle Cost Regret** makes trivial over-provisioning (`8x` GPUs when `2x` suffice) immediately visible. Multi-objective submissions additionally report normalized **Pareto Hypervolume Ratio (`HVR`)** over `(cost, p95_latency)`.

### Pillar 4 — Uncertainty Calibration (Analytical Honesty)
For tools declaring nominal `90%` ($\alpha = 0.10$) prediction intervals $[l_i, u_i]$:
- **Empirical Coverage Rate (`ECR`)** & **Coverage Calibration Error (`CCE`):** $\text{ECR} = \frac{1}{N} \sum_{i=1}^N \mathbb{1}[l_i \le y_i \le u_i]$, $\text{CCE} = |\text{ECR} - 0.90|$.
- **Normalized Winkler Interval Score (`NWIS`):** Properly scores both sharpness and coverage—tight accurate intervals score low, missed points pay a $\frac{2}{\alpha}$ penalty, and vacuous `±200%` intervals are penalized by width:
$$\text{NWIS}_i = \frac{1}{y_i} \left[ (u_i - l_i) + \frac{2}{\alpha}(l_i - y_i)\mathbb{1}[y_i < l_i] + \frac{2}{\alpha}(y_i - u_i)\mathbb{1}[y_i > u_i] \right]$$

### Pillar 5 — Three-Axis Out-of-Distribution (OOD) Generalization
Every test instance carries an `ood_axis` tag (`in_dist`, `ood_arch`, `ood_ctx`, `ood_scale`):
- **`ood_arch`:** Newly released model architecture (e.g., hybrid SSM/MoE/MLA) supplied purely via `config.json`.
- **`ood_ctx`:** Calibrated at `4k–16k` context, evaluated at `64k–128k` context.
- **`ood_scale`:** Calibrated on single-node `TP=2/4/8`, evaluated on multi-node or alternative fabric (`PCIe`, `IB NDR`, `TPU ICI`).
- **OOD Degradation Ratio:** $\text{OOD\_Ratio} = \text{sMAPE}_{\text{OOD}} / \text{sMAPE}_{\text{in\_dist}}$.

### Pillar 6 — Operational & Systems Fidelity
- **Artifact Executability Rate:** `%` of emitted runtime flags/manifests (`mlx_lm`, `llama-server`, `ollama`, `vllm`, `sglang`, `trtllm`, Helm) that boot and serve ground-truth requests without edits.
- **Bit-Determinism Rate:** `%` of instances producing identical `deterministic_digest_sha256` across repeated invocations.
- **Planner Runtime `p95` (`ms`):** Wall-clock latency to produce `PlanSubmission`.

### Leaderboard Dominance & Eligibility Rule
Submissions **must** first pass Pillar 1 hard gates (`OOM_FNR`, `hard_gate_passed`). Eligible tools are ranked per **Track × Division** via **Pareto Dominance** over `(Asymmetric Safety Penalty, Decode/Mem sMAPE, Mean Oracle Cost Regret)` rather than a single gameable composite score.

---

## 5. Standardized Workload Trace Corpora & Hardware Reference Matrix

### 5.1 Seeded Workload Trace Corpora
Rather than synthetic uniform token lengths, `ICAP` fixes four public, deterministic trace generators (seeded PRNG + public prefix trees):
1. **`Trace-Code-Local` (Track A):** `concurrency=1`, heavy-tailed repository context (`p50=4k`, `p95=32k`, `max=64k`), `output p50=512`.
2. **`Trace-Copilot-Prod` (Track B/C):** Poisson/Gamma bursty arrivals (`cv_a^2 = 1.4`), `35%` intra-tenant prefix hit rate, strict `TTFT p95 <= 800 ms`, `ITL p95 <= 35 ms`.
3. **`Trace-Agent-Swarm` (Track B/C):** Multi-turn sessions (`8 turns/session`), growing prefix context (`12k -> 48k`), `72%` intra-tenant prefix reuse, tool-calling payloads.
4. **`Trace-Compound-RAG-Batch` (Track B/C):** 4-stage compound DAG (`CPU parser -> embedder -> 20x reranker -> LLM <= 2500 ms`) paired with an asynchronous 4-hour batch backfill queue.

### 5.2 Multi-Vendor Hardware Reference Matrix

| Vendor / Family | Representative Targets | Memory & Interconnect Profile |
| :--- | :--- | :--- |
| **Apple Silicon** | M3 Pro `36 GB`, M4 Max `64–128 GB`, M-Ultra `192–512 GB` | `unified` memory (`LPDDR5/X`, Metal wired ceiling) |
| **NVIDIA (Client & DC)** | `RTX 4090 24GB`, `RTX 5090 32GB`, `L40S 48GB PCIe`, `H200 141GB SXM`, **`GB200 NVL72`** | `discrete` VRAM; PCIe Gen4/5, NVSwitch (`domain=8` or `72`), IB NDR (`8x400G`) |
| **AMD** | `Strix Halo` (`unified`), `MI300X 192GB`, `MI325X 256GB` | `unified` / HBM3e `discrete`; xGMI (`domain=8`), RoCEv2 |
| **Google Cloud TPU** | `TPU v5p` (`95 GB HBM`), **`TPU v6e Trillium`** (`32 GB HBM`) | 2D / 3D Torus ICI (`tpu_ici_2d` / `tpu_ici_3d`), JetStream / vLLM-TPU |

---

## 6. Dataset Splits, Contamination Resistance & Audit Governance

1. **Three-Way Split (`40% / 30% / 30%`):**
   - **Public Dev (`40%`):** Open problems + ground-truth traces for adapter development.
   - **Public Test (`30%`):** Open problem IRs with withheld ground truth for community leaderboards.
   - **Sealed Private (`30%`):** Newly released model architectures, unseen context lengths, and unseen multi-node/TPU topologies executed solely by the benchmark committee; rotated semi-annually.
2. **Ground-Truth Provenance:** Every ground-truth record binds `(engine_commit_sha, driver_or_metal_version, weights_sha256, ambient_thermal_state, peak_mem_sampler)` and reports the median of 3 runs after 1 warmup iteration.
3. **Audit & Dispute Protocol:** Submissions ship as a reproducible `submission.tar.gz` (container/binary digest + adapter + `PlanSubmission` JSON) run inside a zero-network harness, with public artifact hashes and an MLCommons-style errata/dispute window prior to each release cut.

---

## 7. Reference Positioning of Existing Tools

| Tool | Track A (`Local`) | Track B (`Cluster`) | Track C (`Enterprise`) | Eligible Divisions | Key Blind Spots Exposed by `ICAP` |
| :--- | :---: | :---: | :---: | :--- | :--- |
| **`inform` (`v0.1–v0.3`)** | **Yes** | **Yes** | **Yes** | `Closed-ZS`, `Closed-Cal` | Uncalibrated `Closed-ZS` relies on catalog priors until `inform calibrate` runs in `Closed-Cal`. |
| **`AlexsJones/llmfit`** | **Yes** | No | No | `Closed-ZS` (`Open` w/ community DB) | Long-context KV decay, Metal swap cliff, `Q2_K` fallback, hybrid offload accuracy; ineligible on Tracks B & C. |
| **Microsoft `Vidur`** | No | **Yes** (GPU) | No | `Open` / `Closed-Cal` | Requires profiling trace calibration per model/GPU; no Apple/TPU/local offload, HA/zones, OPA, or TCO. |
| **NVIDIA `AIConfigurator`** | No | **Yes** (NVIDIA) | No | `Closed-Cal` | NVIDIA-only; no AMD/TPU/Apple Silicon, no joint multi-workload fleet packing, OPA governance, or CapEx TCO. |
| **Frontier LLM (Zero-Shot)** | **Yes** | **Yes** | **Yes** | `Open` / `Closed-ZS` | High variance, frequent OOM/unit hallucinations, non-deterministic lockfiles (`< 100%` determinism). |
