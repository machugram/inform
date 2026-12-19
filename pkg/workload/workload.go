// Package workload models inference traffic profiles, compound AI DAG chains,
// resilience overrides, and validation invariants.
package workload

import (
	"fmt"

	"github.com/machugram/inform/pkg/yaml"
)

type WorkloadSpec struct {
	Name     string    `json:"name"`
	Defaults Defaults  `json:"defaults,omitempty"`
	Profiles []Profile `json:"profiles,omitempty"`
	Chains   []Chain   `json:"chains,omitempty"`
}

type Defaults struct {
	DeploymentSharing string           `json:"deployment_sharing,omitempty"` // dedicated | zone_shared
	SelectionPolicy   string           `json:"selection_policy,omitempty"`   // lowest_cost | per_model_compare
	Resilience        ResilienceConfig `json:"resilience,omitempty"`
}

type ResilienceConfig struct {
	AvailabilityTier   string  `json:"availability_tier,omitempty"` // none | dev | n_plus_1 | active_active_2n
	FailureDomainScope string  `json:"failure_domain_scope,omitempty"`
	TargetHeadroomPct  float64 `json:"target_headroom_pct,omitempty"`
	MaxColdStartS      float64 `json:"max_cold_start_s,omitempty"`
	KVSizingQuantile   string  `json:"kv_sizing_quantile,omitempty"` // p50 | p95
}

type Profile struct {
	ID                   string            `json:"id"`
	Class                string            `json:"class"` // interactive | agentic | batch
	Zone                 string            `json:"zone,omitempty"`
	DeploymentSharing    string            `json:"deployment_sharing,omitempty"`
	SelectionPolicy      string            `json:"selection_policy,omitempty"`
	BaselineRefs         []string          `json:"baseline_refs,omitempty"`
	Resilience           *ResilienceConfig `json:"resilience,omitempty"`
	Traffic              TrafficConfig     `json:"traffic"`
	Tokens               TokenConfig       `json:"tokens"`
	Caching              CachingConfig     `json:"caching,omitempty"`
	SLO                  SLOConfig         `json:"slo"`
	CapabilitiesRequired []string          `json:"capabilities_required,omitempty"`
	Models               []string          `json:"models"`
}

type TrafficConfig struct {
	RPS                    float64 `json:"rps,omitempty"`
	SessionArrivalRateRPS  float64 `json:"session_arrival_rate_rps,omitempty"`
	TurnsPerSession        int     `json:"turns_per_session,omitempty"`
	Peak                   float64 `json:"peak,omitempty"`
	TotalRequestsPerWindow float64 `json:"total_requests_per_window,omitempty"`
	CompletionWindowHours  float64 `json:"completion_window_hours,omitempty"`
	Concurrency            int     `json:"concurrency,omitempty"`
}

type TokenConfig struct {
	InputP50      int `json:"input_p50"`
	InputP95      int `json:"input_p95"`
	OutputP50     int `json:"output_p50"`
	OutputP95     int `json:"output_p95"`
	MaxContextLen int `json:"max_context_len"`
}

type CachingConfig struct {
	PrefixHit   float64 `json:"prefix_hit,omitempty"`
	IntraTenant float64 `json:"intra_tenant,omitempty"`
	Routing     string  `json:"routing,omitempty"` // "" | prefix_aware | round_robin
}

type SLOConfig struct {
	TTFTP95Ms   float64 `json:"ttft_p95_ms,omitempty"`
	ITLP95Ms    float64 `json:"itl_p95_ms,omitempty"`
	BudgetP95Ms float64 `json:"budget_p95_ms,omitempty"`
}

type Chain struct {
	ID                  string            `json:"id"`
	Zone                string            `json:"zone,omitempty"`
	EntryArrivalRateRPS float64           `json:"entry_arrival_rate_rps"`
	EndToEndSLOMs       float64           `json:"end_to_end_slo_ms"`
	Resilience          *ResilienceConfig `json:"resilience,omitempty"`
	Stages              []ChainStage      `json:"stages"`
}

type ChainStage struct {
	ID                    string        `json:"id"`
	Type                  string        `json:"type"` // cpu_logic | model_embedding | model_reranker | model_llm
	DependsOn             []string      `json:"depends_on"`
	FanoutMultiplier      float64       `json:"fanout_multiplier"`
	CPUCoresPerReplica    int           `json:"cpu_cores_per_replica,omitempty"`
	RAMGBPerReplica       float64       `json:"ram_gb_per_replica,omitempty"`
	EstimatedLatencyP95Ms float64       `json:"estimated_latency_p95_ms,omitempty"`
	ReplicaRPSCapacity    float64       `json:"replica_rps_capacity,omitempty"`
	Models                []string      `json:"models,omitempty"`
	TokensPerCall         int           `json:"tokens_per_call,omitempty"`
	Tokens                *TokenConfig  `json:"tokens,omitempty"`
	Caching               CachingConfig `json:"caching,omitempty"`
	SLO                   SLOConfig     `json:"slo,omitempty"`
	RPCOverheadMs         float64       `json:"rpc_overhead_ms,omitempty"`
}

