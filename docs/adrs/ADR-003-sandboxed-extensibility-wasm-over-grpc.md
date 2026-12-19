# ADR-003: Sandboxed Extensibility via `wazero` WASM / JSON-Stdio (Deferring gRPC Plugins)

| Field | Value |
| :--- | :--- |
| **ADR ID** | ADR-003 |
| **Status** | Accepted (for `v0.3+`) |
| **Date** | 2026-12-09 |
| **Scope** | Custom exporters, RAG `StagePlugin` extensions, proprietary TCO hooks |
| **Related** | [ROADMAP.md](../../ROADMAP.md) · [RFC-0001 §3](../rfcs/RFC-0001-inform-architecture.md) · [RFC-0003](../rfcs/RFC-0003-multi-adapter-and-rag-plugins.md) |

## Context

Enterprises eventually want custom Helm/Truss exporters, custom compound DAG stages (such as proprietary ACL or retrieval filters in `RFC-0003`), or internal cost models without forking `inform`. However, shipping native compiled plugins (`hashicorp/go-plugin` gRPC binaries) inside air-gapped regulated environments imposes heavy InfoSec burdens: platform teams must sign, scan, and maintain platform-specific native executables (`darwin/arm64`, `linux/amd64`, `linux/arm64`) alongside the main binary, and native plugins possess ambient OS network/filesystem privileges unless wrapped externally.

## Decision

Keep extension hooks out of `v0.1–v0.2` while the core engine stabilizes, and target **sandboxed WebAssembly (`wazero` pure-Go runtime)** as the primary plugin transport in `v0.3+`, with a constrained **JSON-stdio subprocess** fallback when external tooling must run out-of-process. Defer gRPC `go-plugin` native binaries until post-`v0.3` (and only if concrete workloads require streaming stateful gRPC).

## Alternatives Considered

| Option | Air-Gap Signing Tax | Cross-OS Portability | Network/FS Isolation | Verdict |
| :--- | :--- | :--- | :--- | :--- |
| **`wazero` WASM (+ JSON-stdio fallback)** | Single signed `.wasm` artifact | OS/arch agnostic | Pure-Go capability sandbox (`0` network/FS by default) | **Chosen (`v0.3+`)** |
| **`hashicorp/go-plugin` (gRPC native binaries)** | High (per-OS/arch native binary signing) | Requires multi-arch builds | Full ambient OS access by default | Deferred (post-`v0.3`) |
| **In-process Go compile-time plugins only** | Low (single binary) | Tied to Go SDK rebuilds | Full process trust | Available via Go SDK |

## Consequences

### Positive
- Preserves `CGO_ENABLED=0` static compilation and `Zero-Egress Default` even when running third-party custom exporters or cost hooks.
- Avoids emitter and plugin sprawl during `v0.1–v0.2` while validating concrete extension interfaces (`Exporter`, `StagePlugin`) via the Go codebase first.

### Negative / Trade-offs
- Custom plugins in `v0.3+` must compile to WASI/WASM or follow the JSON-stdio contract, introducing minor serialization overhead compared to direct Go calls.
- Revisit trigger: re-evaluate JSON-stdio vs. `wazero` final default before tagging `v0.3` based on early Go SDK / `RFC-0003` RAG plugin adopters.

## Verification / Code References
- Roadmap commitment: [`ROADMAP.md`](../../ROADMAP.md) ("Hook transport" & `v0.3`)
- Target interfaces: [`RFC-0001 §3`](../rfcs/RFC-0001-inform-architecture.md) and [`RFC-0003`](../rfcs/RFC-0003-multi-adapter-and-rag-plugins.md)
