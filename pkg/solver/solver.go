// Package solver implements the RFC-0001 v1.2 analytical memory, hybrid offload,
// roofline/collective, P/D disaggregation, HA/DR, DAG critical-path, and joint
// multi-workload fleet bin-packing solver.
package solver

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/machugram/inform/pkg/catalog"
	"github.com/machugram/inform/pkg/economics"
	"github.com/machugram/inform/pkg/fleet"
	"github.com/machugram/inform/pkg/policy"
	"github.com/machugram/inform/pkg/workload"
)

const (
	etaComp             = 0.72
	etaMem              = 0.80
	etaRDMA             = 0.85
	etaCPU              = 0.75
	pagedFragPhi        = 1.04
	defaultDiscreteUtil = 0.90
	defaultUnifiedUtil  = 0.80
	uncalibratedBandPct = 18.0
	secondsPerMonth     = 2.628e6
)

// CalibMultipliers holds fitted hardware/engine roofline multipliers.
type CalibMultipliers struct {
	Comp float64 `json:"comp"`
	Mem  float64 `json:"mem"`
	Comm float64 `json:"comm"`
	Ovh  float64 `json:"ovh"`
	Band float64 `json:"band_pct"`
}

func DefaultMultipliers() CalibMultipliers {
	return CalibMultipliers{Comp: 1.0, Mem: 1.0, Comm: 1.0, Ovh: 1.0, Band: uncalibratedBandPct}
}

// SolveRequest bundles all planner inputs.
type SolveRequest struct {
	Fleet       *fleet.Fleet
	Workload    *workload.WorkloadSpec
	Policy      *policy.GovernancePolicy
	Waivers     *policy.PolicyWaiverSet
	Economics   *economics.EconomicsSpec
	Catalog     *catalog.Catalog
	Calibration map[string]CalibMultipliers // keyed by "chip|engine|arch"
	Now         time.Time
}

// PlanResult captures policy audit, joint fleet allocation, and recommendations.
type PlanResult struct {
	PolicyEvaluation     PolicyEvaluation       `json:"policy_evaluation"`
	FleetAllocation      FleetAllocationSummary `json:"fleet_allocation_summary"`
	Recommendations      []Recommendation       `json:"recommendations"`
	ChainRecommendations []ChainRecommendation  `json:"chain_recommendations,omitempty"`
}

type PolicyEvaluation struct {
	SelectedPlanStatus  string         `json:"selected_plan_status"`
	SelectedWaiverCount int            `json:"selected_waiver_count"`
	CandidateAudit      CandidateAudit `json:"candidate_audit"`
}

type CandidateAudit struct {
	Blocked        []AuditEntry  `json:"blocked"`
	WaiverRequired []AuditEntry  `json:"waiver_required"`
	Pruned         []PrunedEntry `json:"pruned,omitempty"`
}

type AuditEntry struct {
	WorkloadID string          `json:"workload_id"`
	ModelID    string          `json:"model_id"`
	Status     string          `json:"status"`
	Reasons    []policy.Reason `json:"reasons"`
}

// PrunedEntry records a model/config rejected by physics (memory, swap cliff, context).
type PrunedEntry struct {
	WorkloadID  string  `json:"workload_id"`
	ModelID     string  `json:"model_id"`
	Reason      string  `json:"reason"` // UNIFIED_SWAP_CLIFF | MEMORY_INFEASIBLE | CONTEXT_TOO_SHORT | ...
	Detail      string  `json:"detail,omitempty"`
	NeededGB    float64 `json:"needed_gb,omitempty"`
	UsableGB    float64 `json:"usable_gb,omitempty"`
	Remediation string  `json:"remediation,omitempty"`
}

type FleetAllocationSummary struct {
	FitsInFleet bool          `json:"fits_in_fleet"`
	ErrorCode   string        `json:"error_code,omitempty"`
	Deficits    []PoolDeficit `json:"deficits,omitempty"`
	Pools       []PoolSummary `json:"pools"`
}

type PoolDeficit struct {
	PoolID      string `json:"pool_id"`
	NodesNeeded int    `json:"nodes_needed"`
	NodesTotal  int    `json:"nodes_total"`
	NodesShort  int    `json:"nodes_short"`
	GPUsShort   int    `json:"gpus_short"`
}

type PoolSummary struct {
	PoolID            string   `json:"pool_id"`
	IsolationZone     string   `json:"isolation_zone,omitempty"`
	NodesTotal        int      `json:"nodes_total"`
	NodesAllocated    int      `json:"nodes_allocated"`
	NodesFree         int      `json:"nodes_free"`
	GPUsAllocated     int      `json:"gpus_allocated"`
	GPUsStranded      int      `json:"gpus_stranded"`
	AssignedWorkloads []string `json:"assigned_workloads"`
}

type Recommendation struct {
	WorkloadID          string               `json:"workload_id"`
	MaxContextLen       int                  `json:"max_context_len,omitempty"`
	SelectedModel       SelectedModel        `json:"selected_model"`
	Placement           Placement            `json:"placement"`
	MemoryPerGPU        MemoryPerGPU         `json:"memory_per_gpu_gb"`
	PerformanceEstimate PerformanceEstimate  `json:"performance_estimate"`
	Intervals90Pct      *PredictionIntervals `json:"intervals_90pct,omitempty"`
	EconomicsUSD        *EconomicsSummary    `json:"economics_usd,omitempty"`
	Warnings            []string             `json:"warnings,omitempty"`
	PolicyStatus        string               `json:"-"`
	WaiverUsed          bool                 `json:"-"`
	SLOMet              bool                 `json:"-"`
}

type SelectedModel struct {
	ID           string `json:"id"`
	LicenseSPDX  string `json:"license_spdx"`
	WeightsSHA   string `json:"weights_sha256"`
	Quantization string `json:"quantization"`
	KVCacheDtype string `json:"kv_cache_dtype"`
}

type Parallelism struct {
	TP     int `json:"tp"`
	PP     int `json:"pp"`
	EP     int `json:"ep"`
	DPAttn int `json:"dp"`
}

type Placement struct {
	PoolID             string      `json:"pool_id"`
	IsolationZone      string      `json:"isolation_zone,omitempty"`
	Engine             string      `json:"engine"`
	ExecutionMode      string      `json:"execution_mode"` // colocated | disaggregated_pd | hybrid_offload | moe_expert_offload | cpu_only
	MIGProfile         string      `json:"mig_profile,omitempty"`
	Parallelism        Parallelism `json:"parallelism"`
	GPUsPerReplica     int         `json:"gpus_per_replica"`
	GPUOffloadRatio    float64     `json:"gpu_offload_ratio,omitempty"`
	ReplicasActive     int         `json:"replicas_active"`
	PrefillReplicas    int         `json:"prefill_replicas,omitempty"`
	DecodeReplicas     int         `json:"decode_replicas,omitempty"`
	ReplicasHATotal    int         `json:"replicas_ha_total"`
	NodesAllocated     int         `json:"nodes_allocated"`
	TotalGPUsAllocated int         `json:"total_gpus_allocated"`
	StrandedGPUsInPool int         `json:"stranded_gpus_in_pool"`
}

type MemoryPerGPU struct {
	UsableVRAM           float64 `json:"usable_vram"`
	Weights              float64 `json:"weights"`
	Activations          float64 `json:"activations"`
	RuntimeOverhead      float64 `json:"runtime_overhead"`
	KVCachePool          float64 `json:"kv_cache_pool"`
	MaxConcurrentSeqsP95 int     `json:"max_concurrent_seqs_p95"`
	TargetBatchSize      int     `json:"target_batch_size"`
}

type PerformanceEstimate struct {
	CalibrationStatus     string  `json:"calibration_status"`
	ConfidenceBandPct     float64 `json:"confidence_band_pct"`
	TTFTP50Ms             float64 `json:"ttft_p50_ms"`
	TTFTP95Ms             float64 `json:"ttft_p95_ms"`
	ITLP95Ms              float64 `json:"itl_p95_ms"`
	ReplicaDecodeTokS     float64 `json:"replica_decode_tok_s"`
	FleetActiveDecodeTokS float64 `json:"fleet_active_decode_tok_s"`
	ColdStartS            float64 `json:"cold_start_s"`
}

type PredictionIntervals struct {
	DecodeTokS [2]float64 `json:"decode_tok_s"`
	PeakMemGB  [2]float64 `json:"peak_mem_gb"`
}

type EconomicsSummary struct {
	MonthlyNodeCost             float64            `json:"monthly_node_cost"`
	MonthlyTotalFleetCost       float64            `json:"monthly_total_fleet_cost"`
	EffectiveCostPer1MTokensByU map[string]float64 `json:"effective_cost_per_1m_tokens_by_util"`
	BreakevenUtilizationByBase  map[string]float64 `json:"breakeven_utilization_by_baseline,omitempty"`
}

// BytesPerParam returns weight bytes per parameter for supported quantization formats.
func BytesPerParam(fmtName string) (float64, bool) {
	switch fmtName {
	case "bf16", "fp16":
		return 2.00, true
	case "fp8":
		return 1.02, true
	case "gguf_q8_0", "mlx_8bit":
		return 1.06, true
	case "gguf_q6_k":
		return 0.82, true
	case "gguf_q5_k_m":
		return 0.71, true
	case "gguf_q4_k_m":
		return 0.58, true
	case "nvfp4", "mlx_4bit":
		return 0.56, true
	case "awq_int4", "gptq_int4":
		return 0.54, true
	case "gguf_q2_k":
		return 0.34, true
	default:
		return 0, false
	}
}

func kvBytesPerParam(dtype string) float64 {
	switch dtype {
	case "fp8", "int8":
		return 1.0
	default:
		return 2.0
	}
}