// ParseYAML decodes and validates a flat WorkloadSpec manifest.
func ParseYAML(data []byte) (*WorkloadSpec, error) {
	var w WorkloadSpec
	if err := yaml.Unmarshal(data, &w); err != nil {
		return nil, fmt.Errorf("parse workload.yaml: %w", err)
	}
	if err := w.Validate(); err != nil {
		return nil, err
	}
	return &w, nil
}

// EffectiveResilience merges defaults.resilience with per-profile overrides.
func (w *WorkloadSpec) EffectiveResilience(override *ResilienceConfig, isLocal bool) ResilienceConfig {
	res := w.Defaults.Resilience
	if res.AvailabilityTier == "" {
		if isLocal {
			res.AvailabilityTier = "none"
		} else {
			res.AvailabilityTier = "n_plus_1"
		}
	}
	if res.KVSizingQuantile == "" {
		res.KVSizingQuantile = "p95"
	}
	if res.MaxColdStartS <= 0 {
		res.MaxColdStartS = 90
	}
	if override != nil {
		if override.AvailabilityTier != "" {
			res.AvailabilityTier = override.AvailabilityTier
		}
		if override.FailureDomainScope != "" {
			res.FailureDomainScope = override.FailureDomainScope
		}
		if override.TargetHeadroomPct > 0 {
			res.TargetHeadroomPct = override.TargetHeadroomPct
		}
		if override.MaxColdStartS > 0 {
			res.MaxColdStartS = override.MaxColdStartS
		}
		if override.KVSizingQuantile != "" {
			res.KVSizingQuantile = override.KVSizingQuantile
		}
	}
	return res
}

// EffectiveSelectionPolicy returns profile selection policy or defaults.
func (w *WorkloadSpec) EffectiveSelectionPolicy(p *Profile) string {
	if p.SelectionPolicy != "" {
		return p.SelectionPolicy
	}
	if w.Defaults.SelectionPolicy != "" {
		return w.Defaults.SelectionPolicy
	}
	return "per_model_compare"
}

// EffectiveSharing returns dedicated or zone_shared.
func (w *WorkloadSpec) EffectiveSharing(p *Profile) string {
	if p.DeploymentSharing != "" {
		return p.DeploymentSharing
	}
	if w.Defaults.DeploymentSharing != "" {
		return w.Defaults.DeploymentSharing
	}
	return "dedicated"
}

// EffectiveArrivalRPS returns average and peak RPS for a profile.
func (p *Profile) EffectiveArrivalRPS() (avg float64, peak float64) {
	mult := p.Traffic.Peak
	if mult <= 0 {
		mult = 1.0
	}
	switch {
	case p.Traffic.SessionArrivalRateRPS > 0:
		turns := p.Traffic.TurnsPerSession
		if turns <= 0 {
			turns = 1
		}
		avg = p.Traffic.SessionArrivalRateRPS * float64(turns)
		peak = avg * mult
	case p.Traffic.RPS > 0:
		avg = p.Traffic.RPS
		peak = avg * mult
	case p.Traffic.TotalRequestsPerWindow > 0 && p.Traffic.CompletionWindowHours > 0:
		avg = p.Traffic.TotalRequestsPerWindow / (p.Traffic.CompletionWindowHours * 3600.0)
		peak = avg
	default:
		avg = 0
		peak = 0
	}
	return avg, peak
}

