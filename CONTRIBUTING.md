# Contributing to inform

Thanks for helping improve `inform`!

## Development setup

- Requires **Go 1.22+** (zero external runtime dependencies).
- Build: `go build -o bin/inform ./cmd/inform`
- Test: `go test ./...`
- Vet: `go vet ./...`
- Format: `gofmt -w .`

## Principles

1. **Zero egress by default:** Core commands (`local`, `plan`, `verify`, `calibrate`, `ui`) must not make outbound network calls.
2. **Honest metadata:** Do not add fabricated checksums, unverified SBOM flags, or guessed `OriginRegion` / `LicenseSPDX` values to `pkg/catalog/catalog.go`. Leave unverified fields empty/`false` and supply pinned attestations via `--catalog-models` overlays.
3. **Runnable emitted commands:** When adding a model to the built-in catalog, include verified `Artifacts` (`MLXRepo4bit`, `GGUFRepo`, `OllamaTag`) where available.
4. **Progressive simplicity:** Keep `inform local` and `inform ui` easy for first-time users while putting deep cluster/governance specs behind manifests and disclosure sections.

## Submitting a pull request

1. Ensure `gofmt -l .` produces no output.
2. Run `go vet ./...` and `go test ./...`.
3. Add or update unit tests covering any solver, catalog, policy, or emitter changes.
4. Keep PRs focused and describe the user-visible impact.