// Solve runs Stage A per-workload search and Stage B joint fleet bin-packing.
func Solve(req SolveRequest) (*PlanResult, error) {
	if req.Fleet == nil || req.Workload == nil {
		return nil, fmt.Errorf("fleet and workload are required")
	}
	if req.Catalog == nil {
		req.Catalog = catalog.Default()
	}
	if req.Now.IsZero() {
		req.Now = time.Now().UTC()
	}

	isLocal := req.Fleet.Environment == "local_workstation"
	audit := CandidateAudit{
		Blocked:        []AuditEntry{},
		WaiverRequired: []AuditEntry{},
		Pruned:         []PrunedEntry{},
	}
	seenAudit := make(map[string]bool)
	seenPrune := make(map[string]bool)

	type candidateSet struct {
		profile    workload.Profile
		candidates []Recommendation
	}
	var allSets []candidateSet

	for _, prof := range req.Workload.Profiles {
		resCfg := req.Workload.EffectiveResilience(prof.Resilience, isLocal)
		selPolicy := req.Workload.EffectiveSelectionPolicy(&prof)

		var feasible []Recommendation
		var waiverFeasible []Recommendation

		for _, pool := range req.Fleet.Pools {
			if !isLocal && prof.Zone != "" && pool.Zone != prof.Zone {
				continue
			}
			var accelSpec *catalog.AcceleratorSpec
			var err error
			if pool.GPU != nil {
				accelSpec, err = pool.ResolveAcceleratorSpecs(req.Catalog)
				if err != nil {
					return nil, fmt.Errorf("pool %s: %w", pool.ID, err)
				}
			} else if pool.CPU.RAMGB <= 0 {
				continue
			}

			for _, modelID := range prof.Models {
				modelSpec, ok := req.Catalog.GetModel(modelID)
				if !ok {
					continue
				}
				if modelSpec.MaxPositionEmbeddings < prof.Tokens.MaxContextLen {
					pkey := prof.ID + "|" + modelID + "|CONTEXT_TOO_SHORT"
					if !seenPrune[pkey] {
						seenPrune[pkey] = true
						audit.Pruned = append(audit.Pruned, PrunedEntry{
							WorkloadID: prof.ID,
							ModelID:    modelID,
							Reason:     "CONTEXT_TOO_SHORT",
							Detail:     fmt.Sprintf("max_position_embeddings=%d < max_context_len=%d", modelSpec.MaxPositionEmbeddings, prof.Tokens.MaxContextLen),
						})
					}
					continue
				}
				if !hasCapabilities(modelSpec.Capabilities, prof.CapabilitiesRequired) {
					continue
				}

				var cands []Recommendation
				var blockedEntries, waiverEntries []AuditEntry
				var prunedEntries []PrunedEntry
				if pool.GPU != nil {
					cands, blockedEntries, waiverEntries, prunedEntries = evaluatePoolModel(
						req, &pool, accelSpec, modelSpec, &prof, resCfg, isLocal,
					)
				} else {
					cands, blockedEntries, waiverEntries, prunedEntries = evaluateCPUOnlyPoolModel(
						req, &pool, modelSpec, &prof, resCfg, isLocal,
					)
				}
				for _, be := range blockedEntries {
					key := be.WorkloadID + "|" + be.ModelID + "|" + be.Status
					if !seenAudit[key] {
						seenAudit[key] = true
						audit.Blocked = append(audit.Blocked, be)
					}
				}
				for _, we := range waiverEntries {
					key := we.WorkloadID + "|" + we.ModelID + "|" + we.Status
					if !seenAudit[key] {
						seenAudit[key] = true
						audit.WaiverRequired = append(audit.WaiverRequired, we)
					}
				}
				for _, pe := range prunedEntries {
					key := pe.WorkloadID + "|" + pe.ModelID + "|" + pe.Reason
					if !seenPrune[key] {
						seenPrune[key] = true
						audit.Pruned = append(audit.Pruned, pe)
					}
				}
				for _, c := range cands {
					if c.PolicyStatus == "PASS" {
						feasible = append(feasible, c)
					} else if c.PolicyStatus == "WAIVER_REQUIRED" {
						waiverFeasible = append(waiverFeasible, c)
					}
				}
			}
		}

		// Sort PASS candidates; fall back to WAIVER_REQUIRED only if no clean PASS exists.
		chosenPool := feasible
		if len(chosenPool) == 0 {
			chosenPool = waiverFeasible
		}
		sortRecommendations(chosenPool, req.Catalog, req.Economics != nil)

		if selPolicy == "per_model_compare" {
			picked := pickBestPerModel(chosenPool)
			allSets = append(allSets, candidateSet{profile: prof, candidates: picked})
		} else {
			allSets = append(allSets, candidateSet{profile: prof, candidates: chosenPool})
		}
	}

	// Stage B: Joint Fleet Bin-Packing & DAG Critical-Path Solve
	poolByID := make(map[string]fleet.NodePool, len(req.Fleet.Pools))
	for _, p := range req.Fleet.Pools {
		poolByID[p.ID] = p
	}
	effectiveSharing := func(prof *workload.Profile) string {
		sh := req.Workload.EffectiveSharing(prof)
		if req.Policy != nil && req.Policy.Isolation.RequireDedicatedMIGOrNode && sh == "zone_shared" {
			return "dedicated"
		}
		return sh
	}

	type stageBItem struct {
		profile    workload.Profile
		candidates []Recommendation
		sharing    string
	}
	var lowestCostItems []stageBItem
	var recs []Recommendation
	selectedWaivers := 0

	// Separate per_model_compare vs lowest_cost workloads cleanly.
	var compareSummaries []Recommendation
	for _, cs := range allSets {
		selPolicy := req.Workload.EffectiveSelectionPolicy(&cs.profile)
		if selPolicy == "per_model_compare" {
			for _, c := range cs.candidates {
				recs = append(recs, c)
				if c.PolicyStatus == "WAIVER_REQUIRED" {
					selectedWaivers++
				}
			}
			if len(cs.candidates) > 0 {
				compareSummaries = append(compareSummaries, cs.candidates[0])
			}
			continue
		}
		if len(cs.candidates) == 0 {
			return nil, fmt.Errorf("no feasible placement found for workload %q", cs.profile.ID)
		}
		lowestCostItems = append(lowestCostItems, stageBItem{
			profile:    cs.profile,
			candidates: cs.candidates,
			sharing:    effectiveSharing(&cs.profile),
		})
	}

	applyStageBChoices := func(choices []Recommendation) (map[string]*PoolSummary, int) {
		usage := make(map[string]*PoolSummary, len(req.Fleet.Pools))
		sharedGPUs := make(map[string]int)
		sharedWorkloads := make(map[string]bool)
		for _, p := range req.Fleet.Pools {
			usage[p.ID] = &PoolSummary{
				PoolID:            p.ID,
				IsolationZone:     p.Zone,
				NodesTotal:        p.TotalNodes(),
				NodesFree:         p.TotalNodes(),
				AssignedWorkloads: []string{},
			}
		}
		recordChoice := func(c Recommendation, sharing string) {
			ps := usage[c.Placement.PoolID]
			if ps == nil {
				return
			}
			p := poolByID[c.Placement.PoolID]
			if sharing == "zone_shared" && p.GPU != nil && p.GPU.Count > 1 &&
				c.Placement.GPUsPerReplica > 0 && c.Placement.GPUsPerReplica < p.GPU.Count && c.Placement.MIGProfile == "" {
				sharedGPUs[c.Placement.PoolID] += c.Placement.TotalGPUsAllocated
				sharedWorkloads[c.WorkloadID] = true
			} else {
				ps.NodesAllocated += c.Placement.NodesAllocated
				ps.GPUsAllocated += c.Placement.TotalGPUsAllocated
				ps.GPUsStranded += c.Placement.StrandedGPUsInPool
			}
			ps.AssignedWorkloads = appendUnique(ps.AssignedWorkloads, c.WorkloadID)
		}
		for _, c := range compareSummaries {
			recordChoice(c, "dedicated")
		}
		for i, c := range choices {
			recordChoice(c, lowestCostItems[i].sharing)
		}
		for pid, gpus := range sharedGPUs {
			if gpus <= 0 {
				continue
			}
			p := poolByID[pid]
			ps := usage[pid]
			if ps == nil || p.GPU == nil {
				continue
			}
			nodes := int(math.Ceil(float64(gpus) / float64(p.GPU.Count)))
			ps.NodesAllocated += nodes
			ps.GPUsAllocated += gpus
			ps.GPUsStranded += nodes*p.GPU.Count - gpus
		}
		overflow := 0
		for _, p := range req.Fleet.Pools {
			ps := usage[p.ID]
			if ps.NodesAllocated > ps.NodesTotal {
				overflow += ps.NodesAllocated - ps.NodesTotal
			}
		}
		return usage, overflow
	}

	// Greedy pass first
	chosenChoices := make([]Recommendation, len(lowestCostItems))
	poolUsage, _ := applyStageBChoices(nil)
	for i, item := range lowestCostItems {
		chosenIdx := -1
		for idx, c := range item.candidates {
			ps := poolUsage[c.Placement.PoolID]
			if ps == nil {
				continue
			}
			p := poolByID[c.Placement.PoolID]
			if item.sharing == "zone_shared" && p.GPU != nil && p.GPU.Count > 1 && c.Placement.GPUsPerReplica < p.GPU.Count && c.Placement.MIGProfile == "" {
				candUsage, _ := applyStageBChoices(append(chosenChoices[:i:i], c))
				if candUsage[c.Placement.PoolID].NodesAllocated <= candUsage[c.Placement.PoolID].NodesTotal {
					chosenIdx = idx
					break
				}
			} else if ps.NodesAllocated+c.Placement.NodesAllocated <= ps.NodesTotal {
				chosenIdx = idx
				break
			}
		}
		if chosenIdx < 0 {
			chosenIdx = 0
		}
		chosenChoices[i] = item.candidates[chosenIdx]
		poolUsage, _ = applyStageBChoices(chosenChoices[:i+1])
	}

	// If greedy overflowed and there are multiple lowest_cost workloads, run bounded backtracking per pool
	// to prevent Workload A from starving Workload B of an accelerator only B can use.
	_, greedyOverflow := applyStageBChoices(chosenChoices)
	if greedyOverflow > 0 && len(lowestCostItems) >= 2 && len(lowestCostItems) <= 12 {
		perPoolChoices := make([][]Recommendation, len(lowestCostItems))
		for i, item := range lowestCostItems {
			seenPool := make(map[string]bool)
			for _, c := range item.candidates {
				if seenPool[c.Placement.PoolID] {
					continue
				}
				seenPool[c.Placement.PoolID] = true
				perPoolChoices[i] = append(perPoolChoices[i], c)
				if len(perPoolChoices[i]) >= 6 {
					break
				}
			}
		}
		bestCost := math.Inf(1)
		bestOverflow := greedyOverflow
		bestAssign := make([]Recommendation, len(lowestCostItems))
		copy(bestAssign, chosenChoices)
		curAssign := make([]Recommendation, len(lowestCostItems))

		var search func(idx int, curCost float64)
		search = func(idx int, curCost float64) {
			if idx == len(lowestCostItems) {
				_, ov := applyStageBChoices(curAssign)
				if ov < bestOverflow || (ov == bestOverflow && curCost < bestCost) {
					bestOverflow = ov
					bestCost = curCost
					copy(bestAssign, curAssign)
				}
				return
			}
			for _, c := range perPoolChoices[idx] {
				addCost := 0.0
				if c.EconomicsUSD != nil {
					addCost = c.EconomicsUSD.MonthlyTotalFleetCost
				}
				if bestOverflow == 0 && curCost+addCost >= bestCost {
					continue
				}
				curAssign[idx] = c
				_, partialOv := applyStageBChoices(curAssign[:idx+1])
				if bestOverflow == 0 && partialOv > 0 {
					continue
				}
				search(idx+1, curCost+addCost)
			}
		}
		search(0, 0)
		chosenChoices = bestAssign
	}

	poolUsage, _ = applyStageBChoices(chosenChoices)
	for _, c := range chosenChoices {
		recs = append(recs, c)
		if c.PolicyStatus == "WAIVER_REQUIRED" {
			selectedWaivers++
		}
	}

	// Solve compound DAG chains and account their node usage.
	chainRecs, err := solveChains(req, poolUsage)
	if err != nil {
		return nil, err
	}

	// Finalize joint FleetAllocationSummary
	summary := FleetAllocationSummary{
		FitsInFleet: true,
		Pools:       make([]PoolSummary, 0, len(req.Fleet.Pools)),
	}
	for _, p := range req.Fleet.Pools {
		ps := poolUsage[p.ID]
		ps.NodesFree = ps.NodesTotal - ps.NodesAllocated
		if ps.NodesAllocated > ps.NodesTotal {
			summary.FitsInFleet = false
			summary.ErrorCode = "FLEET_CAPACITY_EXCEEDED"
			shortNodes := ps.NodesAllocated - ps.NodesTotal
			gpusPerNode := 0
			if p.GPU != nil {
				gpusPerNode = p.GPU.Count
			}
			summary.Deficits = append(summary.Deficits, PoolDeficit{
				PoolID:      p.ID,
				NodesNeeded: ps.NodesAllocated,
				NodesTotal:  ps.NodesTotal,
				NodesShort:  shortNodes,
				GPUsShort:   shortNodes * gpusPerNode,
			})
		}
		summary.Pools = append(summary.Pools, *ps)
	}

	selectedStatus := "PASS"
	if selectedWaivers > 0 {
		selectedStatus = "PASS_WITH_WAIVERS"
	}

	return &PlanResult{
		PolicyEvaluation: PolicyEvaluation{
			SelectedPlanStatus:  selectedStatus,
			SelectedWaiverCount: selectedWaivers,
			CandidateAudit:      audit,
		},
		FleetAllocation:      summary,
		Recommendations:      recs,
		ChainRecommendations: chainRecs,
	}, nil
}

