package solver

import (
	"fmt"
	"math"

	"github.com/machugram/inform/pkg/fleet"
	"github.com/machugram/inform/pkg/policy"
	"github.com/machugram/inform/pkg/workload"
)

// ChainRecommendation captures solved critical-path latency and per-stage sizing.
type ChainRecommendation struct {
	ChainID        string                `json:"chain_id"`
	IsolationZone  string                `json:"isolation_zone"`
	CriticalPathMs float64               `json:"critical_path_p95_ms"`
	EndToEndSLOMs  float64               `json:"end_to_end_slo_ms"`
	FitsSLO        bool                  `json:"fits_slo"`
	Stages         []StageRecommendation `json:"stages"`
}

type StageRecommendation struct {
	StageID          string  `json:"stage_id"`
	Type             string  `json:"type"`
	PoolID           string  `json:"pool_id"`
	SelectedModel    string  `json:"selected_model,omitempty"`
	Engine           string  `json:"engine,omitempty"`
	Quantization     string  `json:"quantization,omitempty"`
	ArrivalRPS       float64 `json:"arrival_rps"`
	ReplicasTotal    int     `json:"replicas_total"`
	NodesAllocated   int     `json:"nodes_allocated"`
	StageLatencyMs   float64 `json:"stage_p95_ms"`
	InfeasibleReason string  `json:"infeasible_reason,omitempty"`
}

