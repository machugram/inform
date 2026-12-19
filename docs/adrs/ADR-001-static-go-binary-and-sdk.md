# ADR-001: Static `CGO_ENABLED=0` Go Binary and Embeddable Go SDK

| Field | Value |
| :--- | :--- |
| **ADR ID** | ADR-001 |
| **Status** | Accepted |
| **Date** | 2026-12-09 |
| **Scope** | Runtime footprint, air-gapped deployment, control-plane integration |
| **Related** | [System Architecture](../architecture.md) · [RFC-0001 §2](../rfcs/RFC-0001-inform-architecture.md) · [`go.mod`](../../go.mod) |

## Context

`inform` serves two very different environments with one engine: individual developers on laptops (`inform local`, `inform ui`) expecting instant startup with zero environment setup, and regulated air-gapped infrastructure teams (`inform verify --strict`) where every runtime dependency (Python wheels, libc versions, native C/CUDA libraries) multiplies supply-chain audit cost and breaks determinism across OSes. At the same time, platform operators want to embed the planner directly inside Kubernetes operators and GitOps controllers without shelling out to fragile subprocesses.

## Decision

Implement `inform` in **Go (`CGO_ENABLED=0`)** as a single static binary backed by cleanly separated internal packages (`pkg/solver`, `pkg/policy`, `pkg/economics`, `pkg/lockfile`, `pkg/emit`, `pkg/calibrate`) that double as the foundation for a versioned embeddable Go SDK (`v0.3`). Keep external Go module dependencies near zero in `v0.1`.

## Alternatives Considered

| Option | Cold-Start Latency | Air-Gap Distribution | K8s / Control-Plane Fit | Verdict |
| :--- | :--- | :--- | :--- | :--- |
| **Go `CGO_ENABLED=0` Static Binary + SDK** | `< 15 ms` local end-to-end | Single binary, zero shared libs | Native Go Kubernetes / Helm ecosystem | **Chosen** |
| **Python CLI (`pip`/`uv` package)** | `300–800 ms` interpreter + imports | Requires wheelhouse mirroring & audit | Requires sidecar / subprocess boundary | Rejected |
| **Rust Binary** | `< 15 ms` | Requires CGO/FFI or IPC for Go K8s operators | Harder direct library embed in Go operators | Rejected |

## Consequences

### Positive
- Ships as a single `6.6 MB` static binary (`CGO_ENABLED=0`, including embedded `pkg/ui` console) across `darwin/arm64`, `linux/amd64`, and `linux/arm64`.
- Achieves sub-15 ms local workstation solves (`~6–8 ms` CLI cold start vs. `< 150 ms` target) and `~2.8 ms` sovereign multi-pool solves.
- Zero Python runtime or transitive wheel vulnerability surface in regulated air-gapped CI.

### Negative / Trade-offs
- ML/AI ecosystem contributors often write tooling in Python; building a pure Go analytical engine requires clean JSON/IR bridges (`ICAP`) and a future thin Python wrapper if notebook adoption requires it.
- Some downstream Go dependencies (such as embedded OPA in `v0.2`) will increase binary size (~10–25 MB); mitigate via build-tag separation if needed.

## Verification / Code References
- Static build: `CGO_ENABLED=0 go build -ldflags="-s -w" -o ./bin/inform ./cmd/inform`
- Module definition: [`go.mod`](../../go.mod)
- Entrypoint & UI embed: [`cmd/inform/main.go`](../../cmd/inform/main.go), [`pkg/ui/server.go`](../../pkg/ui/server.go)