// Validate checks token bounds, traffic/cache/resilience invariants, and acyclic DAG invariants.
func (w *WorkloadSpec) Validate() error {
	if len(w.Profiles) == 0 && len(w.Chains) == 0 {
		return fmt.Errorf("workload must define at least one profile or chain")
	}
	if w.Defaults.Resilience.TargetHeadroomPct < 0 || w.Defaults.Resilience.TargetHeadroomPct >= 95 {
		return fmt.Errorf("defaults.resilience.target_headroom_pct %.2f out of [0, 95)", w.Defaults.Resilience.TargetHeadroomPct)
	}
	seenProfiles := make(map[string]bool, len(w.Profiles))
	for _, p := range w.Profiles {
		if p.ID == "" {
			return fmt.Errorf("profile id is required")
		}
		if seenProfiles[p.ID] {
			return fmt.Errorf("duplicate profile id %q", p.ID)
		}
		seenProfiles[p.ID] = true
		if p.Tokens.MaxContextLen <= 0 {
			return fmt.Errorf("profile %s: max_context_len must be > 0", p.ID)
		}
		if p.Tokens.InputP50 < 0 || p.Tokens.InputP95 < 0 || p.Tokens.OutputP50 < 0 || p.Tokens.OutputP95 < 0 {
			return fmt.Errorf("profile %s: token lengths cannot be negative", p.ID)
		}
		if p.Tokens.InputP95+p.Tokens.OutputP95 > p.Tokens.MaxContextLen {
			return fmt.Errorf("profile %s: input_p95 (%d) + output_p95 (%d) exceeds max_context_len (%d)",
				p.ID, p.Tokens.InputP95, p.Tokens.OutputP95, p.Tokens.MaxContextLen)
		}
		if p.Traffic.RPS < 0 || p.Traffic.SessionArrivalRateRPS < 0 || p.Traffic.Peak < 0 ||
			p.Traffic.TotalRequestsPerWindow < 0 || p.Traffic.CompletionWindowHours < 0 || p.Traffic.Concurrency < 0 {
			return fmt.Errorf("profile %s: traffic values cannot be negative", p.ID)
		}
		if p.Caching.PrefixHit < 0 || p.Caching.PrefixHit > 1 || p.Caching.IntraTenant < 0 || p.Caching.IntraTenant > 1 {
			return fmt.Errorf("profile %s: caching probabilities must be within [0, 1]", p.ID)
		}
		if p.Caching.Routing != "" && p.Caching.Routing != "prefix_aware" && p.Caching.Routing != "round_robin" {
			return fmt.Errorf("profile %s: caching.routing %q must be prefix_aware or round_robin", p.ID, p.Caching.Routing)
		}
		if p.SLO.TTFTP95Ms < 0 || p.SLO.ITLP95Ms < 0 || p.SLO.BudgetP95Ms < 0 {
			return fmt.Errorf("profile %s: slo values cannot be negative", p.ID)
		}
		if p.Resilience != nil && (p.Resilience.TargetHeadroomPct < 0 || p.Resilience.TargetHeadroomPct >= 95) {
			return fmt.Errorf("profile %s: resilience.target_headroom_pct %.2f out of [0, 95)", p.ID, p.Resilience.TargetHeadroomPct)
		}
		if len(p.Models) == 0 {
			return fmt.Errorf("profile %s: models cannot be empty", p.ID)
		}
	}
	seenChains := make(map[string]bool, len(w.Chains))
	for _, c := range w.Chains {
		if c.ID == "" {
			return fmt.Errorf("chain id is required")
		}
		if seenChains[c.ID] {
			return fmt.Errorf("duplicate chain id %q", c.ID)
		}
		seenChains[c.ID] = true
		if len(c.Stages) == 0 {
			return fmt.Errorf("chain %s: stages cannot be empty", c.ID)
		}
		if c.EntryArrivalRateRPS <= 0 {
			return fmt.Errorf("chain %s: entry_arrival_rate_rps must be > 0", c.ID)
		}
		if c.EndToEndSLOMs <= 0 {
			return fmt.Errorf("chain %s: end_to_end_slo_ms must be > 0", c.ID)
		}
		if _, err := TopologicalOrder(c.Stages); err != nil {
			return fmt.Errorf("chain %s: %w", c.ID, err)
		}
	}
	return nil
}

// TopologicalOrder validates DAG acyclicity and returns stage indices in topological order.
func TopologicalOrder(stages []ChainStage) ([]int, error) {
	byID := make(map[string]int, len(stages))
	for i, s := range stages {
		if s.ID == "" {
			return nil, fmt.Errorf("stage missing id")
		}
		if _, dup := byID[s.ID]; dup {
			return nil, fmt.Errorf("duplicate stage id %q", s.ID)
		}
		byID[s.ID] = i
	}
	inDeg := make([]int, len(stages))
	children := make([][]int, len(stages))
	for i, s := range stages {
		for _, dep := range s.DependsOn {
			pIdx, ok := byID[dep]
			if !ok {
				return nil, fmt.Errorf("stage %s depends on unknown stage %q", s.ID, dep)
			}
			children[pIdx] = append(children[pIdx], i)
			inDeg[i]++
		}
	}
	var q []int
	for i, d := range inDeg {
		if d == 0 {
			q = append(q, i)
		}
	}
	order := make([]int, 0, len(stages))
	for len(q) > 0 {
		u := q[0]
		q = q[1:]
		order = append(order, u)
		for _, v := range children[u] {
			inDeg[v]--
			if inDeg[v] == 0 {
				q = append(q, v)
			}
		}
	}
	if len(order) != len(stages) {
		return nil, fmt.Errorf("cycle detected in chain stages")
	}
	return order, nil
}
