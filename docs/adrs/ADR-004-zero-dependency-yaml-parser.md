# ADR-004: Zero-Dependency YAML Parser (`pkg/yaml`) vs. `gopkg.in/yaml.v3`

| Field | Value |
| :--- | :--- |
| **ADR ID** | ADR-004 |
| **Status** | Open Review |
| **Date** | 2026-12-09 |
| **Scope** | Manifest parsing (`pkg/yaml`) |
| **Related** | [System Architecture](../architecture.md) · [`pkg/yaml/yaml.go`](../../pkg/yaml/yaml.go) · [`pkg/yaml/yaml_test.go`](../../pkg/yaml/yaml_test.go) |

## Context

All `inform` inputs (`inform.yaml`, `fleet.yaml`, `workload.yaml`, `policy.yaml`, `waivers.yaml`, `economics.yaml`, and `evals/scenarios.yaml`) are YAML files. In `v0.1`, keeping `go.mod` strictly zero-dependency ensures completely offline compilation in locked environments and keeps the static binary minimal. However, maintaining a custom YAML subset parser carries long-term compatibility risk if users write valid YAML 1.2 constructs (anchors/aliases, multi-line quoted scalars, folded `>` blocks, complex map keys).

## Decision *(Current Baseline, Open Review)*

Ship `v0.1` with a clean, deterministic, zero-dependency YAML subset parser (`pkg/yaml`) supporting mappings, sequences, flow lists (`[...]`), nested flow maps (`{ ... }`), comments, quoted scalars, and block literal scalars (`|`, needed for inline Rego rules). Keep the decision in **Open Review** for `v0.2` adoption of `gopkg.in/yaml.v3` (when `go.mod` adds external dependencies such as OPA v1 anyway).

## Alternatives Considered

| Option | Supply Chain (`go.mod`) | YAML Spec Coverage | Maintenance Cost | Verdict |
| :--- | :--- | :--- | :--- | :--- |
| **Zero-dep `pkg/yaml` subset (`v0.1`)** | 0 external modules | Covers mappings, lists, nested flow maps, `|` blocks | Owned in-repo (311 LOC); edge-case risk | **Current (`v0.1`)** |
| **`gopkg.in/yaml.v3` (`v0.2+`)** | Adds 1 well-audited Go module | Full YAML 1.2 spec (anchors, aliases, `>`, tags) | Minimal | **Revisit in `v0.2`** |

## Consequences

### Positive
- Zero external dependencies in `go.mod` in `v0.1`; `BenchmarkParseWorkloadYAML` runs in ~`21.7 µs/op`.
- Full test isolation inside air-gapped sandboxes without vendoring or module proxies.

### Negative / Trade-offs
- Users cannot use YAML anchors (`&base` / `*base`), folded scalars (`>`), or exotic YAML tags in `v0.1`.
- Any subtle YAML edge case (such as brace-depth inside sequence flow items discovered during nested `economics.yaml` flow-map testing) requires targeted fixes in `pkg/yaml`.
- **Revisit trigger:** Adopt `gopkg.in/yaml.v3` in `v0.2` alongside embedded OPA (`open-policy-agent/opa`), or earlier if user bug reports hit YAML 1.2 feature gaps.

## Verification / Code References
- Parser implementation: [`pkg/yaml/yaml.go`](../../pkg/yaml/yaml.go)
- Tests & benchmarks: [`pkg/yaml/yaml_test.go`](../../pkg/yaml/yaml_test.go) (`go test -count=1 ./pkg/yaml/...`)
