package workload

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestParseSovereignWorkloadAndInheritance(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "examples", "sovereign-regulated", "workload.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	wl, err := ParseYAML(b)
	if err != nil {
		t.Fatalf("ParseYAML failed: %v", err)
	}
	if len(wl.Profiles) != 3 || len(wl.Chains) != 1 {
		t.Fatalf("expected 3 profiles and 1 chain, got %d profiles / %d chains",
			len(wl.Profiles), len(wl.Chains))
	}

	// Default resilience vs profile override
	copilot := wl.Profiles[0]
	resCopilot := wl.EffectiveResilience(copilot.Resilience, false)
	if resCopilot.TargetHeadroomPct != 20 || resCopilot.MaxColdStartS != 90 {
		t.Fatalf("unexpected default resilience: %+v", resCopilot)
	}
	batch := wl.Profiles[2]
	resBatch := wl.EffectiveResilience(batch.Resilience, false)
	if resBatch.TargetHeadroomPct != 10 || resBatch.MaxColdStartS != 300 || resBatch.AvailabilityTier != "n_plus_1" {
		t.Fatalf("unexpected batch override resilience: %+v", resBatch)
	}

	// Effective arrival rates
	avgC, peakC := copilot.EffectiveArrivalRPS()
	if avgC != 6.0 || peakC != 9.0 {
		t.Fatalf("expected interactive avg=6 peak=9, got avg=%.2f peak=%.2f", avgC, peakC)
	}
	agent := wl.Profiles[1]
	avgA, peakA := agent.EffectiveArrivalRPS()
	if avgA != 4.0 || peakA != 8.0 {
		t.Fatalf("expected agentic avg=4 peak=8, got avg=%.2f peak=%.2f", avgA, peakA)
	}
	avgB, peakB := batch.EffectiveArrivalRPS()
	expectedBatch := batch.Traffic.TotalRequestsPerWindow / (batch.Traffic.CompletionWindowHours * 3600.0)
	if math.Abs(avgB-expectedBatch) > 1e-6 || math.Abs(peakB-expectedBatch) > 1e-6 {
		t.Fatalf("unexpected batch RPS: avg=%.4f peak=%.4f", avgB, peakB)
	}

	// Chain DAG topological order
	order, err := TopologicalOrder(wl.Chains[0].Stages)
	if err != nil || len(order) != 4 {
		t.Fatalf("expected 4 ordered DAG stages, got order=%v err=%v", order, err)
	}
}

func TestTopologicalOrderRejectsCycles(t *testing.T) {
	stages := []ChainStage{
		{ID: "a", Type: "cpu_logic", DependsOn: []string{"b"}},
		{ID: "b", Type: "cpu_logic", DependsOn: []string{"a"}},
	}
	if _, err := TopologicalOrder(stages); err == nil {
		t.Fatal("expected cycle error in TopologicalOrder")
	}
}

func TestValidateRejectsContextOverflow(t *testing.T) {
	wl := &WorkloadSpec{
		Name: "too-long",
		Profiles: []Profile{{
			ID:     "too-long",
			Class:  "interactive",
			Tokens: TokenConfig{InputP95: 8000, OutputP95: 2000, MaxContextLen: 8192},
			Models: []string{"Qwen/Qwen2.5-32B-Instruct"},
		}},
	}
	if err := wl.Validate(); err == nil {
		t.Fatal("expected context overflow validation error")
	}
}

func TestValidateRejectsInvalidTrafficCachingAndDuplicates(t *testing.T) {
	badCaching := &WorkloadSpec{
		Name: "bad-cache",
		Profiles: []Profile{{
			ID:      "p1",
			Class:   "interactive",
			Tokens:  TokenConfig{InputP50: 100, InputP95: 200, OutputP50: 50, OutputP95: 100, MaxContextLen: 1024},
			Caching: CachingConfig{PrefixHit: 1.5, Routing: "magic"},
			Models:  []string{"Qwen/Qwen2.5-Coder-7B-Instruct"},
		}},
	}
	if err := badCaching.Validate(); err == nil {
		t.Fatal("expected error for invalid prefix_hit / routing")
	}

	dupProf := &WorkloadSpec{
		Name: "dup",
		Profiles: []Profile{
			{ID: "p1", Class: "interactive", Tokens: TokenConfig{MaxContextLen: 1024}, Models: []string{"m"}},
			{ID: "p1", Class: "interactive", Tokens: TokenConfig{MaxContextLen: 1024}, Models: []string{"m"}},
		},
	}
	if err := dupProf.Validate(); err == nil {
		t.Fatal("expected duplicate profile id error")
	}
}
