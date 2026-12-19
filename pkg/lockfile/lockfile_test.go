package lockfile

import (
	"testing"
	"time"

	"github.com/machugram/inform/pkg/solver"
)

func TestJCSBitDeterminism100Runs(t *testing.T) {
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
			Pools: []solver.PoolSummary{
				{PoolID: "local-host", NodesTotal: 1, NodesAllocated: 1, NodesFree: 0, AssignedWorkloads: []string{"local-coder"}},
			},
		},
		Recommendations: []solver.Recommendation{
			{
				WorkloadID:    "local-coder",
				SelectedModel: solver.SelectedModel{ID: "Qwen/Qwen2.5-32B-Instruct", Quantization: "mlx_4bit"},
			},
		},
	}
	inputs := InputsSummary{
		Fleet:    InputRef{Name: "mac", SHA256: "111"},
		Workload: InputRef{Name: "coder", SHA256: "222"},
		Catalog:  InputRef{ID: "inform-official-2026-12", SHA256: "333"},
	}

	first, err := Build("0.1.0", inputs, res, time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		next, err := Build("0.1.0", inputs, res, time.Date(2026, 12, 10+i, 0, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		if next.DeterministicDigestSHA != first.DeterministicDigestSHA {
			t.Fatalf("digest drifted on run %d: %s != %s", i, next.DeterministicDigestSHA, first.DeterministicDigestSHA)
		}
	}
}

func BenchmarkDigestJCS(b *testing.B) {
	m := map[string]any{
		"b": 2,
		"a": []any{"x", "y", 3.14},
		"c": map[string]any{"z": true, "m": "hello"},
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := DigestJCS(m); err != nil {
			b.Fatal(err)
		}
	}
}
