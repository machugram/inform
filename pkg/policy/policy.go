// Package policy implements uniform GateList governance evaluation, expiring
// waivers (waivers.yaml), and built-in Rego rule matching.
//
// NOTE (v0.1 honesty): Waiver signature fields are checked for presence and
// expiry only — cryptographic ECDSA verification and a full embedded OPA/Rego
// VM are planned for v0.2. Verdict.Warnings surfaces these limits explicitly.
package policy

import (
	"fmt"
	"strings"
	"time"

	"github.com/machugram/inform/pkg/catalog"
	"github.com/machugram/inform/pkg/yaml"
)

type GateList struct {
	Allow          []string `json:"allow,omitempty"`
	WaiverRequired []string `json:"waiver_required,omitempty"`
	Deny           []string `json:"deny,omitempty"`
}

type GovernancePolicy struct {
	Name          string         `json:"name"`
	FrameworkRefs []string       `json:"framework_refs,omitempty"`
	Network       NetworkSpec    `json:"network,omitempty"`
	Licensing     LicensingSpec  `json:"licensing,omitempty"`
	Provenance    ProvenanceSpec `json:"provenance,omitempty"`
	Quantization  QuantSpec      `json:"quantization,omitempty"`
	Isolation     IsolationSpec  `json:"isolation,omitempty"`
	Deployment    DeploymentSpec `json:"deployment,omitempty"`
	OPARules      []OPARule      `json:"opa_rules,omitempty"`
}

type NetworkSpec struct {
	AllowOutbound        bool `json:"allow_outbound"`
	RequireSignedCatalog bool `json:"require_signed_catalog"`
}

type LicensingSpec struct {
	SPDX GateList `json:"spdx,omitempty"`
}

type ProvenanceSpec struct {
	Regions             GateList `json:"regions,omitempty"`
	RequirePinnedSHA256 bool     `json:"require_pinned_sha256"`
	RequireModelSBOM    bool     `json:"require_model_sbom"`
}

type QuantSpec struct {
	WeightFormats           GateList `json:"weight_formats,omitempty"`
	RequireEvalGateBelowFP8 bool     `json:"require_eval_gate_below_fp8"`
	KVDtypes                GateList `json:"kv_dtypes,omitempty"`
}

type IsolationSpec struct {
	EnforceZoneBoundaries       bool `json:"enforce_zone_boundaries"`
	AllowCrossTenantPrefixCache bool `json:"allow_cross_tenant_prefix_cache"`
	RequireDedicatedMIGOrNode   bool `json:"require_dedicated_mig_or_node"`
}

type DeploymentSpec struct {
	Engines          GateList `json:"engines,omitempty"`
	RequireHATierMin string   `json:"require_ha_tier_min,omitempty"`
}

type OPARule struct {
	ID          string `json:"id"`
	Description string `json:"description,omitempty"`
	Rego        string `json:"rego,omitempty"`
	File        string `json:"file,omitempty"`
}

type PolicyWaiverSet struct {
	Name    string   `json:"name"`
	Waivers []Waiver `json:"waivers"`
}

type Waiver struct {
	ID            string      `json:"id"`
	RuleID        string      `json:"rule_id"`
	Scope         WaiverScope `json:"scope"`
	Approver      string      `json:"approver"`
	Justification string      `json:"justification"`
	IssuedAt      string      `json:"issued_at"`
	ExpiresAt     string      `json:"expires_at"`
	Signature     Signature   `json:"signature"`
}

type WaiverScope struct {
	WorkloadID string `json:"workload_id"`
	ModelID    string `json:"model_id"`
}

type Signature struct {
	Algorithm string `json:"algorithm"`
	KeyID     string `json:"key_id"`
	SigB64    string `json:"sig_b64"`
}

type Reason struct {
	RuleID    string `json:"rule_id"`
	Framework string `json:"framework"`
	Message   string `json:"message"`
}

type CandidateInput struct {
	WorkloadID        string
	IsolationZone     string
	AvailabilityTier  string
	Model             catalog.ModelSpec
	WeightFormat      string
	KVDtype           string
	Engine            string
	CalibrationStatus string
}

type Verdict struct {
	Status     string   `json:"status"` // PASS | WAIVER_REQUIRED | FAIL
	WaiverUsed bool     `json:"waiver_used,omitempty"`
	Reasons    []Reason `json:"reasons,omitempty"`
	Warnings   []string `json:"warnings,omitempty"`
}

// ParseYAML decodes a flat, explicit GovernancePolicy manifest.
func ParseYAML(data []byte) (*GovernancePolicy, error) {
	var p GovernancePolicy
	if err := yaml.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("parse policy.yaml: %w", err)
	}
	return &p, nil
}