func evaluatePoolModel(
	req SolveRequest,
	pool *fleet.NodePool,
	accel *catalog.AcceleratorSpec,
	model *catalog.ModelSpec,
	prof *workload.Profile,
	resCfg workload.ResilienceConfig,
	isLocal bool,
) ([]Recommendation, []AuditEntry, []AuditEntry, []PrunedEntry) {
	var results []Recommendation
	var blocked []AuditEntry
	var waivers []AuditEntry
	var pruned []PrunedEntry
	bestPruneReason := ""
	bestPruneDetail := ""
	bestPruneNeeded := math.MaxFloat64
	bestPruneUsable := 0.0
	bestPruneRem := ""

	isUnified := accel.MemoryArchitecture == "unified"
	isMoE := model.Architecture == "moe" || model.Architecture == "mla_moe"
	gpusPerNode := pool.GPU.Count

	kvFormats := []string{"fp8", "bf16"}
	if isLocal || isUnified {
		kvFormats = []string{"bf16"}
	}

	migProfiles := []struct {
		name         string
		accel        *catalog.AcceleratorSpec
		slicesPerGPU int
	}{{name: "", accel: accel, slicesPerGPU: 1}}
	if !isUnified && pool.GPU.MIG != nil && (pool.GPU.MIG.Mode == "fixed" || pool.GPU.MIG.Mode == "auto") && len(pool.GPU.MIG.Profiles) > 0 {
		var custom []struct {
			name         string
			accel        *catalog.AcceleratorSpec
			slicesPerGPU int
		}
		for _, profName := range pool.GPU.MIG.Profiles {
			if sa, spg, ok := parseMIGSlice(profName, accel); ok {
				cp := sa
				custom = append(custom, struct {
					name         string
					accel        *catalog.AcceleratorSpec
					slicesPerGPU int
				}{name: profName, accel: &cp, slicesPerGPU: spg})
			}
		}
		if len(custom) > 0 {
			migProfiles = custom
		}
	}

	for _, mp := range migProfiles {
		curAccel := mp.accel
		for _, eng := range req.Catalog.Engines {
			if isUnified && !eng.SupportsUnified {
				continue
			}
			if !isUnified && !eng.SupportsDiscrete {
				continue
			}
			for _, wFmt := range eng.SupportedQuants {
				// Skip Q2_K unless no policy and explicit; default safety rejects gguf_q2_k.
				if wFmt == "gguf_q2_k" {
					continue
				}
				if wFmt == "fp8" && curAccel.ComputeTFLOPS.FP8 <= 0 && !isUnified {
					continue
				}
				for _, kvFmt := range kvFormats {
					if isLocal && kvFmt == "fp8" {
						continue
					}
					calKey := fmt.Sprintf("%s|%s|%s", curAccel.Chip, eng.Engine, model.Architecture)
					calStatus := "uncalibrated"
					mult := DefaultMultipliers()
					if cm, ok := req.Calibration[calKey]; ok {
						calStatus = "calibrated"
						mult = cm
					}

					verdict := policy.Evaluate(req.Policy, req.Waivers, policy.CandidateInput{
						WorkloadID:        prof.ID,
						IsolationZone:     prof.Zone,
						AvailabilityTier:  resCfg.AvailabilityTier,
						Model:             *model,
						WeightFormat:      wFmt,
						KVDtype:           kvFmt,
						Engine:            eng.Engine,
						CalibrationStatus: calStatus,
					}, req.Now)

					if verdict.Status == "FAIL" {
						blocked = append(blocked, AuditEntry{
							WorkloadID: prof.ID,
							ModelID:    model.ID,
							Status:     "FAIL",
							Reasons:    verdict.Reasons,
						})
						continue
					}
					if verdict.Status == "WAIVER_REQUIRED" {
						waivers = append(waivers, AuditEntry{
							WorkloadID: prof.ID,
							ModelID:    model.ID,
							Status:     "WAIVER_REQUIRED",
							Reasons:    verdict.Reasons,
						})
					}

					tpOpts := candidateParallelisms(gpusPerNode, pool.TotalNodes(), isMoE, isLocal)
					if mp.slicesPerGPU > 1 {
						tpOpts = []Parallelism{{TP: 1, PP: 1, EP: 1, DPAttn: 1}}
					}
					for _, par := range tpOpts {
						rec, pruneReason, ok := scorePlacementMIG(req, pool, curAccel, model, prof, resCfg, eng, wFmt, kvFmt, par, calStatus, mult, verdict.Status, verdict.WaiverUsed, isLocal, mp.name, mp.slicesPerGPU)
						if ok {
							results = append(results, rec)
						} else if pruneReason != "" {
							// Pick the closest-to-fitting (smallest memory footprint) pruned candidate
							// so users see the lightest honest quant that failed, not the last loop item.
							bw, _ := BytesPerParam(wFmt)
							estNeeded := (model.TotalParamsB * bw) / float64(maxInt(1, par.TP*par.PP, 1))
							estNeeded += eng.MemoryOverheadGB + 0.5
							estUsable := defaultDiscreteUtil * curAccel.VRAMGB
							if isUnified {
								osReserve := math.Max(8.0, 0.10*curAccel.VRAMGB)
								estUsable = defaultUnifiedUtil * (curAccel.VRAMGB - osReserve)
							}
							if estNeeded < bestPruneNeeded || (bestPruneReason == "" && pruneReason != "") {
								bestPruneNeeded = estNeeded
								bestPruneUsable = estUsable
								bestPruneReason = pruneReason
								short := estNeeded - estUsable
								if short > 0 {
									bestPruneDetail = fmt.Sprintf("%s/%s (weights+ovh ~%.1fGB > %.1fGB usable)", eng.Engine, wFmt, estNeeded, estUsable)
								} else {
									bestPruneDetail = fmt.Sprintf("%s/%s (weights+ovh ~%.1fGB + KV @ ctx=%d > %.1fGB usable)", eng.Engine, wFmt, estNeeded, prof.Tokens.MaxContextLen, estUsable)
								}
								if short < 0.5 {
									short = 0.5
								}
								switch pruneReason {
								case "UNIFIED_SWAP_CLIFF":
									nextRAM := nextUnifiedRAMTier(estNeeded/defaultUnifiedUtil + 8.0)
									if short <= 2.5 && prof.Tokens.MaxContextLen > 4096 {
										bestPruneRem = fmt.Sprintf("try --ctx %d or %dGB unified memory", prof.Tokens.MaxContextLen/2, nextRAM)
									} else {
										bestPruneRem = fmt.Sprintf("needs ~%.1fGB more RAM (try %dGB unified memory tier)", short, nextRAM)
									}
								case "CPU_OFFLOAD_CLIFF":
									bestPruneRem = "try a smaller quant/model or increase host RAM"
								case "MEMORY_INFEASIBLE":
									if isUnified {
										nextRAM := nextUnifiedRAMTier(estNeeded/defaultUnifiedUtil + 8.0)
										if prof.Tokens.MaxContextLen > 4096 {
											bestPruneRem = fmt.Sprintf("try --ctx %d or %dGB unified memory", prof.Tokens.MaxContextLen/2, nextRAM)
										} else {
											bestPruneRem = fmt.Sprintf("try a smaller model or %dGB unified memory", nextRAM)
										}
									} else {
										bestPruneRem = fmt.Sprintf("try lower ctx, 4-bit quant, or TP=%d", maxInt(2, par.TP*2, 2))
									}
								}
							}
						}
					}
				}
			}
		}
	}
	if len(results) == 0 && bestPruneReason != "" {
		entry := PrunedEntry{
			WorkloadID:  prof.ID,
			ModelID:     model.ID,
			Reason:      bestPruneReason,
			Detail:      bestPruneDetail,
			Remediation: bestPruneRem,
		}
		if bestPruneNeeded < math.MaxFloat64 {
			entry.NeededGB = round2(bestPruneNeeded)
			entry.UsableGB = round2(bestPruneUsable)
		}
		pruned = append(pruned, entry)
	}
	return results, blocked, waivers, pruned
}

