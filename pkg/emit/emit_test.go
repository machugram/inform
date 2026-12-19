package emit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/machugram/inform/pkg/fleet"
	"github.com/machugram/inform/pkg/lockfile"
	"github.com/machugram/inform/pkg/solver"
)

func TestLocalCommandFormatsSupportedEngines(t *testing.T) {
	cases := []struct {
		engine   string
		quant    string
		mode     string
		offload  float64
		ep       int
		dp       int
		contains string
	}{
		{"mlx", "mlx_4bit", "", 1.0, 1, 1, "mlx_lm.server --model mlx-community/Qwen2.5-32B-Instruct-4bit"},
		{"llamacpp", "gguf_q4_k_m", "hybrid_offload", 0.75, 1, 1, "llama-server -hf Qwen/Qwen2.5-32B-Instruct-GGUF:Q4_K_M"},
		{"llamacpp", "gguf_q4_k_m", "moe_expert_offload", 0.45, 1, 1, `-ot ".ffn_.*_exps.=CPU"`},
		{"ollama", "gguf_q4_k_m", "", 1.0, 1, 1, "ollama run qwen2.5:32b"},
		{"sglang", "fp8", "", 1.0, 8, 8, "--ep-size 8 --dp-size 8 --enable-dp-attention"},
		{"vllm", "fp8", "", 1.0, 8, 2, "--enable-expert-parallel --data-parallel-size 2"},
	}
	for _, tc := range cases {
		rec := solver.Recommendation{
			SelectedModel: solver.SelectedModel{
				ID:           "Qwen/Qwen2.5-32B-Instruct",
				Quantization: tc.quant,
				KVCacheDtype: "fp8",
			},
			Placement: solver.Placement{
				Engine:          tc.engine,
				ExecutionMode:   tc.mode,
				GPUOffloadRatio: tc.offload,
				Parallelism:     solver.Parallelism{TP: 2, EP: tc.ep, DPAttn: tc.dp},
			},
			MemoryPerGPU: solver.MemoryPerGPU{TargetBatchSize: 8},
		}
		cmd := LocalCommand(rec)
		if !strings.Contains(cmd, tc.contains) {
			t.Fatalf("engine %s: expected %q in %q", tc.engine, tc.contains, cmd)
		}
	}
}

func TestWriteArtifactsCreatesADRValuesDay0BenchAndSubmission(t *testing.T) {
	res := &solver.PlanResult{
		PolicyEvaluation: solver.PolicyEvaluation{
			SelectedPlanStatus: "PASS",
			CandidateAudit: solver.CandidateAudit{
				Blocked:        []solver.AuditEntry{},
				WaiverRequired: []solver.AuditEntry{},
			},
		},
		FleetAllocation: solver.FleetAllocationSummary{
			FitsInFleet: true,
			Pools:       []solver.PoolSummary{},
		},
		Recommendations: []solver.Recommendation{
			{
				WorkloadID: "analyst-copilot",
				SelectedModel: solver.SelectedModel{
					ID:           "Qwen/Qwen2.5-72B-Instruct",
					Quantization: "fp8",
					KVCacheDtype: "fp8",
				},
				Placement: solver.Placement{
					PoolID:          "pool-h200-restricted",
					Engine:          "sglang",
					Parallelism:     solver.Parallelism{TP: 2, PP: 1, EP: 1, DPAttn: 1},
					ReplicasActive:  4,
					ReplicasHATotal: 8,
					NodesAllocated:  2,
					GPUOffloadRatio: 1.0,
				},
				MemoryPerGPU: solver.MemoryPerGPU{Weights: 37.08, Activations: 2.0, RuntimeOverhead: 3.5},
				PerformanceEstimate: solver.PerformanceEstimate{
					CalibrationStatus: "uncalibrated",
					ConfidenceBandPct: 18,
					TTFTP95Ms:         757,
					ITLP95Ms:          26,
					ReplicaDecodeTokS: 1846,
				},
			},
		},
	}
	lock, err := lockfile.Build("0.1.0", lockfile.InputsSummary{}, res, time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}

	outDir := t.TempDir()
	files, err := WriteArtifacts(outDir, lock)
	if err != nil {
		t.Fatalf("WriteArtifacts failed: %v", err)
	}
	if len(files) != 4 {
		t.Fatalf("expected 4 emitted files, got %v", files)
	}
	for _, rel := range []string{"adr-plan.md", filepath.Join("analyst-copilot", "sglang-values.yaml"), "day0-acceptance-bench.yaml", "icap-submission.json"} {
		if _, err := os.Stat(filepath.Join(outDir, rel)); err != nil {
			t.Fatalf("missing emitted artifact %s: %v", rel, err)
		}
	}
	subBytes, err := os.ReadFile(filepath.Join(outDir, "icap-submission.json"))
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(subBytes, &parsed); err != nil {
		t.Fatalf("invalid icap-submission.json: %v", err)
	}
	if parsed["benchmark_version"] != "icap/v1" {
		t.Fatalf("unexpected benchmark_version: %v", parsed["benchmark_version"])
	}
}

