package solver

import (
	"testing"
	"time"

	"github.com/machugram/inform/pkg/catalog"
	"github.com/machugram/inform/pkg/economics"
	"github.com/machugram/inform/pkg/fleet"
	"github.com/machugram/inform/pkg/policy"
	"github.com/machugram/inform/pkg/workload"
)

func TestCPUOnlyWorkstationAndClusterFallback(t *testing.T) {
	fl := &fleet.Fleet{
		Name:        "cpu-laptop",
		Environment: "local_workstation",
		Pools: []fleet.NodePool{{
			ID:    "cpu-only-host",
			Nodes: 1,
			CPU:   fleet.CPUConfig{Cores: 16, RAMGB: 64, RAMBandwidthGBs: 90},
		}},
	}
	wl := &workload.WorkloadSpec{
		Name: "cpu-local",
		Profiles: []workload.Profile{{
			ID:              "local-cpu",
			Class:           "interactive",
			SelectionPolicy: "per_model_compare",
			Traffic:         workload.TrafficConfig{Concurrency: 1},
			Tokens:          workload.TokenConfig{InputP50: 1024, InputP95: 4096, OutputP50: 256, OutputP95: 512, MaxContextLen: 8192},
			SLO:             workload.SLOConfig{ITLP95Ms: 250},
			Models:          []string{"meta-llama/Llama-3.1-8B-Instruct"},
		}},
	}
	res, err := Solve(SolveRequest{Fleet: fl, Workload: wl, Catalog: catalog.Default()})
	if err != nil {
		t.Fatalf("CPU-only local solve failed: %v", err)
	}
	if len(res.Recommendations) == 0 {
		t.Fatalf("expected feasible CPU-only recommendation, got pruned=%+v", res.PolicyEvaluation.CandidateAudit.Pruned)
	}
	rec := res.Recommendations[0]
	if rec.Placement.ExecutionMode != "cpu_only" || rec.Placement.TotalGPUsAllocated != 0 || rec.MaxContextLen != 8192 {
		t.Fatalf("unexpected CPU-only placement: %+v max_ctx=%d", rec.Placement, rec.MaxContextLen)
	}
	if !containsWarning(rec.Warnings, "CPU_ONLY_FALLBACK") {
		t.Fatalf("expected CPU_ONLY_FALLBACK warning, got %v", rec.Warnings)
	}
}

