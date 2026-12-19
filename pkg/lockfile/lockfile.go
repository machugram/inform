package lockfile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/machugram/inform/pkg/solver"
)

type InputRef struct {
	Name   string `json:"name,omitempty"`
	ID     string `json:"id,omitempty"`
	SHA256 string `json:"sha256"`
}

type InputsSummary struct {
	Fleet     InputRef  `json:"fleet"`
	Workload  InputRef  `json:"workload"`
	Policy    *InputRef `json:"policy,omitempty"`
	Economics *InputRef `json:"economics,omitempty"`
	Catalog   InputRef  `json:"catalog"`
}

type PlanLock struct {
	SchemaVersion          string                        `json:"schema_version"`
	ToolVersion            string                        `json:"tool_version"`
	SolverVersion          string                        `json:"solver_version"`
	GeneratedAt            string                        `json:"generated_at"`
	DeterministicDigestSHA string                        `json:"deterministic_digest_sha256"`
	Inputs                 InputsSummary                 `json:"inputs"`
	PolicyEvaluation       solver.PolicyEvaluation       `json:"policy_evaluation"`
	FleetAllocationSummary solver.FleetAllocationSummary `json:"fleet_allocation_summary"`
	Recommendations        []solver.Recommendation       `json:"recommendations"`
	ChainRecommendations   []solver.ChainRecommendation  `json:"chain_recommendations,omitempty"`
}

// Build constructs a PlanLock with an RFC 8785 JCS deterministic digest excluding generated_at.
func Build(toolVersion string, inputs InputsSummary, res *solver.PlanResult, now time.Time) (*PlanLock, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	payloadForDigest := struct {
		SchemaVersion          string                        `json:"schema_version"`
		SolverVersion          string                        `json:"solver_version"`
		Inputs                 InputsSummary                 `json:"inputs"`
		PolicyEvaluation       solver.PolicyEvaluation       `json:"policy_evaluation"`
		FleetAllocationSummary solver.FleetAllocationSummary `json:"fleet_allocation_summary"`
		Recommendations        []solver.Recommendation       `json:"recommendations"`
		ChainRecommendations   []solver.ChainRecommendation  `json:"chain_recommendations,omitempty"`
	}{
		SchemaVersion:          "inform.io/v1alpha1/lock",
		SolverVersion:          "analytical-v1.2",
		Inputs:                 inputs,
		PolicyEvaluation:       res.PolicyEvaluation,
		FleetAllocationSummary: res.FleetAllocation,
		Recommendations:        res.Recommendations,
		ChainRecommendations:   res.ChainRecommendations,
	}
	digest, err := DigestJCS(payloadForDigest)
	if err != nil {
		return nil, err
	}
	return &PlanLock{
		SchemaVersion:          "inform.io/v1alpha1/lock",
		ToolVersion:            toolVersion,
		SolverVersion:          "analytical-v1.2",
		GeneratedAt:            now.UTC().Format(time.RFC3339),
		DeterministicDigestSHA: digest,
		Inputs:                 inputs,
		PolicyEvaluation:       res.PolicyEvaluation,
		FleetAllocationSummary: res.FleetAllocation,
		Recommendations:        res.Recommendations,
		ChainRecommendations:   res.ChainRecommendations,
	}, nil
}

// MarshalPretty returns indented JSON for plan.lock.json.
func (p *PlanLock) MarshalPretty() ([]byte, error) {
	return json.MarshalIndent(p, "", "  ")
}

// HashBytes returns SHA-256 hex digest of raw bytes.
func HashBytes(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
