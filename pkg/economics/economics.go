// Package economics implements hardware selector matching, CapEx/OpEx/lease TCO,
// request-rate-bounded cost per 1M tokens, and API break-even calculations.
package economics

import (
	"fmt"
	"math"
	"strings"

	"github.com/machugram/inform/pkg/fleet"
	"github.com/machugram/inform/pkg/yaml"
)

type EconomicsSpec struct {
	Name                 string         `json:"name"`
	Currency             string         `json:"currency"`
	CapExDefaults        CapExDefaults  `json:"capex_defaults"`
	HardwareCosts        []HardwareCost `json:"hardware_costs"`
	Baselines            []BaselineAPI  `json:"baselines,omitempty"`
	UtilizationScenarios []float64      `json:"utilization_scenarios,omitempty"`
}

type CapExDefaults struct {
	DepreciationYears            int     `json:"depreciation_years"`
	WACCPct                      float64 `json:"wacc_pct"`
	AnnualHardwareMaintenancePct float64 `json:"annual_hardware_maintenance_pct"`
	PUE                          float64 `json:"pue"`
	ElectricityCostPerKWh        float64 `json:"electricity_cost_per_kwh"`
	ColocationCostPerKWMonth     float64 `json:"colocation_cost_per_kw_month"`
	OpsFTEAnnualCost             float64 `json:"ops_fte_annual_cost"`
	NodesManagedPerFTE           float64 `json:"nodes_managed_per_fte"`
}

type HardwareCost struct {
	PoolID       string        `json:"pool_id,omitempty"`
	Chip         string        `json:"chip,omitempty"`
	VRAMGB       float64       `json:"vram_gb,omitempty"`
	FormFactor   string        `json:"form_factor,omitempty"`
	GPUsPerNode  int           `json:"gpus_per_node,omitempty"`
	Provider     string        `json:"provider,omitempty"`
	PricingModel string        `json:"pricing_model"` // on_prem_capex | hourly_lease
	CapEx        *CapExPricing `json:"capex,omitempty"`
	Lease        *LeasePricing `json:"lease,omitempty"`
}

type CapExPricing struct {
	NodePurchaseCost float64 `json:"node_purchase_cost"`
	NodeTDPKW        float64 `json:"node_tdp_kw"`
}

type LeasePricing struct {
	GPUHourlyRate         float64 `json:"gpu_hourly_rate,omitempty"`
	NodeHourlyRate        float64 `json:"node_hourly_rate,omitempty"`
	CommitmentDiscountPct float64 `json:"commitment_discount_pct"`
}

type BaselineAPI struct {
	ID                     string  `json:"id"`
	InputPer1MTokens       float64 `json:"input_per_1m_tokens"`
	OutputPer1MTokens      float64 `json:"output_per_1m_tokens"`
	CachedInputPer1MTokens float64 `json:"cached_input_per_1m_tokens"`
}

// ParseYAML decodes and validates a flat EconomicsSpec manifest.
func ParseYAML(data []byte) (*EconomicsSpec, error) {
	var e EconomicsSpec
	if err := yaml.Unmarshal(data, &e); err != nil {
		return nil, fmt.Errorf("parse economics.yaml: %w", err)
	}
	for _, u := range e.UtilizationScenarios {
		if u <= 0.0 || u > 1.0 {
			return nil, fmt.Errorf("utilization_scenarios value %.4f out of (0.0, 1.0]", u)
		}
	}
	for i, hc := range e.HardwareCosts {
		switch hc.PricingModel {
		case "on_prem_capex":
			if hc.CapEx == nil {
				return nil, fmt.Errorf("hardware_costs[%d]: pricing_model=on_prem_capex missing capex block", i)
			}
			if hc.CapEx.NodePurchaseCost < 0 || hc.CapEx.NodeTDPKW < 0 {
				return nil, fmt.Errorf("hardware_costs[%d]: capex cost/tdp cannot be negative", i)
			}
			if e.CapExDefaults.DepreciationYears <= 0 {
				return nil, fmt.Errorf("capex_defaults.depreciation_years must be > 0 for on_prem_capex")
			}
		case "hourly_lease":
			if hc.Lease == nil {
				return nil, fmt.Errorf("hardware_costs[%d]: pricing_model=hourly_lease missing lease block", i)
			}
			if hc.Lease.GPUHourlyRate < 0 || hc.Lease.NodeHourlyRate < 0 {
				return nil, fmt.Errorf("hardware_costs[%d]: lease hourly rates cannot be negative", i)
			}
			if hc.Lease.CommitmentDiscountPct < 0 || hc.Lease.CommitmentDiscountPct >= 100 {
				return nil, fmt.Errorf("hardware_costs[%d]: commitment_discount_pct %.2f out of [0, 100)", i, hc.Lease.CommitmentDiscountPct)
			}
		}
	}
	return &e, nil
}

