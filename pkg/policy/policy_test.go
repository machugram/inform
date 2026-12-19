package policy

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/machugram/inform/pkg/catalog"
)

func loadSovereignPolicy(t *testing.T) (*GovernancePolicy, *PolicyWaiverSet, *catalog.Catalog) {
	t.Helper()
	pb, err := os.ReadFile(filepath.Join("..", "..", "examples", "sovereign-regulated", "policy.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	pol, err := ParseYAML(pb)
	if err != nil {
		t.Fatal(err)
	}
	wb, err := os.ReadFile(filepath.Join("..", "..", "examples", "sovereign-regulated", "waivers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	wv, err := ParseWaiversYAML(wb)
	if err != nil {
		t.Fatal(err)
	}
	cat := catalog.Default()
	extra, err := catalog.LoadModelCards(filepath.Join("..", "..", "examples", "sovereign-regulated", "catalog-overlay.json"))
	if err != nil {
		t.Fatal(err)
	}
	cat.MergeModels(extra)
	return pol, wv, cat
}

func TestEvaluateCleanPassWaiverAndBlock(t *testing.T) {
	pol, wv, cat := loadSovereignPolicy(t)
	if !pol.Provenance.RequirePinnedSHA256 || !pol.Provenance.RequireModelSBOM ||
		pol.Deployment.RequireHATierMin != "n_plus_1" || !pol.Isolation.EnforceZoneBoundaries {
		t.Fatalf("expected explicit sovereign policy governance controls, got %+v", pol)
	}
	now := time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)

	qwen72, _ := cat.GetModel("Qwen/Qwen2.5-72B-Instruct")
	vClean := Evaluate(pol, wv, CandidateInput{
		WorkloadID:        "analyst-copilot",
		IsolationZone:     "restricted-tier",
		AvailabilityTier:  "n_plus_1",
		Model:             *qwen72,
		WeightFormat:      "fp8",
		KVDtype:           "fp8",
		Engine:            "sglang",
		CalibrationStatus: "uncalibrated",
	}, now)
	if vClean.Status != "PASS" || vClean.WaiverUsed {
		t.Fatalf("expected clean PASS without waiver for Qwen-72B, got %+v", vClean)
	}

	llama70, _ := cat.GetModel("meta-llama/Llama-3.3-70B-Instruct")
	// Without waiver (or expired) -> WAIVER_REQUIRED
	vNoWaiver := Evaluate(pol, nil, CandidateInput{
		WorkloadID:        "analyst-copilot",
		IsolationZone:     "restricted-tier",
		AvailabilityTier:  "n_plus_1",
		Model:             *llama70,
		WeightFormat:      "fp8",
		KVDtype:           "fp8",
		Engine:            "sglang",
		CalibrationStatus: "uncalibrated",
	}, now)
	if vNoWaiver.Status != "WAIVER_REQUIRED" {
		t.Fatalf("expected WAIVER_REQUIRED without waiver for Llama-3.3-70B, got %+v", vNoWaiver)
	}

	// With active waiver in waivers.yaml -> PASS with WaiverUsed=true
	vWaived := Evaluate(pol, wv, CandidateInput{
		WorkloadID:        "analyst-copilot",
		IsolationZone:     "restricted-tier",
		AvailabilityTier:  "n_plus_1",
		Model:             *llama70,
		WeightFormat:      "fp8",
		KVDtype:           "fp8",
		Engine:            "sglang",
		CalibrationStatus: "uncalibrated",
	}, now)
	if vWaived.Status != "PASS" || !vWaived.WaiverUsed {
		t.Fatalf("expected waived PASS for Llama-3.3-70B before expiry, got %+v", vWaived)
	}
	if len(vWaived.Warnings) == 0 {
		t.Fatalf("expected warning noting waiver signature is presence-only in v0.1, got %+v", vWaived)
	}

	// Expired waiver must fail back to WAIVER_REQUIRED
	afterExpiry := time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC)
	vExpired := Evaluate(pol, wv, CandidateInput{
		WorkloadID:        "analyst-copilot",
		IsolationZone:     "restricted-tier",
		AvailabilityTier:  "n_plus_1",
		Model:             *llama70,
		WeightFormat:      "fp8",
		KVDtype:           "fp8",
		Engine:            "sglang",
		CalibrationStatus: "uncalibrated",
	}, afterExpiry)
	if vExpired.Status != "WAIVER_REQUIRED" {
		t.Fatalf("expected expired waiver to return WAIVER_REQUIRED, got %+v", vExpired)
	}

	// Uncalibrated >200B MoE in restricted-tier -> hard FAIL
	dsv3, _ := cat.GetModel("deepseek-ai/DeepSeek-V3")
	vBlocked := Evaluate(pol, wv, CandidateInput{
		WorkloadID:        "analyst-copilot",
		IsolationZone:     "restricted-tier",
		AvailabilityTier:  "n_plus_1",
		Model:             *dsv3,
		WeightFormat:      "fp8",
		KVDtype:           "fp8",
		Engine:            "sglang",
		CalibrationStatus: "uncalibrated",
	}, now)
	if vBlocked.Status != "FAIL" {
		t.Fatalf("expected hard FAIL for uncalibrated DeepSeek-V3 in restricted-tier, got %+v", vBlocked)
	}
}

func TestRequireEvalGateBelowFP8Enforced(t *testing.T) {
	cat := catalog.Default()
	m, _ := cat.GetModel("Qwen/Qwen2.5-72B-Instruct")
	pol := &GovernancePolicy{
		Name:         "quant-gate",
		Quantization: QuantSpec{RequireEvalGateBelowFP8: true},
	}
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)

	vFP8 := Evaluate(pol, nil, CandidateInput{Model: *m, WeightFormat: "fp8", Engine: "sglang"}, now)
	if vFP8.Status != "PASS" {
		t.Fatalf("expected fp8 to pass without waiver, got %+v", vFP8)
	}
	vInt4 := Evaluate(pol, nil, CandidateInput{Model: *m, WeightFormat: "awq_int4", Engine: "sglang"}, now)
	if vInt4.Status != "WAIVER_REQUIRED" || len(vInt4.Reasons) == 0 || vInt4.Reasons[0].RuleID != "quantization.require_eval_gate_below_fp8" {
		t.Fatalf("expected WAIVER_REQUIRED from RequireEvalGateBelowFP8, got %+v", vInt4)
	}
}

func TestHonestDefaultCatalogProvenanceAndCustomOPAWarn(t *testing.T) {
	cat := catalog.Default()
	qwen, _ := cat.GetModel("Qwen/Qwen2.5-72B-Instruct")
	if qwen.OriginRegion != "CN" || qwen.WeightsSHA256 != "" || qwen.HasModelSBOM {
		t.Fatalf("expected honest default catalog provenance for Qwen-72B, got %+v", qwen)
	}
	gemma, _ := cat.GetModel("google/gemma-3-27b-it")
	if gemma.LicenseSPDX != "Gemma" {
		t.Fatalf("expected Gemma license for gemma-3-27b-it, got %q", gemma.LicenseSPDX)
	}
	pol := &GovernancePolicy{
		Name:       "us-eu-only",
		Provenance: ProvenanceSpec{Regions: GateList{Allow: []string{"US", "EU"}}},
		OPARules:   []OPARule{{ID: "custom-org-rule", Rego: "deny { true }"}},
	}
	v := Evaluate(pol, nil, CandidateInput{Model: *qwen, WeightFormat: "fp8", Engine: "sglang"}, time.Now().UTC())
	if v.Status != "FAIL" {
		t.Fatalf("expected CN model denied by US/EU-only policy, got %+v", v)
	}
	if len(v.Warnings) == 0 {
		t.Fatalf("expected warning for unevaluated custom OPA rule, got %+v", v)
	}
}