func candidateParallelisms(gpusPerNode, totalNodes int, isMoE, isLocal bool) []Parallelism {
	if isLocal && gpusPerNode == 1 {
		return []Parallelism{{TP: 1, PP: 1, EP: 1, DPAttn: 1}}
	}
	if totalNodes < 1 {
		totalNodes = 1
	}
	totalClusterGPUs := gpusPerNode * totalNodes
	var out []Parallelism

	if !isMoE {
		maxGPUs := gpusPerNode
		if totalNodes > 1 && totalClusterGPUs <= 16 {
			maxGPUs = gpusPerNode * 2
		}
		if maxGPUs > totalClusterGPUs {
			maxGPUs = totalClusterGPUs
		}
		for _, tp := range []int{1, 2, 4, 8, 16} {
			if tp > maxGPUs || (tp > gpusPerNode && tp%gpusPerNode != 0) || (tp <= gpusPerNode && gpusPerNode%tp != 0) {
				continue
			}
			out = append(out, Parallelism{TP: tp, PP: 1, EP: 1, DPAttn: 1})
		}
		if !isLocal && totalNodes >= 2 && gpusPerNode >= 1 {
			for _, pp := range []int{2, 4} {
				if totalNodes >= pp {
					out = append(out, Parallelism{TP: gpusPerNode, PP: pp, EP: 1, DPAttn: 1})
				}
			}
		}
		return out
	}

	// MoE supports node-level and large-pod overlapping EP/TP/DP_attn up to 72 GPUs (e.g. NVL72 or multi-node H200).
	maxGPUs := maxInt(gpusPerNode, 72, 72)
	if totalClusterGPUs < maxGPUs {
		maxGPUs = totalClusterGPUs
	}
	seen := make(map[Parallelism]bool)
	addPar := func(p Parallelism) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, gRep := range []int{1, 2, 4, 8, 16, 18, 32, 36, 64, 72} {
		if gRep > maxGPUs {
			continue
		}
		if (gRep <= gpusPerNode && gpusPerNode%gRep != 0) || (gRep > gpusPerNode && gRep%gpusPerNode != 0) {
			continue
		}
		if gRep <= 8 || (gRep <= gpusPerNode && gRep <= 16) {
			addPar(Parallelism{TP: gRep, PP: 1, EP: gRep, DPAttn: 1})
		}
		if gRep > 1 {
			addPar(Parallelism{TP: 1, PP: 1, EP: gRep, DPAttn: gRep})
		}
		if gRep >= 8 && gRep%4 == 0 {
			addPar(Parallelism{TP: 4, PP: 1, EP: gRep, DPAttn: gRep / 4})
		}
		if gRep == 8 || gRep == 18 || gRep == 36 || gRep == 72 {
			addPar(Parallelism{TP: 2, PP: 1, EP: gRep, DPAttn: gRep / 2})
		}
	}
	if !isLocal && totalNodes >= 2 && gpusPerNode >= 1 {
		for _, pp := range []int{2, 4} {
			if totalNodes >= pp {
				addPar(Parallelism{TP: gpusPerNode, PP: pp, EP: gpusPerNode, DPAttn: 1})
			}
		}
	}
	return out
}

func scorePlacement(
	req SolveRequest,
	pool *fleet.NodePool,
	accel *catalog.AcceleratorSpec,
	model *catalog.ModelSpec,
	prof *workload.Profile,
	resCfg workload.ResilienceConfig,
	eng catalog.EnginePrior,
	wFmt, kvFmt string,
	par Parallelism,
	calStatus string,
	mult CalibMultipliers,
	policyStatus string,
	waiverUsed bool,
	isLocal bool,
) (Recommendation, string, bool) {
	return scorePlacementMIG(req, pool, accel, model, prof, resCfg, eng, wFmt, kvFmt, par, calStatus, mult, policyStatus, waiverUsed, isLocal, "", 1)
}