func solveChains(req SolveRequest, poolUsage map[string]*PoolSummary) ([]ChainRecommendation, error) {
	if len(req.Workload.Chains) == 0 {
		return nil, nil
	}
	isLocal := req.Fleet.Environment == "local_workstation"
	var out []ChainRecommendation

	for _, ch := range req.Workload.Chains {
		order, err := workload.TopologicalOrder(ch.Stages)
		if err != nil {
			return nil, fmt.Errorf("chain %s: %w", ch.ID, err)
		}
		resCfg := req.Workload.EffectiveResilience(ch.Resilience, isLocal)
		cumPath := make(map[string]float64, len(ch.Stages))
		var stageRecs []StageRecommendation
		chainPoolGPUs := make(map[string]int)
		chainPoolRefs := make(map[string]*fleet.NodePool)
		allStagesFeasible := true

		for _, idx := range order {
			st := ch.Stages[idx]
			maxParent := 0.0
			for _, dep := range st.DependsOn {
				if cumPath[dep] > maxParent {
					maxParent = cumPath[dep]
				}
			}
			fan := st.FanoutMultiplier
			if fan <= 0 {
				fan = 1.0
			}
			// fanout_multiplier is defined relative to the chain entry arrival rate.
			effRPS := ch.EntryArrivalRateRPS * fan

			switch st.Type {
			case "cpu_logic":
				pool := findBestCPUPool(req.Fleet, poolUsage, ch.Zone, isLocal)
				if pool == nil {
					return nil, fmt.Errorf("chain %s stage %s: no matching CPU pool in zone %q", ch.ID, st.ID, ch.Zone)
				}
				capRPS := st.ReplicaRPSCapacity
				if capRPS <= 0 {
					capRPS = 100
				}
				rActive := int(math.Ceil(effRPS / capRPS))
				rTotal := applyHA(rActive, pool, resCfg)
				coresPerNode := pool.CPU.Cores
				if coresPerNode <= 0 {
					coresPerNode = 64
				}
				reqCores := rTotal * maxInt(st.CPUCoresPerReplica, 1, 1)
				nodesCores := int(math.Ceil(float64(reqCores) / float64(coresPerNode)))
				nodesRAM := 0
				if st.RAMGBPerReplica > 0 && pool.CPU.RAMGB > 0 {
					reqRAM := float64(rTotal) * st.RAMGBPerReplica
					nodesRAM = int(math.Ceil(reqRAM / pool.CPU.RAMGB))
				}
				nodes := maxInt(nodesCores, nodesRAM, 1)
				lat := st.EstimatedLatencyP95Ms + st.RPCOverheadMs
				cumPath[st.ID] = maxParent + lat

				if ps := poolUsage[pool.ID]; ps != nil {
					ps.NodesAllocated += nodes
					ps.AssignedWorkloads = appendUnique(ps.AssignedWorkloads, ch.ID)
				}
				stageRecs = append(stageRecs, StageRecommendation{
					StageID:        st.ID,
					Type:           st.Type,
					PoolID:         pool.ID,
					ArrivalRPS:     round1(effRPS),
					ReplicasTotal:  rTotal,
					NodesAllocated: nodes,
					StageLatencyMs: round1(lat),
				})

			default:
				// model_embedding | model_reranker | model_llm
				gpuPools := matchingGPUPools(req.Fleet, poolUsage, ch.Zone, isLocal)
				if len(gpuPools) == 0 {
					return nil, fmt.Errorf("chain %s stage %s: no matching GPU pool in zone %q", ch.ID, st.ID, ch.Zone)
				}
				pool := gpuPools[0]
				rActive := 1
				stageGPUs := 1
				nodes := 1
				lat := st.SLO.BudgetP95Ms + st.RPCOverheadMs
				var selModel, selEngine, selQuant, infeasibleReason string

				if st.Type == "model_llm" && st.Tokens != nil && len(st.Models) > 0 {
					synthProf := workload.Profile{
						ID:      ch.ID + "/" + st.ID,
						Class:   "interactive",
						Zone:    ch.Zone,
						Traffic: workload.TrafficConfig{RPS: effRPS, Peak: 1.0},
						Tokens:  *st.Tokens,
						Caching: st.Caching,
						SLO:     workload.SLOConfig{TTFTP95Ms: st.SLO.BudgetP95Ms, ITLP95Ms: 0},
						Models:  st.Models,
					}
					var passCands, waiverCands []Recommendation
					for _, p := range gpuPools {
						accel, err := p.ResolveAcceleratorSpecs(req.Catalog)
						if err != nil || accel == nil {
							continue
						}
						for _, mID := range st.Models {
							m, ok := req.Catalog.GetModel(mID)
							if !ok || m.MaxPositionEmbeddings < st.Tokens.MaxContextLen {
								continue
							}
							cands, _, _, _ := evaluatePoolModel(req, p, accel, m, &synthProf, resCfg, isLocal)
							for _, c := range cands {
								if c.PolicyStatus == "PASS" {
									passCands = append(passCands, c)
								} else if c.PolicyStatus == "WAIVER_REQUIRED" {
									waiverCands = append(waiverCands, c)
								}
							}
						}
					}
					chosenPool := passCands
					if len(chosenPool) == 0 {
						chosenPool = waiverCands
					}
					if len(chosenPool) > 0 {
						sortRecommendations(chosenPool, req.Catalog, req.Economics != nil)
						pick := chosenPool[0]
						for _, c := range chosenPool {
							if ps := poolUsage[c.Placement.PoolID]; ps != nil {
								projGPUs := chainPoolGPUs[c.Placement.PoolID] + c.Placement.TotalGPUsAllocated
								pRef := findPoolByID(req.Fleet, c.Placement.PoolID)
								if pRef != nil && pRef.GPU != nil {
									needNodes := int(math.Ceil(float64(projGPUs) / float64(maxInt(pRef.GPU.Count, 1, 1))))
									if ps.NodesAllocated+needNodes <= ps.NodesTotal {
										pick = c
										break
									}
								}
							}
						}
						if pRef := findPoolByID(req.Fleet, pick.Placement.PoolID); pRef != nil {
							pool = pRef
						}
						nodes = pick.Placement.NodesAllocated
						rActive = pick.Placement.ReplicasHATotal
						stageGPUs = pick.Placement.TotalGPUsAllocated
						lat = pick.PerformanceEstimate.TTFTP95Ms + st.RPCOverheadMs
						selModel = pick.SelectedModel.ID
						selEngine = pick.Placement.Engine
						selQuant = pick.SelectedModel.Quantization
					} else {
						allStagesFeasible = false
						infeasibleReason = "STAGE_INFEASIBLE"
						rActive = 0
						stageGPUs = 0
						nodes = 0
					}
				} else {
					// Compact embedder/reranker replica estimate scaled by fanout arrival rate, gated by policy.
					if len(st.Models) > 0 {
						selModel = st.Models[0]
					}
					selEngine = "vllm"
					selQuant = "bf16"
					if req.Policy != nil && len(st.Models) > 0 {
						foundPass := false
						engPrefs := []string{"sglang", "vllm"}
						qPrefs := []string{"bf16", "fp8", "fp16"}
					searchEmbed:
						for _, wantClean := range []bool{true, false} {
							for _, mID := range st.Models {
								m, ok := req.Catalog.GetModel(mID)
								if !ok {
									continue
								}
								for _, engName := range engPrefs {
									for _, qFmt := range qPrefs {
										v := policy.Evaluate(req.Policy, req.Waivers, policy.CandidateInput{
											WorkloadID:       ch.ID + "/" + st.ID,
											IsolationZone:    ch.Zone,
											AvailabilityTier: resCfg.AvailabilityTier,
											Model:            *m,
											WeightFormat:     qFmt,
											KVDtype:          "bf16",
											Engine:           engName,
										}, req.Now)
										if v.Status == "PASS" && (!wantClean || !v.WaiverUsed) {
											selModel = mID
											selEngine = engName
											selQuant = qFmt
											foundPass = true
											break searchEmbed
										}
									}
								}
							}
						}
						if !foundPass {
							allStagesFeasible = false
							infeasibleReason = "STAGE_POLICY_BLOCKED"
						}
					}
					if infeasibleReason == "" {
						rActive = int(math.Ceil(effRPS / 150.0))
						if rActive < 1 {
							rActive = 1
						}
						rTotal := applyHA(rActive, pool, resCfg)
						nodes = int(math.Ceil(float64(rTotal) / float64(maxInt(pool.GPU.Count, 1, 1))))
						rActive = rTotal
						stageGPUs = rTotal
					} else {
						rActive = 0
						stageGPUs = 0
						nodes = 0
					}
				}

				cumPath[st.ID] = maxParent + lat
				if stageGPUs > 0 {
					chainPoolGPUs[pool.ID] += stageGPUs
					chainPoolRefs[pool.ID] = pool
					if ps := poolUsage[pool.ID]; ps != nil {
						ps.AssignedWorkloads = appendUnique(ps.AssignedWorkloads, ch.ID)
					}
				}
				stageRecs = append(stageRecs, StageRecommendation{
					StageID:          st.ID,
					Type:             st.Type,
					PoolID:           pool.ID,
					SelectedModel:    selModel,
					Engine:           selEngine,
					Quantization:     selQuant,
					ArrivalRPS:       round1(effRPS),
					ReplicasTotal:    rActive,
					NodesAllocated:   nodes,
					StageLatencyMs:   round1(lat),
					InfeasibleReason: infeasibleReason,
				})
			}
		}

		for poolID, totalGPUs := range chainPoolGPUs {
			pool := chainPoolRefs[poolID]
			ps := poolUsage[poolID]
			if pool == nil || ps == nil || pool.GPU == nil {
				continue
			}
			gpusPerNode := maxInt(pool.GPU.Count, 1, 1)
			nodesNeeded := int(math.Ceil(float64(totalGPUs) / float64(gpusPerNode)))
			ps.GPUsAllocated += totalGPUs
			ps.GPUsStranded += nodesNeeded*gpusPerNode - totalGPUs
			ps.NodesAllocated += nodesNeeded
		}

		crit := 0.0
		for _, v := range cumPath {
			if v > crit {
				crit = v
			}
		}
		out = append(out, ChainRecommendation{
			ChainID:        ch.ID,
			IsolationZone:  ch.Zone,
			CriticalPathMs: round1(crit),
			EndToEndSLOMs:  ch.EndToEndSLOMs,
			FitsSLO:        allStagesFeasible && crit <= ch.EndToEndSLOMs,
			Stages:         stageRecs,
		})
	}
	return out, nil
}