// MatchPool matches a NodePool to its most-specific HardwareCost entry.
func (e *EconomicsSpec) MatchPool(pool *fleet.NodePool) (*HardwareCost, error) {
	if e == nil {
		return nil, nil
	}
	var best *HardwareCost
	bestScore := -1
	tie := false

	for i := range e.HardwareCosts {
		hc := &e.HardwareCosts[i]
		score := matchScore(hc, pool)
		if score < 0 {
			continue
		}
		if score > bestScore {
			bestScore = score
			best = hc
			tie = false
		} else if score == bestScore {
			tie = true
		}
	}
	if best == nil {
		return nil, fmt.Errorf("no hardware_costs entry matches pool %q", pool.ID)
	}
	if tie {
		return nil, fmt.Errorf("ambiguous hardware_costs match (tie score=%d) for pool %q", bestScore, pool.ID)
	}
	return best, nil
}

func matchScore(hc *HardwareCost, pool *fleet.NodePool) int {
	if hc.PoolID != "" {
		if hc.PoolID != pool.ID {
			return -1
		}
		if hc.Provider != "" && !strings.EqualFold(hc.Provider, pool.Provider) {
			return -1
		}
		score := 100
		if hc.Provider != "" {
			score += 5
		}
		return score
	}

	if pool.GPU == nil {
		return -1
	}
	if hc.Chip == "" || !strings.EqualFold(hc.Chip, pool.GPU.Chip) {
		return -1
	}
	if hc.VRAMGB > 0 && math.Abs(hc.VRAMGB-pool.GPU.VRAMGB) > 1.5 {
		return -1
	}
	if hc.FormFactor != "" && !strings.EqualFold(hc.FormFactor, pool.GPU.FormFactor) {
		return -1
	}
	if hc.GPUsPerNode > 0 && hc.GPUsPerNode != pool.GPU.Count {
		return -1
	}
	if hc.Provider != "" && !strings.EqualFold(hc.Provider, pool.Provider) {
		return -1
	}

	score := 10
	if hc.VRAMGB > 0 {
		score += 4
	}
	if hc.FormFactor != "" {
		score += 2
	}
	if hc.GPUsPerNode > 0 {
		score += 2
	}
	if hc.Provider != "" {
		score += 2
	}
	return score
}

// MonthlyNodeCost implements RFC-0001 §5.6 CapEx + OpEx and hourly lease formulas.
func (e *EconomicsSpec) MonthlyNodeCost(hc *HardwareCost, gpusPerNode int) (float64, error) {
	if hc == nil {
		return 0, nil
	}
	switch hc.PricingModel {
	case "on_prem_capex":
		if hc.CapEx == nil {
			return 0, fmt.Errorf("pricing_model=on_prem_capex missing capex block")
		}
		d := e.CapExDefaults
		K := hc.CapEx.NodePurchaseCost
		nMonths := float64(d.DepreciationYears * 12)
		rMo := (d.WACCPct / 100.0) / 12.0
		var capexMo float64
		if rMo == 0 {
			capexMo = K / nMonths
		} else {
			pow := math.Pow(1.0+rMo, nMonths)
			capexMo = K * (rMo * pow) / (pow - 1.0)
		}
		maintMo := K * (d.AnnualHardwareMaintenancePct / 100.0) / 12.0
		powerColoMo := hc.CapEx.NodeTDPKW * d.PUE * (730.0*d.ElectricityCostPerKWh + d.ColocationCostPerKWMonth)
		fteMo := 0.0
		if d.NodesManagedPerFTE > 0 {
			fteMo = d.OpsFTEAnnualCost / (12.0 * d.NodesManagedPerFTE)
		}
		return capexMo + maintMo + powerColoMo + fteMo, nil
	case "hourly_lease":
		if hc.Lease == nil {
			return 0, fmt.Errorf("pricing_model=hourly_lease missing lease block")
		}
		disc := hc.Lease.CommitmentDiscountPct / 100.0
		if hc.Lease.NodeHourlyRate > 0 {
			return 730.0 * hc.Lease.NodeHourlyRate * (1.0 - disc), nil
		}
		if gpusPerNode <= 0 {
			return 0, fmt.Errorf("pricing_model=hourly_lease requires node_hourly_rate for CPU-only pools")
		}
		return 730.0 * float64(gpusPerNode) * hc.Lease.GPUHourlyRate * (1.0 - disc), nil
	default:
		return 0, fmt.Errorf("unsupported pricing_model %q", hc.PricingModel)
	}
}

// BlendedAPICostPer1M computes effective API baseline price per 1M blended tokens.
func BlendedAPICostPer1M(b BaselineAPI, avgIn, avgOut, rhoEff float64) float64 {
	total := avgIn + avgOut
	if total <= 0 {
		return 0
	}
	return (avgIn*(1.0-rhoEff)*b.InputPer1MTokens + avgIn*rhoEff*b.CachedInputPer1MTokens + avgOut*b.OutputPer1MTokens) / total
}