func TestLocalCommandContextAndFlagHardening(t *testing.T) {
	// Must use exact MaxContextLen (32768), NOT TargetBatchSize*2048 (which was 534528).
	recSG := solver.Recommendation{
		WorkloadID:    "cop",
		MaxContextLen: 32768,
		SelectedModel: solver.SelectedModel{ID: "Qwen/Qwen2.5-72B-Instruct", Quantization: "bf16", KVCacheDtype: "bf16"},
		Placement: solver.Placement{
			Engine: "sglang", ExecutionMode: "disaggregated_pd",
			Parallelism: solver.Parallelism{TP: 4, PP: 2, EP: 1, DPAttn: 1},
		},
		MemoryPerGPU: solver.MemoryPerGPU{TargetBatchSize: 261},
	}
	cmdSG := LocalCommand(recSG)
	if !strings.Contains(cmdSG, "--context-length 32768") || strings.Contains(cmdSG, "534528") {
		t.Fatalf("expected --context-length 32768, got %q", cmdSG)
	}
	if !strings.Contains(cmdSG, "--dtype bfloat16") || strings.Contains(cmdSG, "--quantization bf16") {
		t.Fatalf("expected --dtype bfloat16 (never --quantization bf16), got %q", cmdSG)
	}
	if !strings.Contains(cmdSG, "--pp-size 2") || !strings.Contains(cmdSG, "--disaggregation-mode decode") {
		t.Fatalf("expected --pp-size 2 and --disaggregation-mode decode in %q", cmdSG)
	}

	recVL := recSG
	recVL.Placement.Engine = "vllm"
	recVL.SelectedModel.Quantization = "nvfp4"
	recVL.SelectedModel.KVCacheDtype = "fp8"
	cmdVL := LocalCommand(recVL)
	if !strings.Contains(cmdVL, "--max-model-len 32768") || !strings.Contains(cmdVL, "--pipeline-parallel-size 2") || !strings.Contains(cmdVL, "--quantization modelopt_fp4") {
		t.Fatalf("unexpected vllm command: %q", cmdVL)
	}

	recCPU := solver.Recommendation{
		MaxContextLen: 16384,
		SelectedModel: solver.SelectedModel{ID: "meta-llama/Llama-3.1-8B-Instruct"},
		Placement:     solver.Placement{Engine: "llamacpp", ExecutionMode: "cpu_only"},
	}
	if cmdCPU := LocalCommand(recCPU); !strings.Contains(cmdCPU, "-c 16384 -ngl 0") {
		t.Fatalf("expected -c 16384 -ngl 0 for cpu_only, got %q", cmdCPU)
	}
}

func TestWithCacheDir(t *testing.T) {
	if got := WithCacheDir("mlx_lm.server --model foo", "mlx", "/Volumes/My Drive/hf"); got != "HF_HOME='/Volumes/My Drive/hf' mlx_lm.server --model foo" {
		t.Fatalf("unexpected mlx cache dir cmd: %q", got)
	}
	if got := WithCacheDir("OLLAMA_NUM_CTX=16384 ollama run qwen2.5:7b", "ollama", "/Volumes/SSD/ollama"); got != "OLLAMA_MODELS='/Volumes/SSD/ollama' OLLAMA_NUM_CTX=16384 ollama run qwen2.5:7b" {
		t.Fatalf("unexpected ollama cache dir cmd: %q", got)
	}
	if got := WithCacheDir("llama-server -hf foo -c 8192", "llamacpp", "/Volumes/SSD/llama"); got != "LLAMA_CACHE='/Volumes/SSD/llama' llama-server -hf foo -c 8192" {
		t.Fatalf("unexpected llamacpp cache dir cmd: %q", got)
	}
}

