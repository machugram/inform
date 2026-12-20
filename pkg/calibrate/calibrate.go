// Package calibrate fits bounded NNLS hardware/engine multipliers kappa in [0.5, 2.5]^4
// from empirical telemetry (vllm bench serve, guidellm, genai-perf, llama-bench).
package calibrate

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/machugram/inform/pkg/solver"
)

// Sample represents one measured latency observation with its decomposed analytical components.
type Sample struct {
	Chip         string  `json:"chip"`
	Engine       string  `json:"engine"`
	Architecture string  `json:"architecture"`
	TCompMs      float64 `json:"t_comp_ms"`
	TMemMs       float64 `json:"t_mem_ms"`
	TCommMs      float64 `json:"t_comm_ms"`
	TOvhMs       float64 `json:"t_ovh_ms"`
	MeasuredMs   float64 `json:"measured_ms"`
}

// FitBoundedNNLS fits kappa = (comp, mem, comm, ovh) in [0.5, 2.5]^4 minimizing
// sum_i ((pred_i(kappa) - meas_i) / meas_i)^2 and computes the empirical p95 residual %.
func FitBoundedNNLS(samples []Sample) (solver.CalibMultipliers, error) {
	valid := 0
	for _, s := range samples {
		if s.MeasuredMs > 0 {
			valid++
		}
	}
	if valid == 0 {
		return solver.DefaultMultipliers(), fmt.Errorf("no valid calibration samples with measured_ms > 0")
	}

	k := [4]float64{1.0, 1.0, 1.0, 1.0}
	lr := 0.05

	loss := func(c [4]float64) float64 {
		var sum float64
		for _, s := range samples {
			if s.MeasuredMs <= 0 {
				continue
			}
			pred := c[0]*s.TCompMs + c[1]*s.TMemMs + c[2]*s.TCommMs + c[3]*s.TOvhMs
			rel := (pred - s.MeasuredMs) / s.MeasuredMs
			sum += rel * rel
		}
		return sum
	}

	// Projected coordinate/gradient descent inside box [0.5, 2.5]^4
	for step := 0; step < 600; step++ {
		var grad [4]float64
		for _, s := range samples {
			if s.MeasuredMs <= 0 {
				continue
			}
			pred := k[0]*s.TCompMs + k[1]*s.TMemMs + k[2]*s.TCommMs + k[3]*s.TOvhMs
			coef := 2.0 * (pred - s.MeasuredMs) / (s.MeasuredMs * s.MeasuredMs)
			grad[0] += coef * s.TCompMs
			grad[1] += coef * s.TMemMs
			grad[2] += coef * s.TCommMs
			grad[3] += coef * s.TOvhMs
		}
		curLoss := loss(k)
		stepSize := lr
		for bt := 0; bt < 8; bt++ {
			var next [4]float64
			for j := 0; j < 4; j++ {
				v := k[j] - stepSize*grad[j]
				if v < 0.5 {
					v = 0.5
				} else if v > 2.5 {
					v = 2.5
				}
				next[j] = v
			}
			if loss(next) <= curLoss {
				k = next
				break
			}
			stepSize *= 0.5
		}
	}

	rels := make([]float64, 0, valid)
	for _, s := range samples {
		if s.MeasuredMs <= 0 {
			continue
		}
		pred := k[0]*s.TCompMs + k[1]*s.TMemMs + k[2]*s.TCommMs + k[3]*s.TOvhMs
		rels = append(rels, 100.0*math.Abs(pred-s.MeasuredMs)/s.MeasuredMs)
	}
	sort.Float64s(rels)
	p95 := 0.0
	if len(rels) > 0 {
		idx := int(math.Ceil(0.95*float64(len(rels)))) - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= len(rels) {
			idx = len(rels) - 1
		}
		p95 = math.Round(rels[idx]*10.0) / 10.0
	}

	return solver.CalibMultipliers{
		Comp: math.Round(k[0]*1000.0) / 1000.0,
		Mem:  math.Round(k[1]*1000.0) / 1000.0,
		Comm: math.Round(k[2]*1000.0) / 1000.0,
		Ovh:  math.Round(k[3]*1000.0) / 1000.0,
		Band: p95,
	}, nil
}

// FitByProfile groups samples by "chip|engine|architecture" and fits bounded NNLS per group.
func FitByProfile(samples []Sample) (map[string]solver.CalibMultipliers, error) {
	grouped := make(map[string][]Sample)
	for _, s := range samples {
		if s.MeasuredMs <= 0 {
			continue
		}
		key := "default"
		if s.Chip != "" || s.Engine != "" || s.Architecture != "" {
			key = fmt.Sprintf("%s|%s|%s", s.Chip, s.Engine, s.Architecture)
		}
		grouped[key] = append(grouped[key], s)
	}
	if len(grouped) == 0 {
		return nil, fmt.Errorf("no valid calibration samples with measured_ms > 0")
	}
	out := make(map[string]solver.CalibMultipliers, len(grouped))
	for k, grp := range grouped {
		fit, err := FitBoundedNNLS(grp)
		if err != nil {
			return nil, fmt.Errorf("profile %s: %w", k, err)
		}
		out[k] = fit
	}
	return out, nil
}

// LoadSamples reads calibration telemetry JSON from disk.
func LoadSamples(path string) ([]Sample, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var samples []Sample
	if err := json.Unmarshal(b, &samples); err != nil {
		return nil, err
	}
	return samples, nil
}

// LoadProfiles reads fitted calibration profiles JSON (either map[key]CalibMultipliers or raw []Sample).
func LoadProfiles(path string) (map[string]solver.CalibMultipliers, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read calibration %s: %w", path, err)
	}
	trimmed := strings.TrimSpace(string(b))
	if strings.HasPrefix(trimmed, "[") {
		var samples []Sample
		if err := json.Unmarshal(b, &samples); err != nil {
			return nil, fmt.Errorf("parse calibration samples %s: %w", path, err)
		}
		return FitByProfile(samples)
	}
	var m map[string]solver.CalibMultipliers
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("parse calibration profiles %s: %w", path, err)
	}
	if len(m) == 0 {
		return nil, fmt.Errorf("calibration file %s contains no profiles", path)
	}
	return m, nil
}

// DefaultProfilePath returns the user-level local calibration profile path:
// $XDG_CONFIG_HOME/inform/calib.json if set, otherwise ~/.config/inform/calib.json.
func DefaultProfilePath() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "inform", "calib.json")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "inform", "calib.json")
}

// LoadDefaultProfiles loads the saved local calibration profile if it exists.
// Returns (nil, "", nil) when no default file is present.
func LoadDefaultProfiles() (map[string]solver.CalibMultipliers, string, error) {
	path := DefaultProfilePath()
	if path == "" {
		return nil, "", nil
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", nil
		}
		return nil, path, fmt.Errorf("stat default calibration %s: %w", path, err)
	}
	profs, err := LoadProfiles(path)
	if err != nil {
		return nil, path, err
	}
	return profs, path, nil
}
