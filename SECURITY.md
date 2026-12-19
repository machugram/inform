# Security Policy

## Architecture & trust boundaries

- **Zero egress by default:** `inform` makes no outbound network calls during `local`, `plan`, `verify`, `probe`, `doctor`, or `calibrate`.
- **Loopback-only web UI:** `inform ui` binds strictly to loopback addresses (`127.0.0.1` / `::1`) and refuses non-local listeners.
- **No weight hosting or execution:** `inform` emits commands and manifests for review; it never executes emitted runtime commands automatically.

## Known v0.1 limitations

- Waiver signature fields (`sig_b64`, `key_id`) are checked for presence and expiry only in v0.1; cryptographic ECDSA verification is planned for v0.2.
- Custom OPA/Rego rules outside the built-in subset emit explicit warnings and are not yet evaluated by a full embedded Rego VM.

## Reporting a vulnerability

Please do **not** open a public GitHub issue for security vulnerabilities. Report them privately to the repository maintainers via GitHub Security Advisories or private email with reproduction steps and affected version.
