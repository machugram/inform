// Package adapters normalizes planner outputs into ICAP PlanSubmission predictions
// for head-to-head scoring (inform vs llmfit vs others).
package adapters

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/machugram/inform/pkg/emit"
	"github.com/machugram/inform/pkg/lockfile"
	"github.com/machugram/inform/pkg/solver"
)

// PredictionRecord is the normalized per-scenario record used by evals and ICAP.
type PredictionRecord struct {
	ScenarioID            string   `json:"scenario_id"`
	Tool                  string   `json:"tool"`
	ToolVersion           string   `json:"tool_version"`
	ModelID               string   `json:"model_id"`
	Quantization          string   `json:"quantization"`
	PredictedFit          bool     `json:"predicted_fit"`
	PredictedOffloadRatio float64  `json:"predicted_offload_ratio"`
	PredictedPeakMemGB    float64  `json:"predicted_peak_mem_gb"`
	PredictedDecodeTokS   float64  `json:"predicted_decode_tok_s"`
	PredictedTTFTMs       float64  `json:"predicted_ttft_ms"`
	CliffWarnings         []string `json:"cliff_warnings,omitempty"`
	CalibrationStatus     string   `json:"calibration_status,omitempty"`
	ConfidenceBandPct     float64  `json:"confidence_band_pct,omitempty"`
	Command               string   `json:"command,omitempty"`
	CLIWallMs             float64  `json:"cli_wall_ms"`
	OutboundNetworkBytes  int64    `json:"outbound_network_bytes"`
}

// FromPlanResult maps an in-process Solve result into prediction records.
func FromPlanResult(toolVersion string, res *solver.PlanResult, wallMs float64) []PredictionRecord {
	out := make([]PredictionRecord, 0, len(res.Recommendations))
	for _, r := range res.Recommendations {
		peak := r.MemoryPerGPU.Weights + r.MemoryPerGPU.Activations + r.MemoryPerGPU.RuntimeOverhead
		out = append(out, PredictionRecord{
			ScenarioID:            r.WorkloadID,
			Tool:                  "inform",
			ToolVersion:           toolVersion,
			ModelID:               r.SelectedModel.ID,
			Quantization:          r.SelectedModel.Quantization,
			PredictedFit:          true,
			PredictedOffloadRatio: r.Placement.GPUOffloadRatio,
			PredictedPeakMemGB:    peak,
			PredictedDecodeTokS:   r.PerformanceEstimate.ReplicaDecodeTokS,
			PredictedTTFTMs:       r.PerformanceEstimate.TTFTP95Ms,
			CliffWarnings:         r.Warnings,
			CalibrationStatus:     r.PerformanceEstimate.CalibrationStatus,
			ConfidenceBandPct:     r.PerformanceEstimate.ConfidenceBandPct,
			Command:               emit.LocalCommand(r),
			CLIWallMs:             wallMs,
			OutboundNetworkBytes:  0,
		})
	}
	for _, p := range res.PolicyEvaluation.CandidateAudit.Pruned {
		out = append(out, PredictionRecord{
			ScenarioID:           p.WorkloadID,
			Tool:                 "inform",
			ToolVersion:          toolVersion,
			ModelID:              p.ModelID,
			PredictedFit:         false,
			CliffWarnings:        []string{p.Reason},
			CLIWallMs:            wallMs,
			OutboundNetworkBytes: 0,
		})
	}
	return out
}

// FromLockfileJSON loads a plan.lock.json and returns prediction records.
func FromLockfileJSON(path, toolVersion string) ([]PredictionRecord, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var lock lockfile.PlanLock
	if err := json.Unmarshal(b, &lock); err != nil {
		return nil, err
	}
	res := &solver.PlanResult{
		PolicyEvaluation: solver.PolicyEvaluation{
			SelectedPlanStatus:  lock.PolicyEvaluation.SelectedPlanStatus,
			SelectedWaiverCount: lock.PolicyEvaluation.SelectedWaiverCount,
			CandidateAudit:      lock.PolicyEvaluation.CandidateAudit,
		},
		FleetAllocation: lock.FleetAllocationSummary,
		Recommendations: lock.Recommendations,
	}
	if toolVersion == "" {
		toolVersion = lock.ToolVersion
	}
	return FromPlanResult(toolVersion, res, 0), nil
}

// RunInformLocal invokes the inform binary for a local sizing and returns stdout JSON.
func RunInformLocal(bin string, model string, ctx int) ([]PredictionRecord, error) {
	if bin == "" {
		bin = "inform"
	}
	t0 := time.Now()
	cmd := exec.Command(bin, "local", "--model", model, "--ctx", fmt.Sprintf("%d", ctx), "--json")
	out, err := cmd.Output()
	wall := float64(time.Since(t0).Microseconds()) / 1000.0
	if err != nil {
		return nil, fmt.Errorf("inform local: %w", err)
	}
	var res solver.PlanResult
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, err
	}
	return FromPlanResult("cli", &res, wall), nil
}