// ParseWaiversYAML decodes a flat PolicyWaiverSet manifest.
func ParseWaiversYAML(data []byte) (*PolicyWaiverSet, error) {
	var ws PolicyWaiverSet
	if err := yaml.Unmarshal(data, &ws); err != nil {
		return nil, fmt.Errorf("parse waivers.yaml: %w", err)
	}
	return &ws, nil
}

// Evaluate checks a candidate against declarative GateLists, built-in OPA v1 rules, and active waivers.
func Evaluate(pol *GovernancePolicy, waivers *PolicyWaiverSet, in CandidateInput, now time.Time) Verdict {
	if pol == nil {
		return Verdict{Status: "PASS"}
	}
	var failReasons []Reason
	var waiverReasons []Reason

	fwDefault := "ISO-42001"
	if len(pol.FrameworkRefs) > 0 {
		fwDefault = pol.FrameworkRefs[0]
	}

	// 1. Licensing SPDX GateList
	switch evalGate(pol.Licensing.SPDX, in.Model.LicenseSPDX) {
	case "DENY":
		failReasons = append(failReasons, Reason{
			RuleID:    "licensing.spdx.deny",
			Framework: "EU-AI-ACT",
			Message:   fmt.Sprintf("SPDX %s is explicitly denied", in.Model.LicenseSPDX),
		})
	case "WAIVER_REQUIRED":
		waiverReasons = append(waiverReasons, Reason{
			RuleID:    "licensing.spdx.waiver_required",
			Framework: "EU-AI-ACT",
			Message:   fmt.Sprintf("SPDX %s requires legal sign-off", in.Model.LicenseSPDX),
		})
	}

	// 2. Provenance Region + SHA256 + SBOM
	if pol.Provenance.RequirePinnedSHA256 && in.Model.WeightsSHA256 == "" {
		failReasons = append(failReasons, Reason{
			RuleID:    "provenance.require_pinned_sha256",
			Framework: "SOC2-TYPE2",
			Message:   fmt.Sprintf("Model %s lacks pinned weights_sha256 digest", in.Model.ID),
		})
	}
	if pol.Provenance.RequireModelSBOM && !in.Model.HasModelSBOM {
		failReasons = append(failReasons, Reason{
			RuleID:    "provenance.require_model_sbom",
			Framework: "NIST-AI-RMF",
			Message:   fmt.Sprintf("Model %s lacks verified model SBOM", in.Model.ID),
		})
	}
	if len(pol.Provenance.Regions.Allow) > 0 || len(pol.Provenance.Regions.Deny) > 0 {
		if st := evalGate(pol.Provenance.Regions, in.Model.OriginRegion); st == "DENY" {
			failReasons = append(failReasons, Reason{
				RuleID:    "provenance.regions.deny",
				Framework: fwDefault,
				Message:   fmt.Sprintf("Origin region %s is not permitted", in.Model.OriginRegion),
			})
		} else if st == "WAIVER_REQUIRED" {
			waiverReasons = append(waiverReasons, Reason{
				RuleID:    "provenance.regions.waiver_required",
				Framework: fwDefault,
				Message:   fmt.Sprintf("Origin region %s requires waiver", in.Model.OriginRegion),
			})
		}
	}

	// 3. Quantization GateList
	switch evalGate(pol.Quantization.WeightFormats, in.WeightFormat) {
	case "DENY":
		failReasons = append(failReasons, Reason{
			RuleID:    "quantization.weight_formats.deny",
			Framework: fwDefault,
			Message:   fmt.Sprintf("Weight format %s is denied by policy", in.WeightFormat),
		})
	case "WAIVER_REQUIRED":
		waiverReasons = append(waiverReasons, Reason{
			RuleID:    "quantization.weight_formats.waiver_required",
			Framework: fwDefault,
			Message:   fmt.Sprintf("Weight format %s requires accuracy eval gate & waiver", in.WeightFormat),
		})
	case "ALLOW":
		if pol.Quantization.RequireEvalGateBelowFP8 && isBelowFP8(in.WeightFormat) {
			waiverReasons = append(waiverReasons, Reason{
				RuleID:    "quantization.require_eval_gate_below_fp8",
				Framework: fwDefault,
				Message:   fmt.Sprintf("Sub-8bit weight format %s requires accuracy eval gate & waiver", in.WeightFormat),
			})
		}
	}
	if len(pol.Quantization.KVDtypes.Allow) > 0 || len(pol.Quantization.KVDtypes.Deny) > 0 {
		if evalGate(pol.Quantization.KVDtypes, in.KVDtype) == "DENY" {
			failReasons = append(failReasons, Reason{
				RuleID:    "quantization.kv_dtypes.deny",
				Framework: fwDefault,
				Message:   fmt.Sprintf("KV dtype %s is not permitted", in.KVDtype),
			})
		}
	}

	// 4. Deployment engines & HA min
	if len(pol.Deployment.Engines.Allow) > 0 || len(pol.Deployment.Engines.Deny) > 0 {
		if evalGate(pol.Deployment.Engines, in.Engine) == "DENY" {
			failReasons = append(failReasons, Reason{
				RuleID:    "deployment.engines.deny",
				Framework: fwDefault,
				Message:   fmt.Sprintf("Serving engine %s is not in deployment.engines.allow", in.Engine),
			})
		}
	}
	if haRank(in.AvailabilityTier) < haRank(pol.Deployment.RequireHATierMin) {
		failReasons = append(failReasons, Reason{
			RuleID:    "deployment.require_ha_tier_min",
			Framework: "SOC2-TYPE2",
			Message:   fmt.Sprintf("HA tier %s below policy minimum %s", in.AvailabilityTier, pol.Deployment.RequireHATierMin),
		})
	}

	// 5. Built-in Rego rule subset matcher (full embedded OPA v1 VM is planned for v0.2)
	var warnings []string
	for _, rule := range pol.OPARules {
		if rule.ID == "gov-max-moe-uncalibrated" || (strings.Contains(rule.Rego, `input.model.architecture == "moe"`) && strings.Contains(rule.Rego, "total_params_b > 200")) {
			isMoE := in.Model.Architecture == "moe" || in.Model.Architecture == "mla_moe"
			if isMoE && in.Model.TotalParamsB > 200 && in.CalibrationStatus == "uncalibrated" && in.IsolationZone == "restricted-tier" {
				failReasons = append(failReasons, Reason{
					RuleID:    rule.ID,
					Framework: "ISO-42001",
					Message:   fmt.Sprintf("MoE model %s (>200B) requires empirical calibration in restricted-tier", in.Model.ID),
				})
			}
		} else if rule.Rego != "" || rule.File != "" {
			warnings = append(warnings, fmt.Sprintf("opa_rule_not_evaluated:%s (full Rego VM planned v0.2)", rule.ID))
		}
	}

	if len(failReasons) > 0 {
		return Verdict{Status: "FAIL", Reasons: failReasons, Warnings: warnings}
	}
	if len(waiverReasons) > 0 {
		var unwaived []Reason
		waiverUsed := false
		for _, r := range waiverReasons {
			if !hasActiveWaiver(waivers, r.RuleID, in.WorkloadID, in.Model.ID, now) {
				unwaived = append(unwaived, r)
			} else {
				waiverUsed = true
			}
		}
		if len(unwaived) > 0 {
			return Verdict{Status: "WAIVER_REQUIRED", Reasons: unwaived, Warnings: warnings}
		}
		if waiverUsed {
			warnings = append(warnings, "waiver_signature_presence_only (cryptographic verification planned v0.2)")
		}
		return Verdict{Status: "PASS", WaiverUsed: waiverUsed, Warnings: warnings}
	}
	return Verdict{Status: "PASS", Warnings: warnings}
}