func TestWriteArtifactsWithFleetK8sAIBrixChainsAndNoClobber(t *testing.T) {
	fl := &fleet.Fleet{
		Name:           "prod-airgap",
		Environment:    "on_prem_airgapped",
		AirGapped:      true,
		FailureDomains: fleet.FailureDomains{TopologyKey: "topology.kubernetes.io/zone"},
		Pools: []fleet.NodePool{{
			ID: "pool-h200", Zone: "restricted", Nodes: 4,
			GPU:       &fleet.GPUConfig{Vendor: "nvidia", Chip: "H200", Count: 8, VRAMGB: 141},
			CPU:       fleet.CPUConfig{Cores: 128, RAMGB: 1024},
			InterNode: &fleet.InterNodeConfig{Type: "infiniband_ndr", NICs: 8, NICGbps: 400, RDMA: true},
		}},
	}
	res := &solver.PlanResult{
		PolicyEvaluation: solver.PolicyEvaluation{SelectedPlanStatus: "PASS"},
		FleetAllocation:  solver.FleetAllocationSummary{FitsInFleet: true},
		Recommendations: []solver.Recommendation{
			{
				WorkloadID:    "compare-w",
				MaxContextLen: 32768,
				SelectedModel: solver.SelectedModel{ID: "Qwen/Qwen2.5-72B-Instruct", Quantization: "fp8", KVCacheDtype: "fp8"},
				Placement: solver.Placement{
					PoolID: "pool-h200", IsolationZone: "restricted", Engine: "sglang", ExecutionMode: "disaggregated_pd",
					Parallelism: solver.Parallelism{TP: 4, PP: 1, EP: 1, DPAttn: 1}, GPUsPerReplica: 4,
					ReplicasActive: 2, PrefillReplicas: 1, DecodeReplicas: 1, ReplicasHATotal: 4, NodesAllocated: 2,
				},
				MemoryPerGPU:        solver.MemoryPerGPU{Weights: 37.0, TargetBatchSize: 16},
				PerformanceEstimate: solver.PerformanceEstimate{ColdStartS: 45.0},
				Warnings:            []string{"PREFIX_ROUTING_REQUIRED", "PD_CROSSOVER"},
			},
			{
				WorkloadID:    "compare-w",
				MaxContextLen: 32768,
				SelectedModel: solver.SelectedModel{ID: "meta-llama/Llama-3.3-70B-Instruct", Quantization: "fp8", KVCacheDtype: "fp8"},
				Placement: solver.Placement{
					PoolID: "pool-h200", IsolationZone: "restricted", Engine: "sglang", ExecutionMode: "colocated",
					Parallelism: solver.Parallelism{TP: 2, PP: 1, EP: 1, DPAttn: 1}, GPUsPerReplica: 2,
					ReplicasActive: 2, ReplicasHATotal: 4, NodesAllocated: 1,
				},
				MemoryPerGPU:        solver.MemoryPerGPU{Weights: 36.0, TargetBatchSize: 16},
				PerformanceEstimate: solver.PerformanceEstimate{ColdStartS: 35.0},
			},
		},
		ChainRecommendations: []solver.ChainRecommendation{{
			ChainID: "rag", EndToEndSLOMs: 2000, CriticalPathMs: 1200, FitsSLO: true,
			Stages: []solver.StageRecommendation{{StageID: "gen", Type: "model_llm", PoolID: "pool-h200", SelectedModel: "Qwen/Qwen2.5-32B-Instruct", ReplicasTotal: 2, NodesAllocated: 1}},
		}},
	}
	lock, err := lockfile.Build("0.1.0", lockfile.InputsSummary{}, res, time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	_, err = WriteArtifactsWithFleet(outDir, lock, fl)
	if err != nil {
		t.Fatalf("WriteArtifactsWithFleet failed: %v", err)
	}

	// Verify both per_model_compare files exist without clobbering!
	qwenFile := filepath.Join(outDir, "compare-w", "sglang-qwen-qwen2-5-72b-instruct-values.yaml")
	llamaFile := filepath.Join(outDir, "compare-w", "sglang-meta-llama-llama-3-3-70b-instruct-values.yaml")
	qb, err := os.ReadFile(qwenFile)
	if err != nil {
		t.Fatalf("missing non-clobbered qwen values: %v", err)
	}
	if _, err := os.Stat(llamaFile); err != nil {
		t.Fatalf("missing non-clobbered llama values: %v", err)
	}
	qStr := string(qb)
	for _, want := range []string{"HF_HUB_OFFLINE", "shmSizeGi: 16", "startupProbe:", "podDisruptionBudget:", "topologySpreadConstraints:", `strategy: "prefix_aware"`, "nvidia.com/gpu"} {
		if !strings.Contains(qStr, want) {
			t.Fatalf("expected %q in rendered Helm values:\n%s", want, qStr)
		}
	}

	// Verify AIBrix PodAutoscaler, StormService, Chain stage, and flat day0 bench!
	for _, rel := range []string{
		filepath.Join("compare-w", "aibrix-podautoscaler.yaml"),
		filepath.Join("compare-w", "aibrix-stormservice.yaml"),
		filepath.Join("chains", "rag", "gen-values.yaml"),
	} {
		if _, err := os.Stat(filepath.Join(outDir, rel)); err != nil {
			t.Fatalf("missing expected artifact %s: %v", rel, err)
		}
	}
	benchBytes, _ := os.ReadFile(filepath.Join(outDir, "day0-acceptance-bench.yaml"))
	if strings.Contains(string(benchBytes), "apiVersion:") {
		t.Fatalf("day0-acceptance-bench.yaml must use flat canonical YAML, got:\n%s", string(benchBytes))
	}
}
