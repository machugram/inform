package solver

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/machugram/inform/pkg/catalog"
	"github.com/machugram/inform/pkg/economics"
	"github.com/machugram/inform/pkg/fleet"
	"github.com/machugram/inform/pkg/policy"
	"github.com/machugram/inform/pkg/project"
	"github.com/machugram/inform/pkg/workload"
)

func loadSovereignReq(t *testing.T) SolveRequest {
	t.Helper()
	projPath := filepath.Join("..", "..", "examples", "sovereign-regulated", "inform.yaml")
	proj, err := project.Load(projPath)
	if err != nil {
		t.Fatalf("load project: %v", err)
	}
	flBytes, err := os.ReadFile(proj.Fleet)
	if err != nil {
		t.Fatal(err)
	}
	fl, err := fleet.ParseYAML(flBytes)
	if err != nil {
		t.Fatal(err)
	}
	wlBytes, err := os.ReadFile(proj.Workload)
	if err != nil {
		t.Fatal(err)
	}
	wl, err := workload.ParseYAML(wlBytes)
	if err != nil {
		t.Fatal(err)
	}
	polBytes, err := os.ReadFile(proj.Policy)
	if err != nil {
		t.Fatal(err)
	}
	pol, err := policy.ParseYAML(polBytes)
	if err != nil {
		t.Fatal(err)
	}
	wvBytes, err := os.ReadFile(proj.Waivers)
	if err != nil {
		t.Fatal(err)
	}
	wv, err := policy.ParseWaiversYAML(wvBytes)
	if err != nil {
		t.Fatal(err)
	}
	ecBytes, err := os.ReadFile(proj.Economics)
	if err != nil {
		t.Fatal(err)
	}
	ec, err := economics.ParseYAML(ecBytes)
	if err != nil {
		t.Fatal(err)
	}
	cat := catalog.Default()
	if proj.Catalog.ModelsOverlay != "" {
		extra, err := catalog.LoadModelCards(proj.Catalog.ModelsOverlay)
		if err != nil {
			t.Fatal(err)
		}
		cat.MergeModels(extra)
	}
	return SolveRequest{
		Fleet:     fl,
		Workload:  wl,
		Policy:    pol,
		Waivers:   wv,
		Economics: ec,
		Catalog:   cat,
		Now:       time.Date(2026, 12, 9, 13, 5, 0, 0, time.UTC),
	}
}

func TestSolveSovereignRegulatedReconcilesRFC58(t *testing.T) {
	req := loadSovereignReq(t)
	res, err := Solve(req)
	if err != nil {
		t.Fatalf("Solve failed: %v", err)
	}
	if res.PolicyEvaluation.SelectedPlanStatus != "PASS" || res.PolicyEvaluation.SelectedWaiverCount != 0 {
		t.Fatalf("unexpected policy evaluation: %+v", res.PolicyEvaluation)
	}
	// Restricted H200 pool (6 nodes) fits analyst-copilot (2) + policy-agent-swarm (3) = 5 nodes!
	for _, ps := range res.FleetAllocation.Pools {
		if ps.PoolID == "pool-h200-restricted" && (ps.NodesAllocated != 5 || ps.NodesFree != 1) {
			t.Fatalf("expected pool-h200-restricted 5 allocated / 1 free, got %+v", ps)
		}
	}

	var copilot *Recommendation
	for i := range res.Recommendations {
		if res.Recommendations[i].WorkloadID == "analyst-copilot" {
			copilot = &res.Recommendations[i]
			break
		}
	}
	if copilot == nil {
		t.Fatal("analyst-copilot recommendation missing")
	}
	if copilot.SelectedModel.ID != "Qwen/Qwen2.5-72B-Instruct" {
		t.Fatalf("expected Qwen-72B, got %s", copilot.SelectedModel.ID)
	}
	if copilot.Placement.NodesAllocated != 2 || copilot.Placement.TotalGPUsAllocated != 16 {
		t.Fatalf("expected 2 nodes / 16 GPUs, got %+v", copilot.Placement)
	}
	if copilot.EconomicsUSD == nil {
		t.Fatal("expected economics_usd")
	}
	if math.Abs(copilot.EconomicsUSD.MonthlyNodeCost-14443.63) > 0.05 || math.Abs(copilot.EconomicsUSD.MonthlyTotalFleetCost-28887.25) > 0.10 {
		t.Fatalf("unexpected TCO: %+v", copilot.EconomicsUSD)
	}

	// Verify exact RFC-0001 §5.8 TP=2 worked math directly via scorePlacement.
	h200Pool := &req.Fleet.Pools[0]
	accel, _ := h200Pool.ResolveAcceleratorSpecs(req.Catalog)
	qwen72, _ := req.Catalog.GetModel("Qwen/Qwen2.5-72B-Instruct")
	sglang := req.Catalog.Engines[0]
	var prof *workload.Profile
	for i := range req.Workload.Profiles {
		if req.Workload.Profiles[i].ID == "analyst-copilot" {
			prof = &req.Workload.Profiles[i]
		}
	}
	tp2Rec, pruneReason, ok := scorePlacement(req, h200Pool, accel, qwen72, prof,
		req.Workload.EffectiveResilience(prof.Resilience, false),
		sglang, "fp8", "fp8", Parallelism{TP: 2, PP: 1, EP: 1, DPAttn: 1},
		"uncalibrated", DefaultMultipliers(), "PASS", false, false)
	if !ok {
		t.Fatalf("expected TP=2 placement to be feasible, prune=%s", pruneReason)
	}
	if math.Abs(tp2Rec.MemoryPerGPU.Weights-37.08) > 0.02 || math.Abs(tp2Rec.MemoryPerGPU.KVCachePool-84.32) > 0.05 || tp2Rec.MemoryPerGPU.MaxConcurrentSeqsP95 != 80 {
		t.Fatalf("unexpected TP=2 memory breakdown: %+v", tp2Rec.MemoryPerGPU)
	}
	if tp2Rec.Placement.ReplicasActive != 4 || tp2Rec.Placement.ReplicasHATotal != 8 || tp2Rec.Placement.NodesAllocated != 2 {
		t.Fatalf("unexpected TP=2 replicas: %+v", tp2Rec.Placement)
	}
	if tp2Rec.EconomicsUSD.BreakevenUtilizationByBase["sovereign-managed-api-70b"] < 0.22 || tp2Rec.EconomicsUSD.BreakevenUtilizationByBase["sovereign-managed-api-70b"] > 0.27 {
		t.Fatalf("unexpected TP=2 breakeven: %+v", tp2Rec.EconomicsUSD.BreakevenUtilizationByBase)
	}
}