func scorePlacementMIG(
	req SolveRequest,
	pool *fleet.NodePool,
	accel *catalog.AcceleratorSpec,
	model *catalog.ModelSpec,
	prof *workload.Profile,
	resCfg workload.ResilienceConfig,
	eng catalog.EnginePrior,
	wFmt, kvFmt string,
	par Parallelism,
	calStatus string,
	mult CalibMultipliers,
	policyStatus string,
	waiverUsed bool,
	isLocal bool,
	migProfile string,
	slicesPerGPU int,
) (Recommendation, string, bool) {
	bw, ok := BytesPerParam(wFmt)
	if !ok {
		return Recommendation{}, "UNSUPPORTED_QUANT", false
	}
	bKV := kvBytesPerParam(kvFmt)
	bAct := 2.0

	isUnified := accel.MemoryArchitecture == "unified"
	var usableVRAM float64
	if isUnified {
		osReserve := math.Max(8.0, 0.10*accel.VRAMGB)
		usableVRAM = defaultUnifiedUtil * (accel.VRAMGB - osReserve)
	} else {
		usableVRAM = defaultDiscreteUtil * accel.VRAMGB
	}

	gRep := par.DPAttn * par.TP * par.PP
	// Weight memory per GPU (RFC-0001 §5.2)
	var mWeights float64
	if model.Architecture == "moe" || model.Architecture == "mla_moe" {
		mWeights = (model.SharedParamsB*bw)/float64(par.TP*par.PP) + (model.RoutedParamsB*bw)/float64(par.EP*par.PP)
	} else {
		mWeights = (model.TotalParamsB * bw) / float64(par.TP*par.PP)
	}

	// Activations & runtime overhead
	mAct := (4096.0*float64(4*model.HiddenDim+2*model.IntermediateDim)*bAct)/float64(par.TP)/1e9 + 1.62
	if isLocal || isUnified {
		mAct = (2048.0*float64(4*model.HiddenDim+2*model.IntermediateDim)*bAct)/float64(par.TP)/1e9 + 0.50
	}
	mOvh := eng.MemoryOverheadGB
	if par.TP > 1 || par.EP > 1 {
		mOvh += 0.25 * float64(gRep-1)
		if eng.Engine == "sglang" || eng.Engine == "vllm" {
			mOvh = eng.MemoryOverheadGB
		}
	}

	// KV cache per token per GPU (RFC-0001 §5.2)
	kvPerTokGPU := kvBytesPerTokPerGPU(model, par.TP, par.PP, bKV)
	ssmStateGB := float64(model.SSMLayers) * model.SSMStateBytes / float64(par.TP*par.PP) / 1e9

	rhoEff := prof.Caching.PrefixHit
	if req.Policy == nil || !req.Policy.Isolation.AllowCrossTenantPrefixCache {
		rhoEff *= prof.Caching.IntraTenant
	}

	sInQ := float64(prof.Tokens.InputP95)
	sOutQ := float64(prof.Tokens.OutputP95)
	if resCfg.KVSizingQuantile == "p50" {
		sInQ = float64(prof.Tokens.InputP50)
		sOutQ = float64(prof.Tokens.OutputP50)
	}
	sPriv := (1.0-rhoEff)*sInQ + sOutQ

	var warnings []string
	alphaGPU := 1.0
	sharedGPUFrac := 1.0
	routedGPUFrac := 1.0
	execMode := "colocated"

	mKVPool := usableVRAM - mWeights - mAct - mOvh - ssmStateGB
	kvNeeded1Seq := pagedFragPhi * (kvPerTokGPU*rhoEff*sInQ + kvPerTokGPU*sPriv) / 1e9

	if mKVPool < kvNeeded1Seq {
		if isLocal && !isUnified && eng.SupportsCPUOffload && pool.CPU.RAMGB > 0 {
			// Hybrid GPU + CPU RAM offload (RFC-0001 §5.2.3), with expert-only offload priority for MoE.
			availForWeights := usableVRAM - mAct - mOvh - ssmStateGB - kvNeeded1Seq
			if availForWeights <= 0 || mWeights <= 0 {
				return Recommendation{}, "MEMORY_INFEASIBLE", false
			}
			isMoEArch := (model.Architecture == "moe" || model.Architecture == "mla_moe") && model.RoutedParamsB > 0
			mSharedGB := (model.SharedParamsB * bw) / float64(par.TP*par.PP)
			mRoutedGB := (model.RoutedParamsB * bw) / float64(par.EP*par.PP)
			if isMoEArch && availForWeights >= mSharedGB && mRoutedGB > 0 {
				sharedGPUFrac = 1.0
				routedGPUFrac = (availForWeights - mSharedGB) / mRoutedGB
				if routedGPUFrac > 1.0 {
					routedGPUFrac = 1.0
				}
				if routedGPUFrac < 0.0 {
					routedGPUFrac = 0.0
				}
				totalW := mSharedGB + mRoutedGB
				gpuW := mSharedGB + routedGPUFrac*mRoutedGB
				cpuNeeded := (1.0 - routedGPUFrac) * mRoutedGB
				if cpuNeeded > 0.85*pool.CPU.RAMGB {
					return Recommendation{}, "CPU_OFFLOAD_CLIFF", false
				}
				alphaGPU = gpuW / totalW
				mWeights = gpuW
				mKVPool = kvNeeded1Seq
				execMode = "moe_expert_offload"
				warnings = append(warnings, "MOE_EXPERT_OFFLOAD", "CPU_OFFLOAD_CLIFF")
			} else {
				alphaGPU = availForWeights / mWeights
				if alphaGPU < 0.05 {
					return Recommendation{}, "CPU_OFFLOAD_CLIFF", false
				}
				cpuNeeded := (1.0 - alphaGPU) * mWeights
				if cpuNeeded > 0.85*pool.CPU.RAMGB {
					return Recommendation{}, "CPU_OFFLOAD_CLIFF", false
				}
				sharedGPUFrac = alphaGPU
				routedGPUFrac = alphaGPU
				mWeights = availForWeights
				mKVPool = kvNeeded1Seq
				execMode = "hybrid_offload"
				warnings = append(warnings, "CPU_OFFLOAD_CLIFF")
			}
		} else {
			if isUnified && mWeights+mAct+mOvh+kvNeeded1Seq > accel.VRAMGB*0.90 {
				return Recommendation{}, "UNIFIED_SWAP_CLIFF", false
			}
			return Recommendation{}, "MEMORY_INFEASIBLE", false
		}
	}

	bMax := int(math.Floor((mKVPool - pagedFragPhi*(kvPerTokGPU*rhoEff*sInQ)/1e9) / (pagedFragPhi * (kvPerTokGPU * sPriv) / 1e9)))
	if bMax < 1 {
		return Recommendation{}, "MEMORY_INFEASIBLE", false
	}

	// Effective hardware compute & bandwidth
	fPeak := accel.ComputeTFLOPS.BF16
	if (wFmt == "fp8" || wFmt == "nvfp4" || wFmt == "awq_int4" || wFmt == "gptq_int4") && accel.ComputeTFLOPS.FP8 > 0 {
		fPeak = accel.ComputeTFLOPS.FP8
	}
	if wFmt == "nvfp4" && accel.ComputeTFLOPS.FP4 > 0 {
		fPeak = accel.ComputeTFLOPS.FP4
	}
	fEff := fPeak * 1e12 * etaComp
	bwEff := accel.HBMBandwidthGBps * 1e9 * etaMem

	// Collective link bandwidth & topology cliff guard (independent TP and EP dimensions)
	intraDomain := 1
	intraType := "pcie_gen4"
	if pool.IntraNode != nil {
		if pool.IntraNode.DomainSize > 0 {
			intraDomain = pool.IntraNode.DomainSize
		}
		intraType = pool.IntraNode.Type
	}
	icIntra := req.Catalog.Interconnect(intraType)
	icPCIe := req.Catalog.Interconnect("pcie_gen4")
	resolveCollectiveLink := func(parDim int) (bw float64, lat float64, cliff bool) {
		if parDim <= 1 || parDim <= intraDomain {
			return icIntra.UnidirectionalGBps * 1e9, icIntra.LatencyUs * 1e-6, false
		}
		if parDim <= pool.GPU.Count {
			return icPCIe.UnidirectionalGBps * 1e9, icPCIe.LatencyUs * 1e-6, true
		}
		if interBW := pool.EffectiveInterNodeBandwidthGBps(); interBW > 0 {
			icInter := req.Catalog.Interconnect(pool.InterNode.Type)
			return interBW * 1e9, icInter.LatencyUs * 1e-6, true
		}
		return icPCIe.UnidirectionalGBps * 1e9, icPCIe.LatencyUs * 1e-6, true
	}
	bwLinkTP, alphaLatTP, cliffTP := resolveCollectiveLink(par.TP)
	bwLinkEP, alphaLatEP, cliffEP := resolveCollectiveLink(par.EP)
	bwLinkInter, alphaLatInter := icPCIe.UnidirectionalGBps*1e9, icPCIe.LatencyUs*1e-6
	if interBW := pool.EffectiveInterNodeBandwidthGBps(); interBW > 0 {
		icInter := req.Catalog.Interconnect(pool.InterNode.Type)
		bwLinkInter = interBW * 1e9
		alphaLatInter = icInter.LatencyUs * 1e-6
	}
	if cliffTP || cliffEP || par.PP > 1 {
		warnings = append(warnings, "TOPOLOGY_CLIFF")
	}

	// Hot-expert routing imbalance factor for multi-GPU EP (uniform = 1.0 when EP == 1)
	gammaImbal := 1.0
	if (model.Architecture == "moe" || model.Architecture == "mla_moe") && par.EP > 1 {
		gammaImbal = 1.0 + 0.18*(1.0-1.0/float64(par.EP))
	}

	cpuRAMBWs := 64e9
	if pool.CPU.RAMBandwidthGBs > 0 {
		cpuRAMBWs = pool.CPU.RAMBandwidthGBs * 1e9
	}

	// Prefill service time parameterized by effective prefix cache hit ratio rho
	prefillSvcWithRho := func(sIn, rho float64) float64 {
		sNew := (1.0 - rho) * sIn
		fullL := model.FullLayers
		if fullL <= 0 {
			fullL = model.Layers
		}
		flops := 2.0*model.ActiveParamsB*1e9*sNew + 2.0*float64(fullL*model.QHeads*model.HeadDim)*sNew*(sIn+rho*sIn)
		ppBubble := 1.0
		if par.PP > 1 {
			ppBubble = 1.0 + float64(par.PP-1)/math.Max(1.0, float64(par.PP))
		}
		tComp := ppBubble * flops / (float64(par.TP*par.PP) * fEff)
		tMem := (mWeights*1e9 + kvPerTokGPU*rho*sIn) / bwEff
		var tComm float64
		if par.TP > 1 {
			tComm += 2.0 * float64(model.Layers) * (alphaLatTP + (2.0*float64(par.TP-1)/float64(par.TP))*(sNew*float64(model.HiddenDim)*bAct)/bwLinkTP)
		}
		if par.EP > 1 {
			moeL := model.MoELayers
			if moeL <= 0 {
				moeL = model.Layers
			}
			tComm += 2.0 * float64(moeL) * (alphaLatEP + (float64(par.EP-1)/float64(par.EP))*(gammaImbal*sNew*float64(model.TopKExperts)*float64(model.HiddenDim)*bAct)/bwLinkEP)
		}
		if par.PP > 1 {
			tComm += 2.0 * float64(par.PP-1) * (alphaLatInter + (sNew*float64(model.HiddenDim)*bAct)/bwLinkInter)
		}
		tSched := 0.005
		return mult.Comp*math.Max(tComp, tMem) + mult.Comm*tComm + mult.Ovh*tSched
	}

	tPrefP50 := prefillSvcWithRho(float64(prof.Tokens.InputP50), rhoEff)
	tPrefP95 := prefillSvcWithRho(float64(prof.Tokens.InputP95), rhoEff)

	// Cold-start latency check
	nvmeBW := pool.StorageGBps
	if nvmeBW <= 0 {
		nvmeBW = 7.0
	}
	mWeightsNodeGB := mWeights * float64(gRep)
	if gRep > pool.GPU.Count {
		mWeightsNodeGB = mWeights * float64(pool.GPU.Count)
	}
	tCold := mWeightsNodeGB/nvmeBW + eng.EngineInitS
	if resCfg.MaxColdStartS > 0 && tCold > resCfg.MaxColdStartS {
		return Recommendation{}, "COLD_START_EXCEEDED", false
	}

	sBar := float64(prof.Tokens.InputP50 + prof.Tokens.OutputP50)
	avgRPS, peakRPS := prof.EffectiveArrivalRPS()
	h := resCfg.TargetHeadroomPct / 100.0

	// Decode step latency as a function of batch size B
	decodeStep := func(B int) float64 {
		var gpuReadGB, cpuReadGB float64
		if (model.Architecture == "moe" || model.Architecture == "mla_moe") && model.NumExperts > 0 {
			frac := 1.0 - math.Pow(1.0-float64(model.TopKExperts)/float64(model.NumExperts), float64(B))
			mSharedReadGB := (model.SharedParamsB * bw) / float64(par.TP*par.PP)
			mRoutedReadGB := gammaImbal * (model.RoutedParamsB * frac * bw) / float64(par.EP*par.PP)
			gpuReadGB = sharedGPUFrac*mSharedReadGB + routedGPUFrac*mRoutedReadGB
			cpuReadGB = (1.0-sharedGPUFrac)*mSharedReadGB + (1.0-routedGPUFrac)*mRoutedReadGB
		} else {
			mReadGB := mWeights / alphaGPU
			gpuReadGB = alphaGPU * mReadGB
			cpuReadGB = (1.0 - alphaGPU) * mReadGB
		}
		fullL := model.FullLayers
		if fullL <= 0 {
			fullL = model.Layers
		}
		kvReadBytes := float64(B) * kvPerTokGPU * sBar
		tMem := (gpuReadGB*1e9+kvReadBytes)/bwEff + (cpuReadGB*1e9)/(cpuRAMBWs*etaCPU)
		flopsDec := float64(B) * (2.0*model.ActiveParamsB*1e9 + 2.0*float64(fullL*model.QHeads*model.HeadDim)*sBar)
		ppBubble := 1.0
		if par.PP > 1 {
			ppBubble = 1.0 + float64(par.PP-1)/math.Max(float64(B), float64(par.PP))
		}
		tComp := ppBubble * flopsDec / (float64(par.DPAttn*par.TP*par.PP) * fEff)

		var tComm float64
		if par.TP > 1 {
			tComm += 2.0 * float64(model.Layers) * (alphaLatTP + (2.0*float64(par.TP-1)/float64(par.TP))*(float64(B*model.HiddenDim)*bAct)/bwLinkTP)
		}
		if par.EP > 1 {
			moeL := model.MoELayers
			if moeL <= 0 {
				moeL = model.Layers
			}
			tComm += 2.0 * float64(moeL) * (alphaLatEP + (float64(par.EP-1)/float64(par.EP))*(gammaImbal*float64(B*model.TopKExperts)*float64(model.HiddenDim)*bAct)/bwLinkEP)
		}
		if par.PP > 1 {
			tComm += 2.0 * float64(par.PP-1) * (alphaLatInter + (float64(B*model.HiddenDim)*bAct)/bwLinkInter)
		}
		tKernel := eng.KernelLaunchUs * 1e-6 * float64(model.Layers)
		return mult.Mem*math.Max(tMem, tComp) + mult.Comm*tComm + mult.Ovh*tKernel
	}

	bSearchMax := bMax
	if prof.Class == "interactive" && !isLocal {
		guard := int(math.Floor(0.85 * float64(bMax)))
		if guard >= 1 && guard < bSearchMax {
			bSearchMax = guard
		}
	}

	bestB := 0
	var bestITL, bestTTFT50, bestTTFT95, bestThetaDec, bestUPref float64
	var bestRActive, prefillReps, decodeReps int
	rhoUsed := rhoEff

	sloMet := true
	if isLocal {
		b := prof.Traffic.Concurrency
		if b <= 0 {
			b = 1
		}
		if b > bSearchMax {
			b = bSearchMax
		}
		itl := decodeStep(b)
		if prof.SLO.ITLP95Ms > 0 && itl*1000.0 > prof.SLO.ITLP95Ms {
			if req.Workload.EffectiveSelectionPolicy(prof) != "per_model_compare" {
				return Recommendation{}, "SLO_MISSED", false
			}
			sloMet = false
			warnings = append(warnings, "SLO_MISSED")
		}
		bestB = b
		bestITL = itl
		bestTTFT50 = tPrefP50
		bestTTFT95 = tPrefP95
		bestThetaDec = float64(b) / itl
		bestRActive = 1
	} else {
		bestB, bestRActive, bestITL, bestTTFT50, bestTTFT95, bestThetaDec, bestUPref = solveColocatedBatch(
			bSearchMax, prof, rhoEff, h, avgRPS, peakRPS, tPrefP50, tPrefP95, decodeStep,
		)

		// AIBrix (arXiv:2504.03648) prefix-aware routing guardrail for multi-replica cluster deployments.
		if bestB > 0 && bestRActive > 1 && rhoEff >= 0.25 && prof.Caching.Routing == "round_robin" {
			rhoRR := rhoEff / float64(bestRActive)
			tPref50RR := prefillSvcWithRho(float64(prof.Tokens.InputP50), rhoRR)
			tPref95RR := prefillSvcWithRho(float64(prof.Tokens.InputP95), rhoRR)
			bRR, rRR, itlRR, ttft50RR, ttft95RR, thetaRR, uPrefRR := solveColocatedBatch(
				bSearchMax, prof, rhoRR, h, avgRPS, peakRPS, tPref50RR, tPref95RR, decodeStep,
			)
			if bRR == 0 {
				return Recommendation{}, "SLO_MISSED", false
			}
			bestB, bestRActive, bestITL, bestTTFT50, bestTTFT95, bestThetaDec, bestUPref = bRR, rRR, itlRR, ttft50RR, ttft95RR, thetaRR, uPrefRR
			tPrefP50 = tPref50RR
			tPrefP95 = tPref95RR
			rhoUsed = rhoRR
			warnings = append(warnings, "ROUND_ROBIN_CACHE_DILUTION")
		}

		// Disaggregated P/D crossover (RFC-0001 §5.4 + AIBrix StormService roles).
		if migProfile == "" && eng.SupportsPD && prof.Tokens.InputP50 >= 8192 &&
			pool.InterNode != nil && pool.InterNode.RDMA && pool.EffectiveInterNodeBandwidthGBps() > 0 &&
			(bestB == 0 || bestUPref > 0.25) {
			tKVXfer := (kvPerTokGPU * float64(par.TP*par.PP) * (1.0 - rhoUsed) * float64(prof.Tokens.InputP95)) /
				(pool.EffectiveInterNodeBandwidthGBps() * 1e9 * etaRDMA)
			xferOK := prof.SLO.TTFTP95Ms <= 0 || tKVXfer <= 0.15*(prof.SLO.TTFTP95Ms/1000.0)
			if xferOK {
				rPref, pdTTFT50, pdTTFT95, okPref := solveDisaggPrefill(prof, h, avgRPS, peakRPS, tPrefP50, tPrefP95, tKVXfer)
				bDec, rDec, itlDec, thetaDec, okDec := solveDisaggDecode(bSearchMax, prof, rhoUsed, h, avgRPS, peakRPS, tPrefP50, decodeStep)
				if okPref && okDec && (bestB == 0 || (rPref+rDec < bestRActive)) {
					execMode = "disaggregated_pd"
					bestB = bDec
					bestRActive = rPref + rDec
					prefillReps = rPref
					decodeReps = rDec
					bestITL = itlDec
					bestTTFT50 = pdTTFT50
					bestTTFT95 = pdTTFT95
					bestThetaDec = thetaDec
					warnings = append(warnings, "PD_CROSSOVER")
				}
			}
		}

		if bestB == 0 {
			return Recommendation{}, "SLO_MISSED", false
		}
		if bestRActive > 1 && rhoUsed >= 0.25 && prof.Caching.Routing != "round_robin" {
			warnings = append(warnings, "PREFIX_ROUTING_REQUIRED")
		}
	}

	// HA/DR rounding (RFC-0001 §5.5)
	dDomains := pool.FailureDomainCount()
	dDrain := pool.Resilience.MaxConcurrentDrainDomains
	rTotal := bestRActive
	switch resCfg.AvailabilityTier {
	case "n_plus_1":
		availDomains := dDomains - 1 - dDrain
		if availDomains < 1 {
			availDomains = 1
		}
		rTotal = dDomains * int(math.Ceil(float64(bestRActive)/float64(availDomains)))
	case "active_active_2n":
		rTotal = 2 * bestRActive
	}

	var totalGPUs, nodesAlloc, stranded int
	if slicesPerGPU > 1 {
		slicesPerNode := pool.GPU.Count * slicesPerGPU
		nodesAlloc = int(math.Ceil(float64(rTotal) / float64(slicesPerNode)))
		totalGPUs = int(math.Ceil(float64(rTotal) / float64(slicesPerGPU)))
		stranded = nodesAlloc*slicesPerNode - rTotal
	} else {
		totalGPUs = rTotal * gRep
		nodesAlloc = int(math.Ceil(float64(totalGPUs) / float64(pool.GPU.Count)))
		stranded = nodesAlloc*pool.GPU.Count - totalGPUs
	}

	// Economics & Request-Rate-Bounded TCO (RFC-0001 §5.6)
	econSummary, econErr := computeEconomicsSummary(req, pool, pool.GPU.Count, prof, bestRActive, nodesAlloc, bestB, bestTTFT50, tPrefP50, bestITL, bestThetaDec, rhoUsed)
	if econErr != nil {
		return Recommendation{}, "ECONOMICS_MATCH_FAILED", false
	}

	bandFrac := mult.Band / 100.0
	peakMemEst := mWeights + mAct + mOvh + ssmStateGB + (pagedFragPhi * (kvPerTokGPU * (rhoUsed*sInQ + float64(bestB)*sPriv)) / 1e9)
	if peakMemEst > usableVRAM {
		peakMemEst = usableVRAM
	}

	return Recommendation{
		WorkloadID:    prof.ID,
		MaxContextLen: prof.Tokens.MaxContextLen,
		SelectedModel: SelectedModel{
			ID:           model.ID,
			LicenseSPDX:  model.LicenseSPDX,
			WeightsSHA:   model.WeightsSHA256,
			Quantization: wFmt,
			KVCacheDtype: kvFmt,
		},
		Placement: Placement{
			PoolID:             pool.ID,
			IsolationZone:      pool.Zone,
			Engine:             eng.Engine,
			ExecutionMode:      execMode,
			MIGProfile:         migProfile,
			Parallelism:        par,
			GPUsPerReplica:     gRep,
			GPUOffloadRatio:    round2(alphaGPU),
			ReplicasActive:     bestRActive,
			PrefillReplicas:    prefillReps,
			DecodeReplicas:     decodeReps,
			ReplicasHATotal:    rTotal,
			NodesAllocated:     nodesAlloc,
			TotalGPUsAllocated: totalGPUs,
			StrandedGPUsInPool: stranded,
		},
		MemoryPerGPU: MemoryPerGPU{
			UsableVRAM:           round2(usableVRAM),
			Weights:              round2(mWeights),
			Activations:          round2(mAct),
			RuntimeOverhead:      round2(mOvh),
			KVCachePool:          round2(mKVPool),
			MaxConcurrentSeqsP95: bMax,
			TargetBatchSize:      bestB,
		},
		PerformanceEstimate: PerformanceEstimate{
			CalibrationStatus:     calStatus,
			ConfidenceBandPct:     mult.Band,
			TTFTP50Ms:             round1(bestTTFT50 * 1000.0),
			TTFTP95Ms:             round1(bestTTFT95 * 1000.0),
			ITLP95Ms:              round1(bestITL * 1000.0),
			ReplicaDecodeTokS:     math.Round(bestThetaDec),
			FleetActiveDecodeTokS: math.Round(bestThetaDec * float64(bestRActive)),
			ColdStartS:            round1(tCold),
		},
		Intervals90Pct: &PredictionIntervals{
			DecodeTokS: [2]float64{round1(bestThetaDec * (1.0 - bandFrac)), round1(bestThetaDec * (1.0 + bandFrac))},
			PeakMemGB:  [2]float64{round2(peakMemEst * (1.0 - bandFrac/2.0)), round2(peakMemEst * (1.0 + bandFrac/2.0))},
		},
		EconomicsUSD: econSummary,
		Warnings:     warnings,
		PolicyStatus: policyStatus,
		WaiverUsed:   waiverUsed,
		SLOMet:       sloMet,
	}, "", true
}

