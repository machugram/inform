package economics

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/machugram/inform/pkg/fleet"
)

func TestEconomicsMatchingAndRFC58NodeCost(t *testing.T) {
	fb, err := os.ReadFile(filepath.Join("..", "..", "examples", "sovereign-regulated", "fleet.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	fl, err := fleet.ParseYAML(fb)
	if err != nil {
		t.Fatal(err)
	}
	eb, err := os.ReadFile(filepath.Join("..", "..", "examples", "sovereign-regulated", "economics.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	ec, err := ParseYAML(eb)
	if err != nil {
		t.Fatalf("ParseYAML economics failed: %v", err)
	}

	// Pool 0: NVIDIA H200 SXM 141GB 8 GPUs -> exact RFC-0001 §5.8 node monthly cost $14,443.63
	h200Pool := &fl.Pools[0]
	hcH200, err := ec.MatchPool(h200Pool)
	if err != nil {
		t.Fatalf("MatchPool(H200) failed: %v", err)
	}
	moH200, err := ec.MonthlyNodeCost(hcH200, h200Pool.GPU.Count)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(moH200-14443.63) > 0.01 {
		t.Fatalf("expected H200 MonthlyNodeCost $14443.63, got $%.4f", moH200)
	}

	// Pool 1: NVIDIA L40S PCIe 48GB 4 GPUs -> on_prem_capex ($3,557.55/mo)
	l40sPool := &fl.Pools[1]
	hcL40S, err := ec.MatchPool(l40sPool)
	if err != nil {
		t.Fatalf("MatchPool(L40S) failed: %v", err)
	}
	moL40S, err := ec.MonthlyNodeCost(hcL40S, l40sPool.GPU.Count)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(moL40S-3557.55) > 0.02 {
		t.Fatalf("expected L40S MonthlyNodeCost $3557.55, got $%.2f", moL40S)
	}

	// Hourly lease path (sovereign_byoc H200)
	byocPool := *h200Pool
	byocPool.Provider = "sovereign_byoc"
	hcBYOC, err := ec.MatchPool(&byocPool)
	if err != nil || hcBYOC.PricingModel != "hourly_lease" {
		t.Fatalf("expected hourly_lease BYOC match, got hc=%+v err=%v", hcBYOC, err)
	}
	moBYOC, err := ec.MonthlyNodeCost(hcBYOC, byocPool.GPU.Count)
	if err != nil {
		t.Fatal(err)
	}
	expectedBYOC := 730.0 * 8.0 * 3.15 * 0.85
	if math.Abs(moBYOC-expectedBYOC) > 0.01 {
		t.Fatalf("expected BYOC MonthlyNodeCost $%.2f, got $%.2f", expectedBYOC, moBYOC)
	}

	// Blended API baseline helper check
	blended := BlendedAPICostPer1M(ec.Baselines[0], 4096, 512, 0.35)
	if blended <= 0 {
		t.Fatalf("expected positive BlendedAPICostPer1M, got %.4f", blended)
	}
}

func TestEconomicsRejectsInvalidUtilizationScenario(t *testing.T) {
	bad := []byte(`name: bad
currency: USD
utilization_scenarios: [1.2]
`)
	if _, err := ParseYAML(bad); err == nil {
		t.Fatal("expected error for utilization_scenarios > 1.0")
	}
}

func TestCPUOnlyLeaseAndValidationGuards(t *testing.T) {
	bad := []byte(`name: bad
currency: USD
hardware_costs:
  - { chip: H200, pricing_model: on_prem_capex, capex: { node_purchase_cost: -10, node_tdp_kw: 5 } }
`)
	if _, err := ParseYAML(bad); err == nil {
		t.Fatal("expected error for negative capex cost / zero depreciation years")
	}

	ec := &EconomicsSpec{
		Name: "cpu-lease",
		HardwareCosts: []HardwareCost{{
			PoolID:       "cpu-pool",
			PricingModel: "hourly_lease",
			Lease:        &LeasePricing{NodeHourlyRate: 2.0, CommitmentDiscountPct: 0},
		}},
	}
	mo, err := ec.MonthlyNodeCost(&ec.HardwareCosts[0], 0)
	if err != nil || math.Abs(mo-1460.0) > 0.01 {
		t.Fatalf("expected $1460/mo for CPU node lease, got %.2f err=%v", mo, err)
	}
}
