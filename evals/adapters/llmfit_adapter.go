package adapters

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// LLMFitRecommendRow is a minimal parse of `llmfit recommend --json` style output.
// Fields are intentionally loose — adapters must not correct llmfit's math.
type LLMFitRecommendRow struct {
	Model        string  `json:"model"`
	Name         string  `json:"name"`
	Quant        string  `json:"quant"`
	Quantization string  `json:"quantization"`
	Fit          string  `json:"fit"`
	Fits         *bool   `json:"fits"`
	MemGB        float64 `json:"mem_gb"`
	MemoryGB     float64 `json:"memory_gb"`
	TokS         float64 `json:"tok_s"`
	TokensPerSec float64 `json:"tokens_per_sec"`
	Score        float64 `json:"score"`
}

// FromLLMFitJSON maps raw llmfit JSON (array or {recommendations:[...]}) into PredictionRecords.
func FromLLMFitJSON(scenarioID, toolVersion string, raw []byte, wallMs float64) ([]PredictionRecord, error) {
	var rows []LLMFitRecommendRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		var wrap struct {
			Recommendations []LLMFitRecommendRow `json:"recommendations"`
			Models          []LLMFitRecommendRow `json:"models"`
		}
		if err2 := json.Unmarshal(raw, &wrap); err2 != nil {
			return nil, fmt.Errorf("parse llmfit json: %v / %v", err, err2)
		}
		rows = wrap.Recommendations
		if len(rows) == 0 {
			rows = wrap.Models
		}
	}
	out := make([]PredictionRecord, 0, len(rows))
	for _, r := range rows {
		model := r.Model
		if model == "" {
			model = r.Name
		}
		quant := r.Quant
		if quant == "" {
			quant = r.Quantization
		}
		mem := r.MemGB
		if mem == 0 {
			mem = r.MemoryGB
		}
		tok := r.TokS
		if tok == 0 {
			tok = r.TokensPerSec
		}
		fit := true
		if r.Fits != nil {
			fit = *r.Fits
		} else if r.Fit != "" {
			f := strings.ToLower(r.Fit)
			fit = f == "perfect" || f == "good" || f == "ok" || f == "fits" || f == "true"
		}
		out = append(out, PredictionRecord{
			ScenarioID:           scenarioID,
			Tool:                 "llmfit",
			ToolVersion:          toolVersion,
			ModelID:              model,
			Quantization:         quant,
			PredictedFit:         fit,
			PredictedPeakMemGB:   mem,
			PredictedDecodeTokS:  tok,
			CLIWallMs:            wallMs,
			OutboundNetworkBytes: 0,
		})
	}
	return out, nil
}

// RunLLMFitRecommend shells out to a pinned llmfit binary when available.
func RunLLMFitRecommend(bin, scenarioID string, limit int) ([]PredictionRecord, error) {
	if bin == "" {
		bin = "llmfit"
	}
	if limit <= 0 {
		limit = 5
	}
	t0 := time.Now()
	cmd := exec.Command(bin, "recommend", "--json", "--limit", strconv.Itoa(limit))
	out, err := cmd.Output()
	wall := float64(time.Since(t0).Microseconds()) / 1000.0
	if err != nil {
		return nil, fmt.Errorf("llmfit recommend: %w (is llmfit installed and pinned?)", err)
	}
	ver := "unknown"
	if vb, err := exec.Command(bin, "--version").Output(); err == nil {
		ver = strings.TrimSpace(string(vb))
	}
	return FromLLMFitJSON(scenarioID, ver, out, wall)
}

// WriteRecordsJSON writes prediction records for the ICAP / eval harness.
func WriteRecordsJSON(path string, recs []PredictionRecord) error {
	b, err := json.MarshalIndent(recs, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
