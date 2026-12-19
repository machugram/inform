# ADR-002: Structured Hardware Selectors over Opaque SKU Keys

| Field | Value |
| :--- | :--- |
| **ADR ID** | ADR-002 |
| **Status** | Accepted |
| **Date** | 2026-12-09 |
| **Scope** | Catalog lookup & `economics.yaml` hardware cost matching |
| **Related** | [Manifest Reference](../manifests.md) · [`pkg/catalog/catalog.go`](../../pkg/catalog/catalog.go) · [`pkg/economics/economics.go`](../../pkg/economics/economics.go) |

## Context

Capacity planning and TCO estimation both need to identify accelerator hardware accurately across `fleet.yaml`, the built-in catalog, and `economics.yaml`. Earlier designs keyed pricing maps on concatenated magic SKU strings (e.g., `H200-SXM-141GB`), which coupled hardware naming conventions to pricing lookup, forced brittle string parsing, made CPU-only pools awkward, and could not cleanly distinguish `gpus_per_node` or `provider` (`on_prem` vs. `sovereign_byoc`) without exploding SKU permutations.

## Decision

Represent hardware identity everywhere as structured selector fields (`pool_id`, `chip`, `vram_gb`, `form_factor`, `gpus_per_node`, `provider`) in `economics.yaml`'s `hardware_costs[]` list and `catalog.AcceleratorSelector`, matched by deterministic specificity scoring where:
1. Exact `pool_id` match outranks hardware selector matches (`score = 100`, `+5` with `provider`).
2. Hardware selector matches filter on `chip` plus optional `vram_gb` (`±1.5 GB`), `form_factor`, `gpus_per_node`, and `provider`, scoring most-specific matches highest.
3. Ambiguous ties at equal specificity fail fast with a validation error rather than guessing a price.

## Alternatives Considered

| Option | Readability & Reuse | CPU Pool & Multi-Provider Support | Ambiguity Safety | Verdict |
| :--- | :--- | :--- | :--- | :--- |
| **Structured selector list + specificity precedence** | High; matches pool properties cleanly | Native (`pool_id` for CPU; `provider` discriminator for BYOC) | Explicit tie-break failure | **Chosen** |
| **Opaque string map (`H200-SXM-141GB: ...`)** | Brittle magic formatting | Awkward string suffixes for CPU / BYOC / node size | Silent string mismatch risk | Rejected |

## Consequences

### Positive
- Eliminates magic SKU string parsing across both `pkg/catalog` and `pkg/economics`.
- Supports multi-provider `inform sweep` TCO comparisons (`on_prem` vs. `sovereign_byoc`) cleanly via selector attributes.
- Allows `gpus_per_node` to be omitted on `hourly_lease` entries so per-GPU lease rates apply uniformly across node sizes.

### Negative / Trade-offs
- Operators must write explicit discriminator fields when two `hardware_costs` entries target the same chip (e.g., `on_prem` vs. `sovereign_byoc`) to avoid tie errors.

## Verification / Code References
- Selector matching & precedence: [`MatchPool` & `matchScore`](../../pkg/economics/economics.go)
- Accelerator lookup: [`ResolveAccelerator`](../../pkg/catalog/catalog.go)
- Example & tests: [`examples/sovereign-regulated/economics.yaml`](../../examples/sovereign-regulated/economics.yaml), [`pkg/economics/economics_test.go`](../../pkg/economics/economics_test.go)