func TestStageBMultiPoolBacktrackingPreventsStarvation(t *testing.T) {
	// Scenario:
	// - pool-a (restricted-tier): 1x H200 SXM (8 GPUs) — cheaper or faster per workload.
	// - pool-b (restricted-tier): 1x L40S PCIe (4 GPUs) — cheaper/smaller.
	// Suppose pool-h200 has cheaper TCO for workload A (8B) and pool-l40s is slightly costlier for A,
	// while workload B (72B) can ONLY fit on H200 (fails memory on 4x48GB L40S without PP).
	// Wait: make H200 slightly cheaper per node here so greedy picks H200 for Workload A first,
	// leaving Workload B starved unless backtracking swaps Workload A to L40S!
	fl := &fleet.Fleet{
		Name:        "multi-pool-bt",
		Environment: "on_prem_airgapped",
		Pools: []fleet.NodePool{
			{
				ID:        "pool-h200",
				Zone:      "prod",
				Nodes:     1,
				GPU:       &fleet.GPUConfig{Vendor: "nvidia", Chip: "H200", FormFactor: "SXM", VRAMGB: 141, Count: 8},
				CPU:       fleet.CPUConfig{Cores: 128, RAMGB: 1024},
				IntraNode: &fleet.IntraNodeConfig{Type: "nvlink_nvswitch_gen4", DomainSize: 8},
			},
			{
				ID:        "pool-l40s",
				Zone:      "prod",
				Nodes:     1,
				GPU:       &fleet.GPUConfig{Vendor: "nvidia", Chip: "L40S", FormFactor: "PCIe", VRAMGB: 48, Count: 4},
				CPU:       fleet.CPUConfig{Cores: 64, RAMGB: 512},
				IntraNode: &fleet.IntraNodeConfig{Type: "pcie_gen4", DomainSize: 1},
			},
		},
	}
	ec := &economics.EconomicsSpec{
		Name:     "invert-price",
		Currency: "USD",
		HardwareCosts: []economics.HardwareCost{
			{PoolID: "pool-h200", PricingModel: "hourly_lease", Lease: &economics.LeasePricing{GPUHourlyRate: 0.20}},
			{PoolID: "pool-l40s", PricingModel: "hourly_lease", Lease: &economics.LeasePricing{GPUHourlyRate: 1.50}},
		},
		UtilizationScenarios: []float64{0.30},
	}
	wl := &workload.WorkloadSpec{
		Name: "two-workloads",
		Defaults: workload.Defaults{
			DeploymentSharing: "dedicated",
			SelectionPolicy:   "lowest_cost",
			Resilience:        workload.ResilienceConfig{AvailabilityTier: "none", TargetHeadroomPct: 10, MaxColdStartS: 120},
		},
		Profiles: []workload.Profile{
			{
				ID:      "small-fast",
				Class:   "interactive",
				Zone:    "prod",
				Traffic: workload.TrafficConfig{RPS: 2.0, Peak: 1.0},
				Tokens:  workload.TokenConfig{InputP50: 1024, InputP95: 2048, OutputP50: 128, OutputP95: 256, MaxContextLen: 4096},
				SLO:     workload.SLOConfig{TTFTP95Ms: 800, ITLP95Ms: 40},
				Models:  []string{"meta-llama/Llama-3.1-8B-Instruct"},
			},
			{
				ID:      "heavy-72b",
				Class:   "interactive",
				Zone:    "prod",
				Traffic: workload.TrafficConfig{RPS: 1.0, Peak: 1.0},
				Tokens:  workload.TokenConfig{InputP50: 2048, InputP95: 4096, OutputP50: 256, OutputP95: 512, MaxContextLen: 8192},
				SLO:     workload.SLOConfig{TTFTP95Ms: 800, ITLP95Ms: 35},
				Models:  []string{"Qwen/Qwen2.5-72B-Instruct"},
			},
		},
	}
	res, err := Solve(SolveRequest{Fleet: fl, Workload: wl, Economics: ec, Catalog: catalog.Default()})
	if err != nil {
		t.Fatalf("Solve failed: %v", err)
	}
	if !res.FleetAllocation.FitsInFleet {
		t.Fatalf("expected backtracking to pack small-fast onto pool-l40s and heavy-72b onto pool-h200, got %+v", res.FleetAllocation)
	}
	if res.Recommendations[0].Placement.PoolID != "pool-l40s" || res.Recommendations[1].Placement.PoolID != "pool-h200" {
		t.Fatalf("unexpected Stage B assignments: w0=%s w1=%s",
			res.Recommendations[0].Placement.PoolID, res.Recommendations[1].Placement.PoolID)
	}
}

