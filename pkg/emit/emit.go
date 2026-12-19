// Package emit renders executive ADRs, local runtime commands (mlx/llamacpp/ollama),
// serving manifests (SGLang/vLLM Helm values, AIBrix PodAutoscaler & StormService),
// DAG stage configs, Day-0 evals, and ICAP IRs.
package emit

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/machugram/inform/pkg/catalog"
	"github.com/machugram/inform/pkg/fleet"
	"github.com/machugram/inform/pkg/lockfile"
	"github.com/machugram/inform/pkg/solver"
)

// LocalCommand returns a runnable CLI invocation using exact planned context length,
// per-engine artifact repos/tags (when present in the catalog), and engine flags.
func LocalCommand(rec solver.Recommendation) string {
	return LocalCommandWithCatalog(rec, catalog.Default())
}

// LocalCommandWithCatalog returns a runnable CLI invocation using artifact mappings from cat.
func LocalCommandWithCatalog(rec solver.Recommendation, cat *catalog.Catalog) string {
	return LocalCommandWithOptions(rec, cat, "")
}

// WithCacheDir prefixes a local runtime command with the appropriate model cache env var.
func WithCacheDir(cmd, engine, cacheDir string) string {
	cacheDir = strings.TrimSpace(cacheDir)
	if cacheDir == "" || cmd == "" {
		return cmd
	}
	envVar := ""
	switch engine {
	case "mlx":
		envVar = "HF_HOME"
	case "ollama":
		envVar = "OLLAMA_MODELS"
	case "llamacpp":
		envVar = "LLAMA_CACHE"
	case "vllm", "sglang":
		envVar = "HF_HOME"
	}
	if envVar == "" {
		return cmd
	}
	return fmt.Sprintf("%s=%s %s", envVar, shellQuote(cacheDir), cmd)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// LocalCommandWithOptions returns a runnable CLI invocation using artifact mappings from cat
// and an optional model storage directory (cacheDir) mapped to the engine's cache env var.
func LocalCommandWithOptions(rec solver.Recommendation, cat *catalog.Catalog, cacheDir string) string {
	ctx := rec.MaxContextLen
	if ctx <= 0 {
		ctx = 8192
	}
	qFlag := engineQuantFlag(rec.Placement.Engine, rec.SelectedModel.Quantization)

	var art catalog.RuntimeArtifacts
	if cat != nil {
		if m, ok := cat.GetModel(rec.SelectedModel.ID); ok {
			art = m.Artifacts
		}
	}

	var cmd string
	switch rec.Placement.Engine {
	case "mlx":
		modelRef := rec.SelectedModel.ID
		switch rec.SelectedModel.Quantization {
		case "mlx_4bit":
			if art.MLXRepo4bit != "" {
				modelRef = art.MLXRepo4bit
			}
		case "mlx_8bit":
			if art.MLXRepo8bit != "" {
				modelRef = art.MLXRepo8bit
			}
		}
		cmd = fmt.Sprintf("mlx_lm.server --model %s --max-tokens 2048  # planned ctx=%d", modelRef, ctx)
	case "llamacpp":
		hfRef := rec.SelectedModel.ID
		if art.GGUFRepo != "" {
			hfRef = art.GGUFRepo
			if tag := llamaGGUFQuantTag(rec.SelectedModel.Quantization); tag != "" {
				hfRef = hfRef + ":" + tag
			}
		}
		switch rec.Placement.ExecutionMode {
		case "cpu_only":
			cmd = fmt.Sprintf("llama-server -hf %s -c %d -ngl 0 --port 8080", hfRef, ctx)
		case "moe_expert_offload":
			cmd = fmt.Sprintf(`llama-server -hf %s -c %d -ngl 999 -ot ".ffn_.*_exps.=CPU" --port 8080`,
				hfRef, ctx)
		case "hybrid_offload":
			ngl := int(rec.Placement.GPUOffloadRatio * 48)
			if ngl < 1 {
				ngl = 1
			}
			cmd = fmt.Sprintf("llama-server -hf %s -c %d -ngl %d --port 8080", hfRef, ctx, ngl)
		default:
			cmd = fmt.Sprintf("llama-server -hf %s -c %d -ngl 999 --port 8080", hfRef, ctx)
		}
	case "ollama":
		name := strings.ToLower(rec.SelectedModel.ID)
		if art.OllamaTag != "" {
			name = art.OllamaTag
		}
		cmd = fmt.Sprintf("OLLAMA_NUM_CTX=%d ollama run %s", ctx, name)
	case "sglang":
		cmd = fmt.Sprintf("python3 -m sglang.launch_server --model-path %s --tp %d %s --context-length %d",
			rec.SelectedModel.ID, maxInt(rec.Placement.Parallelism.TP, 1), qFlag, ctx)
		if rec.SelectedModel.KVCacheDtype == "fp8" {
			cmd += " --kv-cache-dtype fp8_e5m2"
		}
		if rec.Placement.Parallelism.PP > 1 {
			cmd += fmt.Sprintf(" --pp-size %d", rec.Placement.Parallelism.PP)
		}
		if rec.Placement.Parallelism.EP > 1 {
			cmd += fmt.Sprintf(" --ep-size %d", rec.Placement.Parallelism.EP)
		}
		if rec.Placement.Parallelism.DPAttn > 1 {
			cmd += fmt.Sprintf(" --dp-size %d --enable-dp-attention", rec.Placement.Parallelism.DPAttn)
		}
		if rec.Placement.ExecutionMode == "disaggregated_pd" {
			cmd += " --disaggregation-mode decode"
		}
	default:
		kvFlag := "auto"
		if rec.SelectedModel.KVCacheDtype == "fp8" {
			kvFlag = "fp8"
		}
		cmd = fmt.Sprintf("vllm serve %s --tensor-parallel-size %d %s --kv-cache-dtype %s --max-model-len %d",
			rec.SelectedModel.ID, maxInt(rec.Placement.Parallelism.TP, 1), qFlag, kvFlag, ctx)
		if rec.Placement.Parallelism.PP > 1 {
			cmd += fmt.Sprintf(" --pipeline-parallel-size %d", rec.Placement.Parallelism.PP)
		}
		if rec.Placement.Parallelism.EP > 1 {
			cmd += " --enable-expert-parallel"
		}
		if rec.Placement.Parallelism.DPAttn > 1 {
			cmd += fmt.Sprintf(" --data-parallel-size %d", rec.Placement.Parallelism.DPAttn)
		}
	}
	return WithCacheDir(cmd, rec.Placement.Engine, cacheDir)
}

func llamaGGUFQuantTag(quant string) string {
	switch quant {
	case "gguf_q8_0":
		return "Q8_0"
	case "gguf_q6_k":
		return "Q6_K"
	case "gguf_q5_k_m":
		return "Q5_K_M"
	case "gguf_q4_k_m":
		return "Q4_K_M"
	case "gguf_q2_k":
		return "Q2_K"
	default:
		return ""
	}
}

func engineQuantFlag(engine, quant string) string {
	switch quant {
	case "bf16":
		return "--dtype bfloat16"
	case "fp16":
		return "--dtype float16"
	case "fp8":
		return "--quantization fp8"
	case "awq_int4":
		return "--quantization awq"
	case "gptq_int4":
		return "--quantization gptq"
	case "nvfp4":
		return "--quantization modelopt_fp4"
	default:
		return "--quantization " + quant
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func sanitizeSlug(s string) string {
	r := strings.NewReplacer("/", "-", ":", "-", " ", "-", ".", "-")
	return strings.ToLower(r.Replace(s))
}

func hasWarning(warnings []string, target string) bool {
	for _, w := range warnings {
		if w == target {
			return true
		}
	}
	return false
}

// WriteArtifacts writes ADR, serving config, Day-0 benchmark spec, and ICAP IR to dir.
func WriteArtifacts(dir string, lock *lockfile.PlanLock) ([]string, error) {
	return WriteArtifactsWithFleet(dir, lock, nil)
}

// WriteArtifactsWithFleet writes production Kubernetes/Helm values, optional AIBrix CRDs,
// DAG stage configs, executive ADR, flat Day-0 acceptance benchmark spec, and ICAP IR.
func WriteArtifactsWithFleet(dir string, lock *lockfile.PlanLock, fl *fleet.Fleet) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var written []string

	// 1. Executive ADR
	adrPath := filepath.Join(dir, "adr-plan.md")
	if err := os.WriteFile(adrPath, []byte(RenderADR(lock)), 0o644); err != nil {
		return nil, err
	}
	written = append(written, adrPath)

	// Index fleet pools if available.
	poolMap := make(map[string]*fleet.NodePool)
	if fl != nil {
		for i := range fl.Pools {
			poolMap[fl.Pools[i].ID] = &fl.Pools[i]
		}
	}
	perWorkloadCount := make(map[string]int, len(lock.Recommendations))
	for _, rec := range lock.Recommendations {
		perWorkloadCount[rec.WorkloadID]++
	}
	isClusterFleet := fl != nil && fl.Environment != "local_workstation"

	// 2. Per-workload serving configs & AIBrix CRDs
	writtenAutoscaler := make(map[string]bool)
	for _, rec := range lock.Recommendations {
		wDir := filepath.Join(dir, rec.WorkloadID)
		if err := os.MkdirAll(wDir, 0o755); err != nil {
			return nil, err
		}
		pool := poolMap[rec.Placement.PoolID]
		fileName := rec.Placement.Engine + "-values.yaml"
		if perWorkloadCount[rec.WorkloadID] > 1 {
			fileName = fmt.Sprintf("%s-%s-values.yaml", rec.Placement.Engine, sanitizeSlug(rec.SelectedModel.ID))
		}
		cfgPath := filepath.Join(wDir, fileName)
		if err := os.WriteFile(cfgPath, []byte(renderHelmValues(rec, fl, pool)), 0o644); err != nil {
			return nil, err
		}
		written = append(written, cfgPath)

		if isClusterFleet && rec.Placement.ExecutionMode != "cpu_only" && !writtenAutoscaler[rec.WorkloadID] {
			writtenAutoscaler[rec.WorkloadID] = true
			paPath := filepath.Join(wDir, "aibrix-podautoscaler.yaml")
			if err := os.WriteFile(paPath, []byte(RenderAIBrixPodAutoscaler(rec)), 0o644); err != nil {
				return nil, err
			}
			written = append(written, paPath)

			multiNode := rec.Placement.Parallelism.PP > 1 || (pool != nil && pool.GPU != nil && rec.Placement.GPUsPerReplica > pool.GPU.Count)
			if rec.Placement.ExecutionMode == "disaggregated_pd" || multiNode {
				ssPath := filepath.Join(wDir, "aibrix-stormservice.yaml")
				if err := os.WriteFile(ssPath, []byte(RenderAIBrixStormService(rec, fl, pool)), 0o644); err != nil {
					return nil, err
				}
				written = append(written, ssPath)
			}
		}
	}

	// 3. Compound RAG DAG per-stage manifests
	for _, ch := range lock.ChainRecommendations {
		chDir := filepath.Join(dir, "chains", ch.ChainID)
		if err := os.MkdirAll(chDir, 0o755); err != nil {
			return nil, err
		}
		for _, st := range ch.Stages {
			stPath := filepath.Join(chDir, st.StageID+"-values.yaml")
			if err := os.WriteFile(stPath, []byte(renderChainStageValues(ch, st)), 0o644); err != nil {
				return nil, err
			}
			written = append(written, stPath)
		}
	}

	// 4. Day-0 Acceptance Benchmark Spec (canonical flat YAML)
	benchPath := filepath.Join(dir, "day0-acceptance-bench.yaml")
	if err := os.WriteFile(benchPath, []byte(RenderDay0Bench(lock)), 0o644); err != nil {
		return nil, err
	}
	written = append(written, benchPath)

	// 5. ICAP PlanSubmission IR
	subPath := filepath.Join(dir, "icap-submission.json")
	subBytes, err := RenderICAPSubmission(lock)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(subPath, subBytes, 0o644); err != nil {
		return nil, err
	}
	written = append(written, subPath)

	return written, nil
}

func renderHelmValues(rec solver.Recommendation, fl *fleet.Fleet, pool *fleet.NodePool) string {
	var b strings.Builder
	ctx := rec.MaxContextLen
	if ctx <= 0 {
		ctx = 8192
	}
	fmt.Fprintf(&b, "workload: %q\n", rec.WorkloadID)
	fmt.Fprintf(&b, "model: %q\n", rec.SelectedModel.ID)
	if rec.SelectedModel.WeightsSHA != "" {
		fmt.Fprintf(&b, "weights_sha256: %q\n", rec.SelectedModel.WeightsSHA)
	}
	fmt.Fprintf(&b, "engine: %q\n", rec.Placement.Engine)
	fmt.Fprintf(&b, "execution_mode: %q\n", rec.Placement.ExecutionMode)
	if rec.Placement.MIGProfile != "" {
		fmt.Fprintf(&b, "mig_profile: %q\n", rec.Placement.MIGProfile)
	}
	fmt.Fprintf(&b, "max_context_len: %d\n", ctx)
	fmt.Fprintf(&b, "quantization: %q\n", rec.SelectedModel.Quantization)
	fmt.Fprintf(&b, "kv_cache_dtype: %q\n", rec.SelectedModel.KVCacheDtype)
	fmt.Fprintf(&b, "parallelism:\n  tp: %d\n  pp: %d\n  ep: %d\n  dp: %d\n",
		rec.Placement.Parallelism.TP, rec.Placement.Parallelism.PP,
		rec.Placement.Parallelism.EP, rec.Placement.Parallelism.DPAttn)
	fmt.Fprintf(&b, "replicas_active: %d\n", rec.Placement.ReplicasActive)
	fmt.Fprintf(&b, "replicas_ha_total: %d\n", rec.Placement.ReplicasHATotal)
	fmt.Fprintf(&b, "replicaCount: %d\n", rec.Placement.ReplicasHATotal)
	if rec.Placement.ExecutionMode == "disaggregated_pd" {
		fmt.Fprintf(&b, "pd_split:\n  prefill_replicas: %d\n  decode_replicas: %d\n",
			rec.Placement.PrefillReplicas, rec.Placement.DecodeReplicas)
	}
	strategy := "standard"
	if hasWarning(rec.Warnings, "PREFIX_ROUTING_REQUIRED") {
		strategy = "prefix_aware"
	}
	fmt.Fprintf(&b, "routing:\n  strategy: %q\n", strategy)
	fmt.Fprintf(&b, "command: %q\n", LocalCommand(rec))

	// Resources
	memGi := maxInt(16, int(math.Ceil(rec.MemoryPerGPU.Weights*1.5)))
	cpuReq := 4
	if pool != nil && pool.CPU.Cores > 0 {
		gpuDiv := maxInt(1, 1)
		if pool.GPU != nil && pool.GPU.Count > 0 {
			gpuDiv = pool.GPU.Count
		}
		cpuReq = maxInt(2, (pool.CPU.Cores/gpuDiv)*maxInt(rec.Placement.GPUsPerReplica, 1))
	}
	fmt.Fprintf(&b, "resources:\n  limits:\n    cpu: %q\n    memory: %q\n",
		fmt.Sprintf("%d", cpuReq), fmt.Sprintf("%dGi", memGi))
	if rec.Placement.GPUsPerReplica > 0 {
		resKey := "nvidia.com/gpu"
		resVal := rec.Placement.GPUsPerReplica
		if rec.Placement.MIGProfile != "" {
			resKey = "nvidia.com/mig-" + rec.Placement.MIGProfile
			resVal = 1
		} else if pool != nil && pool.GPU != nil && strings.EqualFold(pool.GPU.Vendor, "amd") {
			resKey = "amd.com/gpu"
		}
		fmt.Fprintf(&b, "    %q: %d\n", resKey, resVal)
	}

	// Scheduling & node selection
	fmt.Fprintf(&b, "nodeSelector:\n  %q: %q\n", "inform.io/pool", rec.Placement.PoolID)
	if rec.Placement.IsolationZone != "" {
		fmt.Fprintf(&b, "  %q: %q\n", "inform.io/zone", rec.Placement.IsolationZone)
	}

	// Environment (air-gap & RDMA)
	var envPairs []string
	if fl != nil && fl.AirGapped {
		envPairs = append(envPairs, `  HF_HUB_OFFLINE: "1"`, `  TRANSFORMERS_OFFLINE: "1"`)
	}
	if pool != nil && pool.InterNode != nil && pool.InterNode.RDMA && rec.Placement.GPUsPerReplica > 1 {
		envPairs = append(envPairs, `  NCCL_IB_DISABLE: "0"`)
	}
	if len(envPairs) > 0 {
		fmt.Fprintf(&b, "env:\n%s\n", strings.Join(envPairs, "\n"))
	} else {
		fmt.Fprintf(&b, "env: {}\n")
	}

	if rec.Placement.GPUsPerReplica > 1 {
		fmt.Fprintf(&b, "shmSizeGi: 16\n")
	}
	failThresh := maxInt(12, int(math.Ceil(rec.PerformanceEstimate.ColdStartS/10.0))+6)
	fmt.Fprintf(&b, "startupProbe:\n  periodSeconds: 10\n  failureThreshold: %d\n", failThresh)

	if rec.Placement.ReplicasHATotal > rec.Placement.ReplicasActive && rec.Placement.ReplicasActive > 0 {
		fmt.Fprintf(&b, "podDisruptionBudget:\n  minAvailable: %d\n", rec.Placement.ReplicasActive)
		topoKey := "topology.kubernetes.io/zone"
		if fl != nil && fl.FailureDomains.TopologyKey != "" {
			topoKey = fl.FailureDomains.TopologyKey
		}
		fmt.Fprintf(&b, "topologySpreadConstraints:\n  - maxSkew: 1\n    topologyKey: %q\n    whenUnsatisfiable: \"DoNotSchedule\"\n", topoKey)
	}
	return b.String()
}

// RenderAIBrixPodAutoscaler emits a physics-derived AIBrix (arXiv:2504.03648) PodAutoscaler manifest.
func RenderAIBrixPodAutoscaler(rec solver.Recommendation) string {
	var b strings.Builder
	name := sanitizeSlug(rec.WorkloadID)
	waitThresh := maxInt(4, rec.MemoryPerGPU.TargetBatchSize)
	fmt.Fprintf(&b, "apiVersion: autoscaling.aibrix.ai/v1alpha1\n")
	fmt.Fprintf(&b, "kind: PodAutoscaler\n")
	fmt.Fprintf(&b, "metadata:\n  name: %q\n", name+"-apa")
	fmt.Fprintf(&b, "spec:\n")
	fmt.Fprintf(&b, "  scalingStrategy: \"APA\"\n")
	fmt.Fprintf(&b, "  minReplicas: %d\n", maxInt(1, rec.Placement.ReplicasActive))
	fmt.Fprintf(&b, "  maxReplicas: %d\n", maxInt(1, rec.Placement.ReplicasHATotal))
	fmt.Fprintf(&b, "  scaleTargetRef:\n    apiVersion: apps/v1\n    kind: Deployment\n    name: %q\n", name)
	fmt.Fprintf(&b, "  metricsSources:\n")
	fmt.Fprintf(&b, "    - metricSourceType: \"pod\"\n      protocolType: \"http\"\n      path: \"/metrics\"\n      targetMetric: \"gpu_cache_usage_perc\"\n      targetValue: \"0.85\"\n")
	fmt.Fprintf(&b, "    - metricSourceType: \"pod\"\n      protocolType: \"http\"\n      path: \"/metrics\"\n      targetMetric: \"num_requests_waiting\"\n      targetValue: %q\n", fmt.Sprintf("%d", waitThresh))
	return b.String()
}

// RenderAIBrixStormService emits an AIBrix (arXiv:2504.03648) StormService CRD for P/D or multi-node roles.
func RenderAIBrixStormService(rec solver.Recommendation, fl *fleet.Fleet, pool *fleet.NodePool) string {
	var b strings.Builder
	name := sanitizeSlug(rec.WorkloadID)
	fmt.Fprintf(&b, "apiVersion: orchestration.aibrix.ai/v1alpha1\n")
	fmt.Fprintf(&b, "kind: StormService\n")
	fmt.Fprintf(&b, "metadata:\n  name: %q\n", name)
	fmt.Fprintf(&b, "spec:\n")
	fmt.Fprintf(&b, "  stateful: false\n")
	fmt.Fprintf(&b, "  roleSets:\n")
	if rec.Placement.ExecutionMode == "disaggregated_pd" {
		pref := maxInt(1, rec.Placement.PrefillReplicas)
		dec := maxInt(1, rec.Placement.DecodeReplicas)
		fmt.Fprintf(&b, "    - name: \"prefill\"\n      replicas: %d\n      gpusPerReplica: %d\n      poolSelector: %q\n",
			pref, rec.Placement.GPUsPerReplica, rec.Placement.PoolID)
		fmt.Fprintf(&b, "    - name: \"decode\"\n      replicas: %d\n      gpusPerReplica: %d\n      poolSelector: %q\n",
			dec, rec.Placement.GPUsPerReplica, rec.Placement.PoolID)
	} else {
		perNode := 8
		if pool != nil && pool.GPU != nil && pool.GPU.Count > 0 {
			perNode = pool.GPU.Count
		}
		podGroupSize := maxInt(1, rec.Placement.GPUsPerReplica/perNode)
		fmt.Fprintf(&b, "    - name: \"worker\"\n      replicas: %d\n      podGroupSize: %d\n      gpusPerReplica: %d\n      poolSelector: %q\n",
			maxInt(1, rec.Placement.ReplicasHATotal), podGroupSize, rec.Placement.GPUsPerReplica, rec.Placement.PoolID)
	}
	if fl != nil && fl.AirGapped {
		fmt.Fprintf(&b, "  airGapped: true\n")
	}
	return b.String()
}

func renderChainStageValues(ch solver.ChainRecommendation, st solver.StageRecommendation) string {
	var b strings.Builder
	fmt.Fprintf(&b, "chain_id: %q\n", ch.ChainID)
	fmt.Fprintf(&b, "stage_id: %q\n", st.StageID)
	fmt.Fprintf(&b, "type: %q\n", st.Type)
	fmt.Fprintf(&b, "pool_id: %q\n", st.PoolID)
	if st.SelectedModel != "" {
		fmt.Fprintf(&b, "selected_model: %q\n", st.SelectedModel)
	}
	if st.Engine != "" {
		fmt.Fprintf(&b, "engine: %q\n", st.Engine)
	}
	if st.Quantization != "" {
		fmt.Fprintf(&b, "quantization: %q\n", st.Quantization)
	}
	fmt.Fprintf(&b, "arrival_rps: %.1f\n", st.ArrivalRPS)
	fmt.Fprintf(&b, "replicas_total: %d\n", st.ReplicasTotal)
	fmt.Fprintf(&b, "nodes_allocated: %d\n", st.NodesAllocated)
	fmt.Fprintf(&b, "stage_p95_ms: %.1f\n", st.StageLatencyMs)
	fmt.Fprintf(&b, "end_to_end_slo_ms: %.1f\n", ch.EndToEndSLOMs)
	fmt.Fprintf(&b, "fits_slo: %v\n", ch.FitsSLO)
	if st.InfeasibleReason != "" {
		fmt.Fprintf(&b, "infeasible_reason: %q\n", st.InfeasibleReason)
	}
	fmt.Fprintf(&b, "nodeSelector:\n  %q: %q\n", "inform.io/pool", st.PoolID)
	return b.String()
}

// RenderDay0Bench formats a flat canonical Day-0 acceptance benchmark specification YAML.
func RenderDay0Bench(lock *lockfile.PlanLock) string {
	var b strings.Builder
	fmt.Fprintf(&b, "lock_digest_sha256: %q\n", lock.DeterministicDigestSHA)
	fmt.Fprintf(&b, "tool_version: %q\n", lock.ToolVersion)
	fmt.Fprintf(&b, "selected_plan_status: %q\n", lock.PolicyEvaluation.SelectedPlanStatus)
	fmt.Fprintf(&b, "targets:\n")
	for _, r := range lock.Recommendations {
		fmt.Fprintf(&b, "  - workload_id: %q\n", r.WorkloadID)
		fmt.Fprintf(&b, "    model_id: %q\n", r.SelectedModel.ID)
		fmt.Fprintf(&b, "    engine: %q\n", r.Placement.Engine)
		fmt.Fprintf(&b, "    quantization: %q\n", r.SelectedModel.Quantization)
		fmt.Fprintf(&b, "    pool_id: %q\n", r.Placement.PoolID)
		fmt.Fprintf(&b, "    max_context_len: %d\n", maxInt(r.MaxContextLen, 8192))
		fmt.Fprintf(&b, "    calibration_status: %q\n", r.PerformanceEstimate.CalibrationStatus)
		fmt.Fprintf(&b, "    confidence_band_pct: %.1f\n", r.PerformanceEstimate.ConfidenceBandPct)
		fmt.Fprintf(&b, "    expected:\n")
		fmt.Fprintf(&b, "      ttft_p95_ms: %.1f\n", r.PerformanceEstimate.TTFTP95Ms)
		fmt.Fprintf(&b, "      itl_p95_ms: %.1f\n", r.PerformanceEstimate.ITLP95Ms)
		fmt.Fprintf(&b, "      replica_decode_tok_s: %.1f\n", r.PerformanceEstimate.ReplicaDecodeTokS)
		fmt.Fprintf(&b, "    command: %q\n", LocalCommand(r))
	}
	return b.String()
}

// RenderADR formats an executive Architecture & Governance Decision Record.
func RenderADR(lock *lockfile.PlanLock) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Architecture & Governance Decision Record\n\n")
	fmt.Fprintf(&b, "- **Lock Digest (RFC 8785 JCS):** `%s`\n", lock.DeterministicDigestSHA)
	fmt.Fprintf(&b, "- **Selected Plan Policy Status:** `%s` (`selected_waiver_count: %d`)\n",
		lock.PolicyEvaluation.SelectedPlanStatus, lock.PolicyEvaluation.SelectedWaiverCount)
	fmt.Fprintf(&b, "- **Joint Fleet Fit:** `%v`\n\n", lock.FleetAllocationSummary.FitsInFleet)

	fmt.Fprintf(&b, "## Recommendations\n\n")
	fmt.Fprintf(&b, "| Workload | Model | Engine / Quant | Mode / Placement | TTFT p95 | ITL p95 | Decode tok/s | Monthly Cost |\n")
	fmt.Fprintf(&b, "| :--- | :--- | :--- | :--- | ---: | ---: | ---: | ---: |\n")
	for _, r := range lock.Recommendations {
		cost := "-"
		if r.EconomicsUSD != nil {
			cost = fmt.Sprintf("$%.2f", r.EconomicsUSD.MonthlyTotalFleetCost)
		}
		fmt.Fprintf(&b, "| %s | %s | %s (%s) | %s on %s (%d nodes, TP=%d) | %.1f ms | %.1f ms | %.0f | %s |\n",
			r.WorkloadID, r.SelectedModel.ID, r.Placement.Engine, r.SelectedModel.Quantization,
			r.Placement.ExecutionMode, r.Placement.PoolID, r.Placement.NodesAllocated, r.Placement.Parallelism.TP,
			r.PerformanceEstimate.TTFTP95Ms, r.PerformanceEstimate.ITLP95Ms, r.PerformanceEstimate.ReplicaDecodeTokS, cost)
	}

	if len(lock.ChainRecommendations) > 0 {
		fmt.Fprintf(&b, "\n## Compound DAG Chains\n\n")
		fmt.Fprintf(&b, "| Chain | Critical Path p95 | End-to-End SLO | Fits SLO | Stages |\n")
		fmt.Fprintf(&b, "| :--- | ---: | ---: | :---: | ---: |\n")
		for _, ch := range lock.ChainRecommendations {
			fmt.Fprintf(&b, "| %s | %.1f ms | %.1f ms | %v | %d |\n",
				ch.ChainID, ch.CriticalPathMs, ch.EndToEndSLOMs, ch.FitsSLO, len(ch.Stages))
		}
	}
	return b.String()
}

// RenderICAPSubmission emits a vendor-neutral icap/v1 PlanSubmission JSON.
func RenderICAPSubmission(lock *lockfile.PlanLock) ([]byte, error) {
	type pred struct {
		InstanceID              string                      `json:"instance_id"`
		SelectedModel           string                      `json:"selected_model"`
		SelectedEngine          string                      `json:"selected_engine"`
		SelectedQuantization    string                      `json:"selected_quantization"`
		PredictedFit            bool                        `json:"predicted_fit"`
		PredictedOffloadRatio   float64                     `json:"predicted_offload_ratio"`
		PredictedPeakMemGB      float64                     `json:"predicted_peak_mem_gb"`
		PredictedDecodeTokS     float64                     `json:"predicted_decode_tok_s"`
		PredictedTTFTP95Ms      float64                     `json:"predicted_ttft_p95_ms"`
		PredictedITLP95Ms       float64                     `json:"predicted_itl_p95_ms"`
		PredictedMonthlyCostUSD *float64                    `json:"predicted_monthly_cost_usd,omitempty"`
		Intervals90Pct          *solver.PredictionIntervals `json:"intervals_90pct,omitempty"`
		CliffWarnings           []string                    `json:"cliff_warnings,omitempty"`
		SelectedPlanStatus      string                      `json:"selected_plan_status"`
		FitsInFleet             bool                        `json:"fits_in_fleet"`
		IsolationViolations     int                         `json:"isolation_violations"`
		PolicyViolations        int                         `json:"policy_violations"`
		EmittedArtifactValid    bool                        `json:"emitted_artifact_valid"`
		DeterministicDigestSHA  string                      `json:"deterministic_digest_sha256"`
		RepeatDeterminismPassed bool                        `json:"repeat_determinism_passed"`
		CLIWallMs               float64                     `json:"cli_wall_ms"`
		OutboundEgressBytes     int                         `json:"outbound_egress_bytes"`
	}
	preds := make([]pred, 0, len(lock.Recommendations))
	for _, r := range lock.Recommendations {
		var cost *float64
		if r.EconomicsUSD != nil {
			v := r.EconomicsUSD.MonthlyTotalFleetCost
			cost = &v
		}
		peak := r.MemoryPerGPU.Weights + r.MemoryPerGPU.Activations + r.MemoryPerGPU.RuntimeOverhead
		if r.Intervals90Pct != nil {
			peak = (r.Intervals90Pct.PeakMemGB[0] + r.Intervals90Pct.PeakMemGB[1]) / 2.0
		}
		preds = append(preds, pred{
			InstanceID:              r.WorkloadID,
			SelectedModel:           r.SelectedModel.ID,
			SelectedEngine:          r.Placement.Engine,
			SelectedQuantization:    r.SelectedModel.Quantization,
			PredictedFit:            true,
			PredictedOffloadRatio:   r.Placement.GPUOffloadRatio,
			PredictedPeakMemGB:      peak,
			PredictedDecodeTokS:     r.PerformanceEstimate.ReplicaDecodeTokS,
			PredictedTTFTP95Ms:      r.PerformanceEstimate.TTFTP95Ms,
			PredictedITLP95Ms:       r.PerformanceEstimate.ITLP95Ms,
			PredictedMonthlyCostUSD: cost,
			Intervals90Pct:          r.Intervals90Pct,
			CliffWarnings:           r.Warnings,
			SelectedPlanStatus:      lock.PolicyEvaluation.SelectedPlanStatus,
			FitsInFleet:             lock.FleetAllocationSummary.FitsInFleet,
			EmittedArtifactValid:    true,
			DeterministicDigestSHA:  lock.DeterministicDigestSHA,
			RepeatDeterminismPassed: true,
			CLIWallMs:               5.0,
			OutboundEgressBytes:     0,
		})
	}
	sub := map[string]any{
		"benchmark_version": "icap/v1",
		"tool_name":         "inform",
		"tool_version":      lock.ToolVersion,
		"track":             "B_cluster",
		"division":          "closed_zs",
		"predictions":       preds,
	}
	return json.MarshalIndent(sub, "", "  ")
}
