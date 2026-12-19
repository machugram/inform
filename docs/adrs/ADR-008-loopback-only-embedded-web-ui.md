# ADR-008: Loopback-Only Embedded Web UI (`inform ui`)

| Field | Value |
| :--- | :--- |
| **ADR ID** | ADR-008 |
| **Status** | Accepted |
| **Date** | 2026-12-09 |
| **Scope** | Local interactive GUI (`pkg/ui`, `inform ui`) |
| **Related** | [System Architecture](../architecture.md) · [`pkg/ui/server.go`](../../pkg/ui/server.go) · [`pkg/ui/server_test.go`](../../pkg/ui/server_test.go) |

## Context

Terminal users love fast CLI tables (`inform local`), while many developers evaluating models on a laptop want an interactive visual way to probe hardware, pick context lengths, compare feasible vs. swap-pruned models (`UNIFIED_SWAP_CLIFF`), and copy a launch command — without installing Node.js, Electron, or granting network access. A poorly scoped local web server, however, could violate air-gapped trust if it binds to `0.0.0.0`, loads remote fonts/CDNs, or runs an always-on background daemon.

## Decision

Embed a zero-dependency static web console inside the Go binary via `//go:embed static/*` (`pkg/ui`) launched on demand by `inform ui` (`serve` / `dashboard`):
1. **Strict Loopback Enforcement:** Reject any bind address whose parsed IP is not loopback (`127.0.0.1` / `::1`), refusing `0.0.0.0` or external interfaces in `ui.New`.
2. **Zero External Asset Calls:** Serve only embedded HTML/CSS/JS with `Cache-Control: no-store`; zero CDN scripts, analytics, or remote fonts.
3. **Same Analytical Core & Emitters:** `/api/probe`, `/api/catalog`, and `/api/local` call the exact `pkg/fleet`, `pkg/catalog`, `pkg/solver`, and `pkg/emit` functions used by `inform local`.

## Alternatives Considered

| Option | Binary Size & Deps | Security / Air-Gap Risk | UX Fidelity | Verdict |
| :--- | :--- | :--- | :--- | :--- |
| **Embedded Go `net/http` loopback UI (`pkg/ui`)** | `+3.6 MB` (total `6.6 MB`, `0` external deps) | Minimal (`127.0.0.1` only, static assets embedded) | Rich browser filtering, bands, cliff audit | **Chosen (`v0.1`)** |
| **Electron / Tauri desktop app** | `+80–150 MB` separate installer | Heavy binary maintenance | Native desktop | Rejected |
| **Terminal TUI (`bubbletea`) only** | `+2–4 MB`, adds external Go deps | None | Great in SSH; deferred as optional `v0.2` CLI parity | Complement (`v0.2` TUI) |

## Consequences

### Positive
- Gives laptop users an instant visual GUI (`inform ui` on `http://127.0.0.1:7420/`) inside the same single static binary.
- Enforces `Zero-Egress Default` visually and programmatically, shutting down cleanly on `SIGINT`/`SIGTERM`.

### Negative / Trade-offs
- Increases stripped binary size from `3.0 MB` (CLI-only) to `6.6 MB` — well under the `< 20 MB` target.
- Headless SSH/datacenter users will still rely on `inform local` / `plan` until the optional terminal TUI lands in `v0.2`.

## Verification / Code References
- Server & loopback guard: [`pkg/ui/server.go`](../../pkg/ui/server.go) (`New` loopback check, `/api/*` handlers)
- Unit tests: [`pkg/ui/server_test.go`](../../pkg/ui/server_test.go) (`TestNewRejectsNonLoopback`, `TestAPILocalAndCatalog`)