func evalGate(g GateList, val string) string {
	for _, d := range g.Deny {
		if d == val {
			return "DENY"
		}
	}
	for _, w := range g.WaiverRequired {
		if w == val {
			return "WAIVER_REQUIRED"
		}
	}
	if len(g.Allow) == 0 {
		return "ALLOW"
	}
	for _, a := range g.Allow {
		if a == val {
			return "ALLOW"
		}
	}
	return "DENY"
}

func isBelowFP8(fmtName string) bool {
	switch fmtName {
	case "nvfp4", "awq_int4", "gptq_int4", "gguf_q6_k", "gguf_q5_k_m", "gguf_q4_k_m", "gguf_q2_k", "mlx_4bit":
		return true
	default:
		return false
	}
}

func haRank(tier string) int {
	switch tier {
	case "", "none", "dev":
		return 0
	case "n_plus_1":
		return 1
	case "active_active_2n":
		return 2
	default:
		return 0
	}
}

func hasActiveWaiver(ws *PolicyWaiverSet, ruleID, workloadID, modelID string, now time.Time) bool {
	if ws == nil {
		return false
	}
	for _, w := range ws.Waivers {
		if w.RuleID != ruleID || w.Scope.WorkloadID != workloadID || w.Scope.ModelID != modelID {
			continue
		}
		if w.Signature.SigB64 == "" || w.Signature.KeyID == "" {
			continue
		}
		exp, err := time.Parse(time.RFC3339, w.ExpiresAt)
		if err != nil || !exp.After(now) {
			continue
		}
		return true
	}
	return false
}
