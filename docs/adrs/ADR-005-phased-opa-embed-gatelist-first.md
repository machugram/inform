# ADR-005: Phased Governance — Declarative `GateList` in `v0.1`, Embedded OPA v1 in `v0.2`

| Field | Value |
| :--- | :--- |
| **ADR ID** | ADR-005 |
| **Status** | Accepted |
| **Date** | 2026-12-09 |
| **Scope** | Policy enforcement (`pkg/policy`), binary size, `v0.1` vs `v0.2` sequencing |
| **Related** | [ROADMAP.md](../../ROADMAP.md) · [`pkg/policy/policy.go`](../../pkg/policy/policy.go) |

## Context

Regulated enterprises require enforceable policies over licensing SPDX IDs, provenance regions/SHA-256/SBOM, quantization floors, HA minimums, and custom organization-specific deny rules (e.g., blocking uncalibrated >200B MoE models in restricted zones via Rego). However, embedding the full `github.com/open-policy-agent/opa/v1/rego` engine directly in `v0.1` adds ~10–25 MB of binary footprint and a large dependency tree before the core local/cluster planning wedge is validated.

## Decision

Phase governance across two releases while keeping the `policy.yaml` schema forward-compatible:
1. **`v0.1` (`GateList` + Expiring Signed Waivers + Built-In Strict Rule Evaluator):** Enforce uniform `GateList` checks (`allow`, `waiver_required`, `deny`), SHA-256/SBOM/HA minimums, scoped expiring waivers (`waivers.yaml`), clean `selected_plan_status` vs. `candidate_audit` separation, and deterministic evaluation of `gov-max-moe-uncalibrated` without pulling in the full Rego VM.
2. **`v0.2` (Full Embedded OPA v1):** Link `open-policy-agent/opa/v1/rego` in-process (`import rego.v1`) so arbitrary custom organization Rego policies execute locally against the `inform.policy/v1` JSON input contract with zero external HTTP calls.

## Alternatives Considered

| Option | `v0.1` Binary & Dependency Tax | Policy Expressiveness (`v0.1`) | Forward Compatibility | Verdict |
| :--- | :--- | :--- | :--- | :--- |
| **`GateList` + Waivers (`v0.1`) → OPA v1 (`v0.2`)** | `0` external deps (`6.6 MB` binary) | Covers license, provenance, quant, HA, zones + known MoE rule | Full `opa_rules` Rego schema ready now | **Chosen** |
| **Embed full OPA Rego VM in `v0.1`** | High (`+10–25 MB`, deep Go module graph) | Arbitrary Rego from Day 1 | Same | Rejected (premature tax) |
| **Shell out to external `opa` CLI binary** | Low binary size, fragile runtime requirement | Arbitrary Rego if installed | Breaks single-binary guarantee | Rejected |

## Consequences

### Positive
- Proves the `selected_plan_status` / `waiver_required` / `--strict` governance contract in `v0.1` cleanly with zero external runtime dependencies.
- Keeps `v0.1` lightweight (`6.6 MB`) and easy to audit.

### Negative / Trade-offs
- Custom user-authored Rego policies beyond built-in rules do not execute arbitrary Rego ASTs until `v0.2`; `pkg/policy` must clearly reject or document unsupported arbitrary Rego expressions until the OPA VM lands in `v0.2`.

## Verification / Code References
- Policy evaluator: [`pkg/policy/policy.go`](../../pkg/policy/policy.go)
- Policy & waiver tests: [`pkg/policy/policy_test.go`](../../pkg/policy/policy_test.go)
- Roadmap decision: [`ROADMAP.md`](../../ROADMAP.md) (`M1` vs `M2`)