func findPoolByID(fl *fleet.Fleet, id string) *fleet.NodePool {
	for i := range fl.Pools {
		if fl.Pools[i].ID == id {
			return &fl.Pools[i]
		}
	}
	return nil
}

func findBestCPUPool(fl *fleet.Fleet, poolUsage map[string]*PoolSummary, zone string, isLocal bool) *fleet.NodePool {
	var fallback *fleet.NodePool
	for i := range fl.Pools {
		p := &fl.Pools[i]
		if p.GPU == nil && (isLocal || zone == "" || p.Zone == zone) {
			if fallback == nil {
				fallback = p
			}
			if ps := poolUsage[p.ID]; ps != nil && ps.NodesAllocated < ps.NodesTotal {
				return p
			}
		}
	}
	if fallback != nil {
		return fallback
	}
	for i := range fl.Pools {
		p := &fl.Pools[i]
		if isLocal || zone == "" || p.Zone == zone {
			return p
		}
	}
	return nil
}

func matchingGPUPools(fl *fleet.Fleet, poolUsage map[string]*PoolSummary, zone string, isLocal bool) []*fleet.NodePool {
	var withFree, full []*fleet.NodePool
	for i := range fl.Pools {
		p := &fl.Pools[i]
		if p.GPU == nil || !(isLocal || zone == "" || p.Zone == zone) {
			continue
		}
		if ps := poolUsage[p.ID]; ps != nil && ps.NodesAllocated < ps.NodesTotal {
			withFree = append(withFree, p)
		} else {
			full = append(full, p)
		}
	}
	return append(withFree, full...)
}

func applyHA(rActive int, pool *fleet.NodePool, resCfg workload.ResilienceConfig) int {
	dDomains := pool.FailureDomainCount()
	switch resCfg.AvailabilityTier {
	case "n_plus_1":
		avail := dDomains - 1 - pool.Resilience.MaxConcurrentDrainDomains
		if avail < 1 {
			avail = 1
		}
		return dDomains * int(math.Ceil(float64(rActive)/float64(avail)))
	case "active_active_2n":
		return 2 * rActive
	default:
		return rActive
	}
}