func TestJointFleetOversubscriptionDetected(t *testing.T) {
	req := loadSovereignReq(t)
	// Shrink pool-h200-restricted from 6 nodes down to 4 nodes (2+2) -> must fail joint bin-packing!
	req.Fleet.Pools[0].NodesByDomain["dc-eu-az1"] = 2
	req.Fleet.Pools[0].NodesByDomain["dc-eu-az2"] = 2

	res, err := Solve(req)
	if err != nil {
		t.Fatalf("Solve failed: %v", err)
	}
	if res.FleetAllocation.FitsInFleet {
		t.Fatalf("expected FitsInFleet=false on 4-node pool, got %+v", res.FleetAllocation)
	}
	if res.FleetAllocation.ErrorCode != "FLEET_CAPACITY_EXCEEDED" || len(res.FleetAllocation.Deficits) == 0 {
		t.Fatalf("expected FLEET_CAPACITY_EXCEEDED deficit, got %+v", res.FleetAllocation)
	}
}

func TestMoEOverlappingParallelismAndLocalWorkstation(t *testing.T) {
	flBytes, err := os.ReadFile(filepath.Join("..", "..", "examples", "local-workstation", "fleet.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	wlBytes, err := os.ReadFile(filepath.Join("..", "..", "examples", "local-workstation", "workload.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	fl, err := fleet.ParseYAML(flBytes)
	if err != nil {
		t.Fatal(err)
	}
	wl, err := workload.ParseYAML(wlBytes)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Solve(SolveRequest{Fleet: fl, Workload: wl, Catalog: catalog.Default()})
	if err != nil {
		t.Fatalf("local solve failed: %v", err)
	}
	if len(res.Recommendations) != 3 {
		t.Fatalf("expected 3 per_model_compare recommendations, got %d", len(res.Recommendations))
	}

	// Verify overlapping MoE parallelism: TP=8, EP=8 => GPUsPerReplica == 8 (not 64)
	pars := candidateParallelisms(8, 2, true, false)
	found8 := false
	for _, p := range pars {
		if p.TP == 8 && p.EP == 8 && p.DPAttn*p.TP*p.PP == 8 {
			found8 = true
		}
	}
	if !found8 {
		t.Fatalf("expected overlapping MoE TP=8 EP=8 G_rep=8, got %+v", pars)
	}
}

func TestLocalUnifiedSwapCliffPruned(t *testing.T) {
	// 18 GB unified host cannot safely fit 32B @ 32k — must prune with UNIFIED_SWAP_CLIFF.
	fl := &fleet.Fleet{
		Name:        "tiny-mac",
		Environment: "local_workstation",
		Pools: []fleet.NodePool{{
			ID:    "local-host",
			Nodes: 1,
			GPU: &fleet.GPUConfig{
				Vendor:             "apple",
				Chip:               "M3-Pro",
				MemoryArchitecture: "unified",
				VRAMGB:             18,
				Count:              1,
			},
			CPU: fleet.CPUConfig{Cores: 11, RAMGB: 18},
		}},
	}
	wl := &workload.WorkloadSpec{
		Name: "local",
		Profiles: []workload.Profile{{
			ID:              "local-interactive",
			Class:           "interactive",
			SelectionPolicy: "per_model_compare",
			Traffic:         workload.TrafficConfig{Concurrency: 1},
			Tokens: workload.TokenConfig{
				InputP50: 4096, InputP95: 24576, OutputP50: 512, OutputP95: 1024, MaxContextLen: 32768,
			},
			SLO:    workload.SLOConfig{ITLP95Ms: 80},
			Models: []string{"Qwen/Qwen2.5-32B-Instruct", "Qwen/Qwen2.5-Coder-7B-Instruct"},
		}},
	}
	res, err := Solve(SolveRequest{Fleet: fl, Workload: wl, Catalog: catalog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	foundSwap := false
	for _, p := range res.PolicyEvaluation.CandidateAudit.Pruned {
		if p.ModelID == "Qwen/Qwen2.5-32B-Instruct" && p.Reason == "UNIFIED_SWAP_CLIFF" {
			foundSwap = true
		}
	}
	if !foundSwap {
		t.Fatalf("expected UNIFIED_SWAP_CLIFF prune for 32B on 18GB, got pruned=%+v feasible=%d",
			res.PolicyEvaluation.CandidateAudit.Pruned, len(res.Recommendations))
	}
}

func TestMoELocalExpertOffload(t *testing.T) {
	// RTX 4090 (24 GB) + 64 GB DDR5 running Mixtral-8x7B @ Q4_K_M (~27 GB): pins shared layers/KV on GPU and offloads experts.
	fl := &fleet.Fleet{
		Name:        "rtx-4090-workstation",
		Environment: "local_workstation",
		Pools: []fleet.NodePool{{
			ID:    "local-4090",
			Nodes: 1,
			GPU:   &fleet.GPUConfig{Vendor: "nvidia", Chip: "RTX-4090", FormFactor: "PCIe", MemoryArchitecture: "discrete", VRAMGB: 24, Count: 1},
			CPU:   fleet.CPUConfig{Cores: 16, RAMGB: 64, RAMBandwidthGBs: 80},
		}},
	}
	wl := &workload.WorkloadSpec{
		Name: "local-moe",
		Profiles: []workload.Profile{{
			ID:              "mixtral-local",
			Class:           "interactive",
			SelectionPolicy: "per_model_compare",
			Traffic:         workload.TrafficConfig{Concurrency: 1},
			Tokens:          workload.TokenConfig{InputP50: 4096, InputP95: 8192, OutputP50: 512, OutputP95: 1024, MaxContextLen: 16384},
			SLO:             workload.SLOConfig{ITLP95Ms: 250},
			Models:          []string{"mistralai/Mixtral-8x7B-Instruct-v0.1"},
		}},
	}
	res, err := Solve(SolveRequest{Fleet: fl, Workload: wl, Catalog: catalog.Default()})
	if err != nil {
		t.Fatalf("Solve failed: %v", err)
	}
	if len(res.Recommendations) == 0 {
		t.Fatalf("expected MoE expert offload recommendation, got pruned=%+v", res.PolicyEvaluation.CandidateAudit.Pruned)
	}
	rec := res.Recommendations[0]
	if rec.Placement.ExecutionMode != "moe_expert_offload" {
		t.Fatalf("expected execution_mode=moe_expert_offload, got %q", rec.Placement.ExecutionMode)
	}
	hasMoEWarn := false
	for _, w := range rec.Warnings {
		if w == "MOE_EXPERT_OFFLOAD" {
			hasMoEWarn = true
		}
	}
	if !hasMoEWarn {
		t.Fatalf("expected MOE_EXPERT_OFFLOAD warning, got %v", rec.Warnings)
	}
}

func TestMoERailInterNodeEPAndImbalance(t *testing.T) {
	cat := catalog.Default()
	dsv3, _ := cat.GetModel("deepseek-ai/DeepSeek-V3")
	sglang := cat.Engines[0]
	prof := &workload.Profile{
		ID: "dsv3-test", Class: "interactive", Zone: "restricted-tier",
		Traffic: workload.TrafficConfig{RPS: 2.0, Peak: 1.0},
		Tokens:  workload.TokenConfig{InputP50: 4096, InputP95: 8192, OutputP50: 512, OutputP95: 1024, MaxContextLen: 32768},
		SLO:     workload.SLOConfig{TTFTP95Ms: 5000, ITLP95Ms: 120},
		Models:  []string{dsv3.ID},
	}
	resCfg := workload.ResilienceConfig{AvailabilityTier: "none", TargetHeadroomPct: 20, MaxColdStartS: 120, KVSizingQuantile: "p95"}

	mkPool := func(nics int) *fleet.NodePool {
		p := &fleet.NodePool{
			ID: "h200-2n", Zone: "restricted-tier", Nodes: 2,
			GPU:       &fleet.GPUConfig{Vendor: "nvidia", Chip: "H200", FormFactor: "SXM", MemoryArchitecture: "discrete", VRAMGB: 141, Count: 8},
			CPU:       fleet.CPUConfig{Cores: 128, RAMGB: 2048},
			IntraNode: &fleet.IntraNodeConfig{Type: "nvlink_nvswitch_gen4", DomainSize: 8},
			InterNode: &fleet.InterNodeConfig{Type: "infiniband_ndr", NICs: nics, NICGbps: 400, RDMA: true},
		}
		return p
	}
	pool8 := mkPool(8)
	pool1 := mkPool(1)
	accel, _ := pool8.ResolveAcceleratorSpecs(cat)
	req := SolveRequest{Catalog: cat}
	par := Parallelism{TP: 1, PP: 1, EP: 16, DPAttn: 16}

	rec8, rsn8, ok8 := scorePlacement(req, pool8, accel, dsv3, prof, resCfg, sglang, "fp8", "fp8", par, "uncalibrated", DefaultMultipliers(), "PASS", false, false)
	rec1, rsn1, ok1 := scorePlacement(req, pool1, accel, dsv3, prof, resCfg, sglang, "fp8", "fp8", par, "uncalibrated", DefaultMultipliers(), "PASS", false, false)
	if !ok8 || !ok1 {
		t.Fatalf("expected 16-GPU EP DeepSeek-V3 placements to succeed: ok8=%v (%s) ok1=%v (%s)", ok8, rsn8, ok1, rsn1)
	}
	if rec8.PerformanceEstimate.TTFTP95Ms >= rec1.PerformanceEstimate.TTFTP95Ms {
		t.Fatalf("expected 8-NIC IB (%v ms TTFT) faster than 1-NIC (%v ms)", rec8.PerformanceEstimate.TTFTP95Ms, rec1.PerformanceEstimate.TTFTP95Ms)
	}
	hasCliff := false
	for _, w := range rec8.Warnings {
		if w == "TOPOLOGY_CLIFF" {
			hasCliff = true
		}
	}
	if !hasCliff {
		t.Fatalf("expected TOPOLOGY_CLIFF when EP=16 > intra_node.domain_size=8, got %v", rec8.Warnings)
	}
}

func TestMoELargePodNVL72Parallelism(t *testing.T) {
	pars72 := candidateParallelisms(72, 1, true, false)
	foundEP72 := false
	for _, p := range pars72 {
		if p.EP == 72 && p.DPAttn*p.TP*p.PP == 72 {
			foundEP72 = true
		}
	}
	if !foundEP72 {
		t.Fatalf("expected overlapping EP=72 G_rep=72 on GB200 NVL72, got %+v", pars72)
	}

	pars64 := candidateParallelisms(8, 8, true, false)
	foundEP64 := false
	for _, p := range pars64 {
		if p.EP == 64 && p.DPAttn*p.TP*p.PP == 64 {
			foundEP64 = true
		}
	}
	if !foundEP64 {
		t.Fatalf("expected overlapping EP=64 G_rep=64 on 8x8 cluster, got %+v", pars64)
	}
}

func BenchmarkSolveSovereignRegulated(b *testing.B) {
	proj, err := project.Load(filepath.Join("..", "..", "examples", "sovereign-regulated", "inform.yaml"))
	if err != nil {
		b.Fatal(err)
	}
	flBytes, _ := os.ReadFile(proj.Fleet)
	wlBytes, _ := os.ReadFile(proj.Workload)
	polBytes, _ := os.ReadFile(proj.Policy)
	ecBytes, _ := os.ReadFile(proj.Economics)
	fl, _ := fleet.ParseYAML(flBytes)
	wl, _ := workload.ParseYAML(wlBytes)
	pol, _ := policy.ParseYAML(polBytes)
	ec, _ := economics.ParseYAML(ecBytes)
	cat := catalog.Default()
	now := time.Date(2026, 12, 9, 13, 5, 0, 0, time.UTC)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Solve(SolveRequest{
			Fleet: fl, Workload: wl, Policy: pol, Economics: ec, Catalog: cat, Now: now,
		}); err != nil {
			b.Fatal(err)
		}
	}
}
