package tui

import (
	"strings"
	"testing"

	"github.com/machugram/inform/pkg/catalog"
	"github.com/machugram/inform/pkg/solver"
)

func TestRenderFrameAndGoalFilter(t *testing.T) {
	recs := []solver.Recommendation{
		{
			SelectedModel:       solver.SelectedModel{ID: "Qwen/Qwen2.5-3B-Instruct", Quantization: "mlx_4bit"},
			Placement:           solver.Placement{Engine: "mlx"},
			MemoryPerGPU:        solver.MemoryPerGPU{Weights: 1.7, Activations: 0.6, RuntimeOverhead: 1.0},
			PerformanceEstimate: solver.PerformanceEstimate{ReplicaDecodeTokS: 58},
		},
		{
			SelectedModel:       solver.SelectedModel{ID: "Qwen/Qwen2.5-Coder-7B-Instruct", Quantization: "mlx_4bit"},
			Placement:           solver.Placement{Engine: "mlx"},
			MemoryPerGPU:        solver.MemoryPerGPU{Weights: 4.3, Activations: 0.7, RuntimeOverhead: 1.0},
			PerformanceEstimate: solver.PerformanceEstimate{ReplicaDecodeTokS: 26},
		},
	}

	coding := filterByGoal(recs, "coding")
	if len(coding) != 1 || coding[0].SelectedModel.ID != "Qwen/Qwen2.5-Coder-7B-Instruct" {
		t.Fatalf("expected coding filter to return coder model, got %+v", coding)
	}

	frame := RenderFrame(State{
		HardwareLabel: "apple M3-Pro (18 GB unified)",
		Goal:          "coding",
		Ctx:           16384,
		Recs:          coding,
		Pruned:        []solver.PrunedEntry{{ModelID: "Qwen/Qwen2.5-32B-Instruct", Reason: "UNIFIED_SWAP_CLIFF", Remediation: "needs ~11.7GB more RAM"}},
		ShowPruned:    true,
		Catalog:       catalog.Default(),
	})
	for _, want := range []string{"inform tui", "Qwen2.5-Coder-7B-Instruct", "mlx-community/Qwen2.5-Coder-7B-Instruct-4bit", "Pruned (1)"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("expected %q in rendered frame:\n%s", want, frame)
		}
	}
}