func kvBytesPerTokPerGPU(m *catalog.ModelSpec, tp, pp int, bKV float64) float64 {
	switch m.Architecture {
	case "mla_moe":
		unsharded := float64(m.Layers) * float64(m.MLALatentDim+m.MLARopeDim) * bKV
		return unsharded / float64(pp)
	case "hybrid_ssm":
		fullL := m.FullLayers
		if fullL <= 0 {
			fullL = m.Layers
		}
		// Amortized per-token equivalent for full + bounded sliding window layers.
		unsharded := 2.0 * float64(fullL) * float64(m.KVHeads*m.HeadDim) * bKV
		denom := pp * minInt(tp, m.KVHeads)
		if denom < 1 {
			denom = 1
		}
		return unsharded / float64(denom)
	default:
		unsharded := 2.0 * float64(m.Layers*m.KVHeads*m.HeadDim) * bKV
		denom := pp * minInt(tp, m.KVHeads)
		if denom < 1 {
			denom = 1
		}
		return unsharded / float64(denom)
	}
}

func sortRecommendations(recs []Recommendation, cat *catalog.Catalog, hasEcon bool) {
	engOrder := make(map[string]int, len(cat.Engines))
	for _, e := range cat.Engines {
		engOrder[e.Engine] = e.TieBreakOrder
	}
	sort.Slice(recs, func(i, j int) bool {
		a, b := recs[i], recs[j]
		if a.WaiverUsed != b.WaiverUsed {
			return !a.WaiverUsed
		}
		if a.SLOMet != b.SLOMet {
			return a.SLOMet
		}
		if hasEcon && a.EconomicsUSD != nil && b.EconomicsUSD != nil {
			if a.EconomicsUSD.MonthlyTotalFleetCost != b.EconomicsUSD.MonthlyTotalFleetCost {
				return a.EconomicsUSD.MonthlyTotalFleetCost < b.EconomicsUSD.MonthlyTotalFleetCost
			}
		} else {
			if a.Placement.GPUOffloadRatio != b.Placement.GPUOffloadRatio {
				return a.Placement.GPUOffloadRatio > b.Placement.GPUOffloadRatio
			}
			if a.PerformanceEstimate.ITLP95Ms != b.PerformanceEstimate.ITLP95Ms {
				return a.PerformanceEstimate.ITLP95Ms < b.PerformanceEstimate.ITLP95Ms
			}
		}
		if a.PerformanceEstimate.TTFTP95Ms != b.PerformanceEstimate.TTFTP95Ms {
			return a.PerformanceEstimate.TTFTP95Ms < b.PerformanceEstimate.TTFTP95Ms
		}
		if a.Placement.StrandedGPUsInPool != b.Placement.StrandedGPUsInPool {
			return a.Placement.StrandedGPUsInPool < b.Placement.StrandedGPUsInPool
		}
		if engOrder[a.Placement.Engine] != engOrder[b.Placement.Engine] {
			return engOrder[a.Placement.Engine] < engOrder[b.Placement.Engine]
		}
		return a.SelectedModel.ID < b.SelectedModel.ID
	})
}

func pickBestPerModel(sorted []Recommendation) []Recommendation {
	seen := make(map[string]bool)
	var out []Recommendation
	for _, r := range sorted {
		if seen[r.SelectedModel.ID] {
			continue
		}
		seen[r.SelectedModel.ID] = true
		out = append(out, r)
	}
	return out
}

func hasCapabilities(have, need []string) bool {
	if len(need) == 0 {
		return true
	}
	set := make(map[string]bool, len(have))
	for _, c := range have {
		set[c] = true
	}
	for _, c := range need {
		if !set[c] {
			return false
		}
	}
	return true
}

func appendUnique(slice []string, item string) []string {
	for _, s := range slice {
		if s == item {
			return slice
		}
	}
	return append(slice, item)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b, c int) int {
	m := a
	if b > m {
		m = b
	}
	if c > m {
		m = c
	}
	return m
}

func round1(v float64) float64 { return math.Round(v*10.0) / 10.0 }
func round2(v float64) float64 { return math.Round(v*100.0) / 100.0 }

func nextUnifiedRAMTier(neededTotalGB float64) int {
	for _, tier := range []int{16, 18, 24, 32, 36, 48, 64, 96, 128, 192, 256, 512} {
		if float64(tier) >= neededTotalGB {
			return tier
		}
	}
	return int(math.Ceil(neededTotalGB))
}

