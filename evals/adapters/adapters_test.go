package adapters

import (
	"testing"

	"github.com/machugram/inform/pkg/solver"
)

func TestFromPlanResultIncludesPrunedCliffs(t *testing.T) {
	res := &solver.PlanResult{
		Recommendations: []solver.Recommendation{{
			WorkloadID: "local-interactive",
			SelectedModel: solver.SelectedModel{
				ID: "Qwen/Qwen2.5-Coder-7B-Instruct", Quantization: "mlx_4bit",
			},
			Placement:    solver.Placement{Engine: "mlx", GPUOffloadRatio: 1},
			MemoryPerGPU: solver.MemoryPerGPU{Weights: 5, Activations: 0.5, RuntimeOverhead: 1},
			PerformanceEstimate: solver.PerformanceEstimate{
				CalibrationStatus: "uncalibrated", ConfidenceBandPct: 18, ReplicaDecodeTokS: 26, TTFTP95Ms: 400,
			},
		}},
		PolicyEvaluation: solver.PolicyEvaluation{
			CandidateAudit: solver.CandidateAudit{
				Pruned: []solver.PrunedEntry{{
					WorkloadID: "local-interactive",
					ModelID:    "Qwen/Qwen2.5-32B-Instruct",
					Reason:     "UNIFIED_SWAP_CLIFF",
				}},
			},
		},
	}
	recs := FromPlanResult("0.1.0", res, 12.5)
	if len(recs) != 2 {
		t.Fatalf("expected 2 records, got %d", len(recs))
	}
	if recs[0].CalibrationStatus != "uncalibrated" || recs[0].Command == "" {
		t.Fatalf("feasible row missing calibration/command: %+v", recs[0])
	}
	if recs[1].PredictedFit || recs[1].CliffWarnings[0] != "UNIFIED_SWAP_CLIFF" {
		t.Fatalf("pruned row unexpected: %+v", recs[1])
	}
}

func TestFromLLMFitJSONParsesLooseShapes(t *testing.T) {
	raw := []byte(`{"recommendations":[{"model":"Llama-3.1-8B","quant":"Q4_K_M","fit":"perfect","mem_gb":5.2,"tok_s":40}]}`)
	recs, err := FromLLMFitJSON("EVAL-DEV-01", "v-test", raw, 80)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || !recs[0].PredictedFit || recs[0].PredictedPeakMemGB != 5.2 {
		t.Fatalf("unexpected: %+v", recs)
	}
}
