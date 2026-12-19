# ADR-007: Flat Explicit YAML Schema and Non-Magic Defaults

| Field | Value |
| :--- | :--- |
| **ADR ID** | ADR-007 |
| **Status** | Accepted |
| **Date** | 2026-12-09 |
| **Scope** | All YAML manifests (`inform.yaml`, `fleet.yaml`, `workload.yaml`, `policy.yaml`, `waivers.yaml`, `economics.yaml`) |
| **Related** | [Manifest Reference](../manifests.md) · [`pkg/fleet/fleet.go`](../../pkg/fleet/fleet.go) · [`pkg/policy/policy.go`](../../pkg/policy/policy.go) |

## Context

Earlier drafts wrapped every manifest in Kubernetes-style `apiVersion` / `kind` / `metadata` / `spec` boilerplate, forced multi-level nesting (`spec.node_pools[].interconnect.intra_node`), supported parallel key alias shims (`pools` vs. `node_pools`, `zone` vs. `isolation_zone`), and proposed `policy.yaml` preset templates (`template: regulated-strict`) plus automatic `intra_node` guessing from GPU form factors. Meanwhile, there is no legacy user base in `v0.1.0`, and hidden defaults in topology or governance violate two core principles of `inform`:
- Guessing `NVLink` vs. `PCIe` hides a real `TOPOLOGY_CLIFF`.
- Expanding hidden `policy.yaml` preset rules in Go code obscures what InfoSec is actually approving in a PR diff.

## Decision

Standardize on **one canonical, flat, explicit YAML schema** bound directly (`1:1`) to Go structs without legacy envelope shims, alias maps, or hidden behavior:
1. **No `apiVersion`/`kind`/`metadata`/`spec` wrappers or alias shims:** Keys in YAML match Go JSON struct tags directly (`pools`, `zone`, `gpu`, `intra_node`, `inter_node`, `models`, `traffic.rps`).
2. **Keep strictly non-magic catalog/domain derivations:**
   - Immutable silicon attributes (`vendor`, `form_factor`, `memory_architecture`, `vram_gb`, HBM bandwidth, TFLOPS) resolve from the pinned built-in catalog by `gpu.chip` (with `spec_overrides` available for custom hardware).
   - `failure_domains.domains` derives automatically from `nodes_by_domain` keys when omitted.
   - `gpu.count` defaults to `1`.
3. **Keep physics & governance explicit:**
   - Multi-GPU pools (`gpu.count > 1`) **must** declare `intra_node: { type, domain_size }` explicitly.
   - `policy.yaml` declares all active rules explicitly with zero preset template magic.

## Alternatives Considered

| Option | File Verbosity | InfoSec / Topology Clarity | Parser Simplicity | Verdict |
| :--- | :--- | :--- | :--- | :--- |
| **Single flat explicit schema + catalog silicon lookup** | Low (~34 lines `fleet.yaml`, ~40 lines `policy.yaml`) | High — all topology & policy rules visible in diff | Zero rewrite/alias layers | **Chosen** |
| **Flat + hidden `template:` & auto `intra_node` guessing** | Very low | Risks hidden InfoSec rule drift & wrong PCIe/NVLink assumptions | Requires merge/preset code | Rejected |
| **Legacy K8s `apiVersion`/`spec` envelope** | High (unnecessary nesting on every file) | Verbose; hard to scan | Same if sole format | Rejected |

## Consequences

### Positive
- Cuts sovereign `fleet.yaml` from 102 lines to ~35 lines without losing explicitness on `intra_node` domains or rail NICs (`nics * nic_gbps`).
- Eliminates dual-schema parser code (`UnmarshalManifest`, `AliasKey`, `applyTemplate`, `DefaultIntraNode`).
- Provides one self-contained user guide at [`docs/manifests.md`](../manifests.md).

### Negative / Trade-offs
- Breaking shape change relative to pre-`v0.1` RFC snippets; accepted cleanly before `v0.1.0` launch because there is no legacy installed base.

## Verification / Code References
- Manifest docs: [`docs/manifests.md`](../manifests.md)
- Explicit `intra_node` guard & test: [`pkg/fleet/fleet.go`](../../pkg/fleet/fleet.go) (`pools[...].count > 1` check), [`pkg/fleet/fleet_test.go`](../../pkg/fleet/fleet_test.go)
- Examples: [`examples/local-workstation/`](../../examples/local-workstation/fleet.yaml), [`examples/sovereign-regulated/`](../../examples/sovereign-regulated/fleet.yaml)