func solveColocatedBatch(
	bSearchMax int,
	prof *workload.Profile,
	rhoEff, h, avgRPS, peakRPS, tPrefP50, tPrefP95 float64,
	decodeStep func(int) float64,
) (bestB, bestRActive int, bestITL, bestTTFT50, bestTTFT95, bestThetaDec, bestUPref float64) {
	for b := bSearchMax; b >= 1; b-- {
		itlBase := decodeStep(b)
		rEst := 1
		if prof.Class == "batch" {
			thetaRepTotal := (float64(b) / itlBase) * ((1.0-rhoEff)*float64(prof.Tokens.InputP50) + float64(prof.Tokens.OutputP50)) / float64(prof.Tokens.OutputP50)
			num := prof.Traffic.TotalRequestsPerWindow * ((1.0-rhoEff)*float64(prof.Tokens.InputP50) + float64(prof.Tokens.OutputP50))
			den := prof.Traffic.CompletionWindowHours * 3600.0 * thetaRepTotal * (1.0 - h)
			if den > 0 {
				rEst = int(math.Ceil(num / den))
			}
		} else {
			thetaBase := float64(b) / itlBase
			wReq := tPrefP50 + float64(prof.Tokens.OutputP50)*itlBase
			rConc := int(math.Ceil((peakRPS * wReq) / (float64(b) * (1.0 - h))))
			rTput := int(math.Ceil((peakRPS * float64(prof.Tokens.OutputP50)) / (thetaBase * (1.0 - h))))
			if rConc > rEst {
				rEst = rConc
			}
			if rTput > rEst {
				rEst = rTput
			}
		}
		if rEst < 1 {
			rEst = 1
		}

		for iter := 0; iter < 3; iter++ {
			lamRep := peakRPS / float64(rEst)
			if prof.Class == "batch" {
				lamRep = avgRPS / float64(rEst)
			}
			uPref := lamRep * tPrefP50
			if uPref >= 0.90 {
				rEst++
				continue
			}
			itlCol := itlBase / (1.0 - uPref)
			wq := 0.6 * (uPref / (1.0 - uPref)) * tPrefP50
			ttft95 := tPrefP95 + wq
			ttft50 := tPrefP50 + 0.35*wq
			if prof.SLO.ITLP95Ms > 0 && itlCol*1000.0 > prof.SLO.ITLP95Ms {
				break
			}
			if prof.SLO.TTFTP95Ms > 0 && ttft95*1000.0 > prof.SLO.TTFTP95Ms {
				rEst++
				continue
			}
			if prof.Class != "batch" {
				thetaCol := float64(b) / itlCol
				wReq := ttft50 + float64(prof.Tokens.OutputP50)*itlCol
				rConc := int(math.Ceil((peakRPS * wReq) / (float64(b) * (1.0 - h))))
				rTput := int(math.Ceil((peakRPS * float64(prof.Tokens.OutputP50)) / (thetaCol * (1.0 - h))))
				rNext := maxInt(rConc, rTput, 1)
				if rNext != rEst {
					rEst = rNext
					continue
				}
			}
			return b, rEst, itlCol, ttft50, ttft95, float64(b) / itlCol, uPref
		}
	}
	return 0, 0, 0, 0, 0, 0, 0
}

func solveDisaggPrefill(
	prof *workload.Profile,
	h, avgRPS, peakRPS, tPrefP50, tPrefP95, tKVXfer float64,
) (rPref int, ttft50, ttft95 float64, ok bool) {
	rate := peakRPS
	if prof.Class == "batch" {
		rate = avgRPS
	}
	rPref = maxInt(1, int(math.Ceil(rate*tPrefP50/math.Max(1.0-h, 0.05))), 1)
	for step := 0; step < 64; step++ {
		uPref := (rate / float64(rPref)) * tPrefP50
		if uPref >= 0.85 {
			rPref++
			continue
		}
		wq := 0.6 * (uPref / (1.0 - uPref)) * tPrefP50
		ttft95 = tPrefP95 + tKVXfer + wq
		ttft50 = tPrefP50 + tKVXfer + 0.35*wq
		if prof.SLO.TTFTP95Ms > 0 && ttft95*1000.0 > prof.SLO.TTFTP95Ms {
			rPref++
			continue
		}
		return rPref, ttft50, ttft95, true
	}
	return 0, 0, 0, false
}

func solveDisaggDecode(
	bSearchMax int,
	prof *workload.Profile,
	rhoEff, h, avgRPS, peakRPS, tPrefP50 float64,
	decodeStep func(int) float64,
) (bestB, rDec int, itl, thetaDec float64, ok bool) {
	for b := bSearchMax; b >= 1; b-- {
		itlBase := decodeStep(b)
		if prof.SLO.ITLP95Ms > 0 && itlBase*1000.0 > prof.SLO.ITLP95Ms {
			continue
		}
		thetaDec = float64(b) / itlBase
		if prof.Class == "batch" {
			thetaRepTotal := thetaDec * ((1.0-rhoEff)*float64(prof.Tokens.InputP50) + float64(prof.Tokens.OutputP50)) / float64(prof.Tokens.OutputP50)
			num := prof.Traffic.TotalRequestsPerWindow * ((1.0-rhoEff)*float64(prof.Tokens.InputP50) + float64(prof.Tokens.OutputP50))
			den := prof.Traffic.CompletionWindowHours * 3600.0 * thetaRepTotal * (1.0 - h)
			rDec = 1
			if den > 0 {
				rDec = maxInt(1, int(math.Ceil(num/den)), 1)
			}
		} else {
			wReq := float64(prof.Tokens.OutputP50) * itlBase
			rConc := int(math.Ceil((peakRPS * wReq) / (float64(b) * (1.0 - h))))
			rTput := int(math.Ceil((peakRPS * float64(prof.Tokens.OutputP50)) / (thetaDec * (1.0 - h))))
			rDec = maxInt(rConc, rTput, 1)
		}
		return b, rDec, itlBase, thetaDec, true
	}
	return 0, 0, 0, 0, false
}

func computeEconomicsSummary(
	req SolveRequest,
	pool *fleet.NodePool,
	gpusPerNode int,
	prof *workload.Profile,
	bestRActive, nodesAlloc, bestB int,
	bestTTFT50, tPrefP50, bestITL, bestThetaDec, rhoEff float64,
) (*EconomicsSummary, error) {
	if req.Economics == nil {
		return nil, nil
	}
	hc, err := req.Economics.MatchPool(pool)
	if err != nil {
		return nil, err
	}
	nodeMo, err := req.Economics.MonthlyNodeCost(hc, gpusPerNode)
	if err != nil {
		return nil, err
	}
	fleetMo := float64(nodesAlloc) * nodeMo

	avgIn := float64(prof.Tokens.InputP50)
	avgOut := float64(prof.Tokens.OutputP50)
	wReq := bestTTFT50 + avgOut*bestITL
	lamDec := bestThetaDec / avgOut
	lamPref := 1.0 / tPrefP50
	lamConc := float64(bestB) / wReq
	lamCap := math.Min(lamDec, math.Min(lamPref, lamConc))
	blendedRepTokS := lamCap * (avgIn + avgOut)

	costByUtil := make(map[string]float64, len(req.Economics.UtilizationScenarios))
	for _, u := range req.Economics.UtilizationScenarios {
		toksM := u * float64(bestRActive) * blendedRepTokS * (secondsPerMonth / 1e6)
		if toksM > 0 {
			costByUtil[fmt.Sprintf("%.2f", u)] = round2(fleetMo / toksM)
		}
	}

	beByBase := make(map[string]float64)
	refSet := make(map[string]bool, len(prof.BaselineRefs))
	for _, r := range prof.BaselineRefs {
		refSet[r] = true
	}
	for _, b := range req.Economics.Baselines {
		if len(refSet) > 0 && !refSet[b.ID] {
			continue
		}
		pAPI := economics.BlendedAPICostPer1M(b, avgIn, avgOut, rhoEff)
		denom := pAPI * float64(bestRActive) * blendedRepTokS * (secondsPerMonth / 1e6)
		if denom > 0 {
			beByBase[b.ID] = round2(fleetMo / denom)
		}
	}

	return &EconomicsSummary{
		MonthlyNodeCost:             round2(nodeMo),
		MonthlyTotalFleetCost:       round2(fleetMo),
		EffectiveCostPer1MTokensByU: costByUtil,
		BreakevenUtilizationByBase:  beByBase,
	}, nil
}

// parseMIGSlice parses NVIDIA MIG profile strings like "3g.71gb" or "1g.10gb".
func parseMIGSlice(profile string, base *catalog.AcceleratorSpec) (catalog.AcceleratorSpec, int, bool) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(profile)), ".")
	if len(parts) != 2 || !strings.HasSuffix(parts[0], "g") || !strings.HasSuffix(parts[1], "gb") {
		return catalog.AcceleratorSpec{}, 0, false
	}
	g, err1 := strconv.Atoi(strings.TrimSuffix(parts[0], "g"))
	mem, err2 := strconv.ParseFloat(strings.TrimSuffix(parts[1], "gb"), 64)
	if err1 != nil || err2 != nil || g < 1 || g > 7 || mem <= 0 {
		return catalog.AcceleratorSpec{}, 0, false
	}
	frac := float64(g) / 7.0
	slices := 7 / g
	if slices < 1 {
		slices = 1
	}
	cp := *base
	cp.MemoryArchitecture = "discrete"
	cp.VRAMGB = mem
	cp.HBMBandwidthGBps = base.HBMBandwidthGBps * frac
	cp.ComputeTFLOPS.BF16 = base.ComputeTFLOPS.BF16 * frac
	cp.ComputeTFLOPS.FP8 = base.ComputeTFLOPS.FP8 * frac
	cp.ComputeTFLOPS.FP4 = base.ComputeTFLOPS.FP4 * frac
	return cp, slices, true
}

