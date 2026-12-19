# Architecture Decision Records (ADRs)

This directory captures the durable architectural decisions behind `inform`, alongside [System Architecture](../architecture.md), [RFC-0001](../rfcs/RFC-0001-inform-architecture.md), and [ROADMAP.md](../../ROADMAP.md).

## Register

| ID | Title | Status | Scope |
| :--- | :--- | :--- | :--- |
| **[ADR-001](ADR-001-static-go-binary-and-sdk.md)** | Static `CGO_ENABLED=0` Go binary & embeddable Go SDK | **Accepted** | Runtime, supply chain, K8s ecosystem |
| **[ADR-002](ADR-002-structured-hardware-selectors.md)** | Structured hardware selectors over opaque SKU keys | **Accepted** | Economics & catalog matching |
| **[ADR-003](ADR-003-sandboxed-extensibility-wasm-over-grpc.md)** | Sandboxed extensibility via `wazero` WASM / JSON-stdio | **Accepted** | `v0.3+` plugins & air-gapped signing |
| **[ADR-004](ADR-004-zero-dependency-yaml-parser.md)** | Zero-dependency YAML parser (`pkg/yaml`) vs. `yaml.v3` | **Open Review** | Config ingress & binary footprint |
| **[ADR-005](ADR-005-phased-opa-embed-gatelist-first.md)** | Phased governance: `GateList` + waivers in `v0.1`, OPA v1 in `v0.2` | **Accepted** | Policy evaluation & CI gating |
| **[ADR-006](ADR-006-stage-b-greedy-packing-with-exact-fallback.md)** | Stage B bin-packing: deterministic greedy default with exact fallback | **Accepted** | Joint multi-workload placement |
| **[ADR-007](ADR-007-flat-explicit-yaml-and-non-magic-defaults.md)** | Flat explicit YAML schema & non-magic defaults | **Accepted** | UX, auditability & safety cliffs |
| **[ADR-008](ADR-008-loopback-only-embedded-web-ui.md)** | Loopback-only embedded web console (`inform ui`) | **Accepted** | Local UX & zero-egress security |
| **[ADR-009](ADR-009-icap-vendor-neutral-benchmark-ir.md)** | Vendor-neutral `ICAP` benchmark IR & 6-pillar scoring | **Accepted** | Multi-tool evaluation & fairness |
| **[ADR-010](ADR-010-day0-planner-vs-day2-control-planes.md)** | Day-0/Day-1 offline compiler vs. Day-2 control planes | **Accepted** | Prefix routing realism, AIBrix CRDs |

---

## Lifecycle & Template

- **Statuses:** `Proposed` → `Open Review` → `Accepted` → `Superseded by ADR-NNN`
- New ADRs should include: Metadata table, **Context**, **Decision**, **Alternatives Considered**, **Consequences** (including revisit triggers), and **Verification / Code References**.