func TestZoneSharedPackingVsRequireDedicatedMIGOrNode(t *testing.T) {
	fl := &fleet.Fleet{
		Name:        "shared-single-node",
		Environment: "on_prem_airgapped",
		Pools: []fleet.NodePool{{
			ID:        "pool-h200-1node",
			Zone:      "shared",
			Nodes:     1,
			GPU:       &fleet.GPUConfig{Vendor: "nvidia", Chip: "H200", FormFactor: "SXM", VRAMGB: 141, Count: 8},
			CPU:       fleet.CPUConfig{Cores: 128, RAMGB: 1024},
			IntraNode: &fleet.IntraNodeConfig{Type: "nvlink_nvswitch_gen4", DomainSize: 8},
		}},
	}
	mkWorkload := func(sharing string) *workload.WorkloadSpec {
		return &workload.WorkloadSpec{
			Name: "two-small",
			Defaults: workload.Defaults{
				DeploymentSharing: sharing,
				SelectionPolicy:   "lowest_cost",
				Resilience:        workload.ResilienceConfig{AvailabilityTier: "none", TargetHeadroomPct: 10, MaxColdStartS: 90},
			},
			Profiles: []workload.Profile{
				{
					ID: "w1", Class: "interactive", Zone: "shared",
					Traffic: workload.TrafficConfig{RPS: 2.0, Peak: 1.0},
					Tokens:  workload.TokenConfig{InputP50: 1024, InputP95: 2048, OutputP50: 128, OutputP95: 256, MaxContextLen: 4096},
					SLO:     workload.SLOConfig{TTFTP95Ms: 800, ITLP95Ms: 40},
					Models:  []string{"Qwen/Qwen2.5-Coder-7B-Instruct"},
				},
				{
					ID: "w2", Class: "interactive", Zone: "shared",
					Traffic: workload.TrafficConfig{RPS: 2.0, Peak: 1.0},
					Tokens:  workload.TokenConfig{InputP50: 1024, InputP95: 2048, OutputP50: 128, OutputP95: 256, MaxContextLen: 4096},
					SLO:     workload.SLOConfig{TTFTP95Ms: 800, ITLP95Ms: 40},
					Models:  []string{"meta-llama/Llama-3.1-8B-Instruct"},
				},
			},
		}
	}

	// 1. zone_shared allows two 1-GPU workloads to share 1x 8-GPU node -> FitsInFleet = true
	resShared, err := Solve(SolveRequest{Fleet: fl, Workload: mkWorkload("zone_shared"), Catalog: catalog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	if !resShared.FleetAllocation.FitsInFleet || resShared.FleetAllocation.Pools[0].NodesAllocated != 1 {
		t.Fatalf("expected zone_shared to fit both 1-GPU workloads on 1 node, got %+v", resShared.FleetAllocation)
	}

	// 2. policy RequireDedicatedMIGOrNode=true overrides non-MIG zone_shared -> 2 nodes needed -> FitsInFleet = false
	strictIso := &policy.GovernancePolicy{
		Name:      "strict-iso",
		Isolation: policy.IsolationSpec{RequireDedicatedMIGOrNode: true},
	}
	resStrict, err := Solve(SolveRequest{Fleet: fl, Workload: mkWorkload("zone_shared"), Policy: strictIso, Catalog: catalog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	if resStrict.FleetAllocation.FitsInFleet || resStrict.FleetAllocation.Pools[0].NodesAllocated != 2 {
		t.Fatalf("expected RequireDedicatedMIGOrNode to require 2 nodes, got %+v", resStrict.FleetAllocation)
	}
}

func TestMIGSlicePacking(t *testing.T) {
	fl := &fleet.Fleet{
		Name:        "mig-fleet",
		Environment: "on_prem_airgapped",
		Pools: []fleet.NodePool{{
			ID:        "pool-h200-mig",
			Zone:      "prod",
			Nodes:     1,
			GPU:       &fleet.GPUConfig{Vendor: "nvidia", Chip: "H200", FormFactor: "SXM", VRAMGB: 141, Count: 1, MIG: &fleet.MIGConfig{Mode: "fixed", Profiles: []string{"3g.71gb"}}},
			CPU:       fleet.CPUConfig{Cores: 32, RAMGB: 256},
			IntraNode: &fleet.IntraNodeConfig{Type: "pcie_gen4", DomainSize: 1},
		}},
	}
	wl := &workload.WorkloadSpec{
		Name: "mig-w",
		Defaults: workload.Defaults{
			SelectionPolicy: "lowest_cost",
			Resilience:      workload.ResilienceConfig{AvailabilityTier: "none", TargetHeadroomPct: 10, MaxColdStartS: 90},
		},
		Profiles: []workload.Profile{{
			ID: "mig-embed", Class: "interactive", Zone: "prod",
			Traffic: workload.TrafficConfig{RPS: 10.0, Peak: 1.5},
			Tokens:  workload.TokenConfig{InputP50: 1024, InputP95: 2048, OutputP50: 128, OutputP95: 256, MaxContextLen: 4096},
			SLO:     workload.SLOConfig{TTFTP95Ms: 800, ITLP95Ms: 50},
			Models:  []string{"Qwen/Qwen2.5-Coder-7B-Instruct"},
		}},
	}
	res, err := Solve(SolveRequest{Fleet: fl, Workload: wl, Catalog: catalog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	rec := res.Recommendations[0]
	if rec.Placement.MIGProfile != "3g.71gb" {
		t.Fatalf("expected MIGProfile 3g.71gb, got %+v", rec.Placement)
	}
}

func TestPrefixRoutingGuardrailAndDisaggPDCrossover(t *testing.T) {
	fl := &fleet.Fleet{
		Name:        "rdma-cluster",
		Environment: "on_prem_airgapped",
		Pools: []fleet.NodePool{{
			ID:        "pool-h200-rdma",
			Zone:      "prod",
			Nodes:     16,
			GPU:       &fleet.GPUConfig{Vendor: "nvidia", Chip: "H200", FormFactor: "SXM", VRAMGB: 141, Count: 8},
			CPU:       fleet.CPUConfig{Cores: 128, RAMGB: 1024},
			IntraNode: &fleet.IntraNodeConfig{Type: "nvlink_nvswitch_gen4", DomainSize: 8},
			InterNode: &fleet.InterNodeConfig{Type: "infiniband_ndr", NICs: 8, NICGbps: 400, RDMA: true},
		}},
	}
	// Long prompt (16384 P50) + high RPS pushes colocated u_pref > 0.25 and triggers disaggregated_pd!
	wl := &workload.WorkloadSpec{
		Name: "long-rag",
		Defaults: workload.Defaults{
			SelectionPolicy: "lowest_cost",
			Resilience:      workload.ResilienceConfig{AvailabilityTier: "none", TargetHeadroomPct: 10, MaxColdStartS: 120},
		},
		Profiles: []workload.Profile{
			{
				ID: "pd-heavy", Class: "interactive", Zone: "prod",
				Traffic: workload.TrafficConfig{RPS: 20.0, Peak: 1.5},
				Tokens:  workload.TokenConfig{InputP50: 16384, InputP95: 24576, OutputP50: 256, OutputP95: 512, MaxContextLen: 32768},
				Caching: workload.CachingConfig{PrefixHit: 0.40, IntraTenant: 1.0, Routing: "prefix_aware"},
				SLO:     workload.SLOConfig{TTFTP95Ms: 1200, ITLP95Ms: 35},
				Models:  []string{"Qwen/Qwen2.5-72B-Instruct"},
			},
		},
	}
	res, err := Solve(SolveRequest{Fleet: fl, Workload: wl, Catalog: catalog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	rec := res.Recommendations[0]
	if rec.Placement.ExecutionMode != "disaggregated_pd" || !containsWarning(rec.Warnings, "PD_CROSSOVER") {
		t.Fatalf("expected disaggregated_pd crossover on RDMA cluster, got mode=%s warnings=%v", rec.Placement.ExecutionMode, rec.Warnings)
	}
	if !containsWarning(rec.Warnings, "PREFIX_ROUTING_REQUIRED") {
		t.Fatalf("expected PREFIX_ROUTING_REQUIRED warning, got %v", rec.Warnings)
	}

	// Verify round_robin dilutes prefix cache hit rate and triggers ROUND_ROBIN_CACHE_DILUTION warning.
	wlRR := *wl
	wlRR.Profiles = []workload.Profile{wl.Profiles[0]}
	wlRR.Profiles[0].Tokens = workload.TokenConfig{InputP50: 4096, InputP95: 8192, OutputP50: 512, OutputP95: 1024, MaxContextLen: 16384}
	wlRR.Profiles[0].Caching.Routing = "round_robin"
	resRR, err := Solve(SolveRequest{Fleet: fl, Workload: &wlRR, Catalog: catalog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	if !containsWarning(resRR.Recommendations[0].Warnings, "ROUND_ROBIN_CACHE_DILUTION") {
		t.Fatalf("expected ROUND_ROBIN_CACHE_DILUTION warning, got %v", resRR.Recommendations[0].Warnings)
	}
}

func TestMultiNodePipelineParallelism(t *testing.T) {
	// 4 nodes of 4x 48GB L40S = 192GB/node -> BF16 72B (~145GB) won't fit comfortably with high KV on 1 node TP=4
	// or check candidateParallelisms produces PP=2 / PP=4 for multi-node discrete clusters.
	pars := candidateParallelisms(4, 4, false, false)
	foundPP2 := false
	for _, p := range pars {
		if p.TP == 4 && p.PP == 2 {
			foundPP2 = true
		}
	}
	if !foundPP2 {
		t.Fatalf("expected candidateParallelisms to emit TP=4 PP=2 for 4x4 multi-node cluster, got %+v", pars)
	}
}

func TestDAGChainRAMBoundsAndInfeasibleStageFailsSLO(t *testing.T) {
	fl := &fleet.Fleet{
		Name:        "dag-edge",
		Environment: "on_prem_airgapped",
		Pools: []fleet.NodePool{
			{
				ID:    "pool-cpu",
				Zone:  "prod",
				Nodes: 4,
				CPU:   fleet.CPUConfig{Cores: 64, RAMGB: 32}, // small RAM per node (32 GB)
			},
			{
				ID:        "pool-small-gpu",
				Zone:      "prod",
				Nodes:     1,
				GPU:       &fleet.GPUConfig{Vendor: "nvidia", Chip: "RTX-4090", FormFactor: "PCIe", VRAMGB: 24, Count: 1},
				CPU:       fleet.CPUConfig{Cores: 32, RAMGB: 128},
				IntraNode: &fleet.IntraNodeConfig{Type: "pcie_gen4", DomainSize: 1},
			},
		},
	}
	wl := &workload.WorkloadSpec{
		Name: "infeasible-chain",
		Chains: []workload.Chain{{
			ID:                  "rag",
			Zone:                "prod",
			EntryArrivalRateRPS: 200.0,
			EndToEndSLOMs:       5000,
			Resilience:          &workload.ResilienceConfig{AvailabilityTier: "none", MaxColdStartS: 90},
			Stages: []workload.ChainStage{
				{
					ID: "parser", Type: "cpu_logic", DependsOn: []string{}, FanoutMultiplier: 1.0,
					CPUCoresPerReplica: 1, RAMGBPerReplica: 16.0, EstimatedLatencyP95Ms: 10, ReplicaRPSCapacity: 50,
				},
				{
					ID: "too-big-llm", Type: "model_llm", DependsOn: []string{"parser"}, FanoutMultiplier: 1.0,
					Models: []string{"Qwen/Qwen2.5-72B-Instruct"},
					Tokens: &workload.TokenConfig{InputP50: 4096, InputP95: 8192, OutputP50: 256, OutputP95: 512, MaxContextLen: 16384},
					SLO:    workload.SLOConfig{BudgetP95Ms: 1000},
				},
			},
		}},
	}
	res, err := Solve(SolveRequest{Fleet: fl, Workload: wl, Catalog: catalog.Default(), Now: time.Now().UTC()})
	if err != nil {
		t.Fatalf("Solve failed: %v", err)
	}
	ch := res.ChainRecommendations[0]
	// cpu_logic: 200/50 = 4 replicas * 16 GB RAM = 64 GB -> needs 2 nodes by RAM even though only 4 CPU cores!
	if ch.Stages[0].NodesAllocated != 2 {
		t.Fatalf("expected RAM-bound cpu_logic to allocate 2 nodes, got %+v", ch.Stages[0])
	}
	// too-big-llm: 72B cannot fit on 1x 24GB RTX-4090 -> must mark STAGE_INFEASIBLE and FitsSLO=false (never silently nodes=1)!
	if ch.Stages[1].InfeasibleReason != "STAGE_INFEASIBLE" || ch.Stages[1].NodesAllocated != 0 || ch.FitsSLO {
		t.Fatalf("expected STAGE_INFEASIBLE and FitsSLO=false, got stage=%+v fits_slo=%v", ch.Stages[1], ch.FitsSLO)
	}
}

func containsWarning(ws []string, target string) bool {
	for _, w := range ws {
		if w == target {
			return true
		}
	}
	return false
}