func evaluateCPUOnlyPoolModel(
	req SolveRequest,
	pool *fleet.NodePool,
	model *catalog.ModelSpec,
	prof *workload.Profile,
	resCfg workload.ResilienceConfig,
	isLocal bool,
) ([]Recommendation, []AuditEntry, []AuditEntry, []PrunedEntry) {
	var results []Recommendation
	var blocked, waivers []AuditEntry
	var pruned []PrunedEntry
	bestPruneReason, bestPruneDetail := "", ""

	usableRAM := 0.80 * pool.CPU.RAMGB
	if isLocal {
		osReserve := math.Max(4.0, 0.10*pool.CPU.RAMGB)
		usableRAM = 0.80 * math.Max(pool.CPU.RAMGB-osReserve, 0)
	}
	cpuRAMBWs := 64e9
	if pool.CPU.RAMBandwidthGBs > 0 {
		cpuRAMBWs = pool.CPU.RAMBandwidthGBs * 1e9
	}
	bwEff := cpuRAMBWs * etaCPU
	fEff := float64(maxInt(pool.CPU.Cores, 1, 1)) * 0.08 * 1e12

	rhoEff := prof.Caching.PrefixHit
	if req.Policy == nil || !req.Policy.Isolation.AllowCrossTenantPrefixCache {
		rhoEff *= prof.Caching.IntraTenant
	}
	sInQ := float64(prof.Tokens.InputP95)
	sOutQ := float64(prof.Tokens.OutputP95)
	if resCfg.KVSizingQuantile == "p50" {
		sInQ = float64(prof.Tokens.InputP50)
		sOutQ = float64(prof.Tokens.OutputP50)
	}
	sPriv := (1.0-rhoEff)*sInQ + sOutQ
	sBar := float64(prof.Tokens.InputP50 + prof.Tokens.OutputP50)
	avgRPS, peakRPS := prof.EffectiveArrivalRPS()
	h := resCfg.TargetHeadroomPct / 100.0

	for _, eng := range req.Catalog.Engines {
		if !eng.SupportsCPUOffload {
			continue
		}
		for _, wFmt := range eng.SupportedQuants {
			if wFmt == "gguf_q2_k" {
				continue
			}
			bw, ok := BytesPerParam(wFmt)
			if !ok {
				continue
			}
			calKey := fmt.Sprintf("CPU|%s|%s", eng.Engine, model.Architecture)
			calStatus := "uncalibrated"
			mult := DefaultMultipliers()
			if cm, ok := req.Calibration[calKey]; ok {
				calStatus = "calibrated"
				mult = cm
			}

			verdict := policy.Evaluate(req.Policy, req.Waivers, policy.CandidateInput{
				WorkloadID:        prof.ID,
				IsolationZone:     prof.Zone,
				AvailabilityTier:  resCfg.AvailabilityTier,
				Model:             *model,
				WeightFormat:      wFmt,
				KVDtype:           "bf16",
				Engine:            eng.Engine,
				CalibrationStatus: calStatus,
			}, req.Now)
			if verdict.Status == "FAIL" {
				blocked = append(blocked, AuditEntry{WorkloadID: prof.ID, ModelID: model.ID, Status: "FAIL", Reasons: verdict.Reasons})
				continue
			}
			if verdict.Status == "WAIVER_REQUIRED" {
				waivers = append(waivers, AuditEntry{WorkloadID: prof.ID, ModelID: model.ID, Status: "WAIVER_REQUIRED", Reasons: verdict.Reasons})
			}

			mWeights := model.TotalParamsB * bw
			mAct := (2048.0*float64(4*model.HiddenDim+2*model.IntermediateDim)*2.0)/1e9 + 0.50
			mOvh := eng.MemoryOverheadGB
			kvPerTok := kvBytesPerTokPerGPU(model, 1, 1, 2.0)
			ssmStateGB := float64(model.SSMLayers) * model.SSMStateBytes / 1e9
			mKVPool := usableRAM - mWeights - mAct - mOvh - ssmStateGB
			kvNeeded1Seq := pagedFragPhi * (kvPerTok*rhoEff*sInQ + kvPerTok*sPriv) / 1e9
			if mKVPool < kvNeeded1Seq {
				bestPruneReason = "MEMORY_INFEASIBLE"
				bestPruneDetail = fmt.Sprintf("%s/%s cpu_ram=%.1fGB", eng.Engine, wFmt, usableRAM)
				continue
			}
			bMax := int(math.Floor((mKVPool - pagedFragPhi*(kvPerTok*rhoEff*sInQ)/1e9) / (pagedFragPhi * (kvPerTok * sPriv) / 1e9)))
			if bMax < 1 {
				continue
			}

			prefillCPU := func(sIn float64) float64 {
				sNew := (1.0 - rhoEff) * sIn
				fullL := maxInt(model.FullLayers, model.Layers, 1)
				flops := 2.0*model.ActiveParamsB*1e9*sNew + 2.0*float64(fullL*model.QHeads*model.HeadDim)*sNew*(sIn+rhoEff*sIn)
				tComp := flops / fEff
				tMem := (mWeights*1e9 + kvPerTok*rhoEff*sIn) / bwEff
				return mult.Comp*math.Max(tComp, tMem) + mult.Ovh*0.005
			}
			decodeCPU := func(B int) float64 {
				readGB := mWeights
				if (model.Architecture == "moe" || model.Architecture == "mla_moe") && model.NumExperts > 0 {
					frac := 1.0 - math.Pow(1.0-float64(model.TopKExperts)/float64(model.NumExperts), float64(B))
					readGB = model.SharedParamsB*bw + model.RoutedParamsB*frac*bw
				}
				fullL := maxInt(model.FullLayers, model.Layers, 1)
				tMem := (readGB*1e9 + float64(B)*kvPerTok*sBar) / bwEff
				tComp := (float64(B) * (2.0*model.ActiveParamsB*1e9 + 2.0*float64(fullL*model.QHeads*model.HeadDim)*sBar)) / fEff
				return mult.Mem*math.Max(tMem, tComp) + mult.Ovh*(eng.KernelLaunchUs*1e-6*float64(model.Layers))
			}

			tPrefP50 := prefillCPU(float64(prof.Tokens.InputP50))
			tPrefP95 := prefillCPU(float64(prof.Tokens.InputP95))
			nvmeBW := pool.StorageGBps
			if nvmeBW <= 0 {
				nvmeBW = 5.0
			}
			tCold := mWeights/nvmeBW + eng.EngineInitS
			if resCfg.MaxColdStartS > 0 && tCold > resCfg.MaxColdStartS {
				bestPruneReason = "COLD_START_EXCEEDED"
				continue
			}

			var bestB, bestRActive int
			var bestITL, bestTTFT50, bestTTFT95, bestThetaDec float64
			sloMet := true
			warnings := []string{"CPU_ONLY_FALLBACK"}
			if isLocal {
				b := maxInt(prof.Traffic.Concurrency, 1, 1)
				if b > bMax {
					b = bMax
				}
				itl := decodeCPU(b)
				if prof.SLO.ITLP95Ms > 0 && itl*1000.0 > prof.SLO.ITLP95Ms {
					if req.Workload.EffectiveSelectionPolicy(prof) != "per_model_compare" {
						bestPruneReason = "SLO_MISSED"
						bestPruneDetail = fmt.Sprintf("%s/%s itl=%.1fms", eng.Engine, wFmt, itl*1000.0)
						continue
					}
					sloMet = false
					warnings = append(warnings, "SLO_MISSED")
				}
				bestB, bestRActive, bestITL, bestTTFT50, bestTTFT95, bestThetaDec = b, 1, itl, tPrefP50, tPrefP95, float64(b)/itl
			} else {
				bestB, bestRActive, bestITL, bestTTFT50, bestTTFT95, bestThetaDec, _ = solveColocatedBatch(
					bMax, prof, rhoEff, h, avgRPS, peakRPS, tPrefP50, tPrefP95, decodeCPU,
				)
				if bestB == 0 {
					bestPruneReason = "SLO_MISSED"
					bestPruneDetail = fmt.Sprintf("%s/%s cpu_only", eng.Engine, wFmt)
					continue
				}
			}

			rTotal := applyHA(bestRActive, pool, resCfg)
			nodesAlloc := rTotal
			econSummary, econErr := computeEconomicsSummary(req, pool, 0, prof, bestRActive, nodesAlloc, bestB, bestTTFT50, tPrefP50, bestITL, bestThetaDec, rhoEff)
			if econErr != nil {
				bestPruneReason = "ECONOMICS_MATCH_FAILED"
				continue
			}

			bandFrac := mult.Band / 100.0
			peakMemEst := mWeights + mAct + mOvh + ssmStateGB + (pagedFragPhi * (kvPerTok * (rhoEff*sInQ + float64(bestB)*sPriv)) / 1e9)
			if peakMemEst > usableRAM {
				peakMemEst = usableRAM
			}
			results = append(results, Recommendation{
				WorkloadID:    prof.ID,
				MaxContextLen: prof.Tokens.MaxContextLen,
				SelectedModel: SelectedModel{
					ID:           model.ID,
					LicenseSPDX:  model.LicenseSPDX,
					WeightsSHA:   model.WeightsSHA256,
					Quantization: wFmt,
					KVCacheDtype: "bf16",
				},
				Placement: Placement{
					PoolID:             pool.ID,
					IsolationZone:      pool.Zone,
					Engine:             eng.Engine,
					ExecutionMode:      "cpu_only",
					Parallelism:        Parallelism{TP: 1, PP: 1, EP: 1, DPAttn: 1},
					GPUsPerReplica:     0,
					GPUOffloadRatio:    0,
					ReplicasActive:     bestRActive,
					ReplicasHATotal:    rTotal,
					NodesAllocated:     nodesAlloc,
					TotalGPUsAllocated: 0,
					StrandedGPUsInPool: 0,
				},
				MemoryPerGPU: MemoryPerGPU{
					UsableVRAM:           round2(usableRAM),
					Weights:              round2(mWeights),
					Activations:          round2(mAct),
					RuntimeOverhead:      round2(mOvh),
					KVCachePool:          round2(mKVPool),
					MaxConcurrentSeqsP95: bMax,
					TargetBatchSize:      bestB,
				},
				PerformanceEstimate: PerformanceEstimate{
					CalibrationStatus:     calStatus,
					ConfidenceBandPct:     mult.Band,
					TTFTP50Ms:             round1(bestTTFT50 * 1000.0),
					TTFTP95Ms:             round1(bestTTFT95 * 1000.0),
					ITLP95Ms:              round1(bestITL * 1000.0),
					ReplicaDecodeTokS:     math.Round(bestThetaDec),
					FleetActiveDecodeTokS: math.Round(bestThetaDec * float64(bestRActive)),
					ColdStartS:            round1(tCold),
				},
				Intervals90Pct: &PredictionIntervals{
					DecodeTokS: [2]float64{round1(bestThetaDec * (1.0 - bandFrac)), round1(bestThetaDec * (1.0 + bandFrac))},
					PeakMemGB:  [2]float64{round2(peakMemEst * (1.0 - bandFrac/2.0)), round2(peakMemEst * (1.0 + bandFrac/2.0))},
				},
				EconomicsUSD: econSummary,
				Warnings:     warnings,
				PolicyStatus: verdict.Status,
				WaiverUsed:   verdict.WaiverUsed,
				SLOMet:       sloMet,
			})
		}
	}

	if len(results) == 0 && bestPruneReason != "" {
		pruned = append(pruned, PrunedEntry{
			WorkloadID: prof.ID,
			ModelID:    model.ID,
			Reason:     bestPruneReason,
			Detail:     bestPruneDetail,
		})
	}
	return results, blocked, waivers, pruned
}
