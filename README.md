# inform

**Know what AI models run on your machine — before you download them.**

[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-2c2826)](LICENSE)
[![CI](https://github.com/machugram/inform/actions/workflows/ci.yml/badge.svg)](https://github.com/machugram/inform/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/machugram/inform?include_prereleases&color=2c2826)](https://github.com/machugram/inform/releases)

`inform` checks your hardware, tells you what fits safely (without crashing or thrashing your memory), helps you run it straight from an external drive, and cleans up old downloads — **100% offline, zero cloud accounts, single Go binary**.

And when you're ready to go bigger, the exact same tool plans multi-node GPU clusters with topology checks, policy gates, and cost estimates.

## Quick start

```bash
# Quick install (macOS & Linux, verifies SHA-256 checksum)
curl -fsSL https://raw.githubusercontent.com/machugram/inform/main/install.sh | sh

# Open the web app (http://127.0.0.1:7420/)
inform ui

# Or browse right in your terminal
inform tui
```

Or build from source (zero runtime dependencies):

```bash
git clone https://github.com/machugram/inform.git
cd inform
CGO_ENABLED=0 go build -o inform ./cmd/inform
```

*(Prebuilt macOS and Linux binaries are published automatically on each GitHub Release tag.)*

## Common commands

```bash
# See what fits on this machine (no YAML required)
inform local
inform local --ctx 32768 --sort tok_s

# Run a model straight from an external drive (waits for 1-token Ready! notice)
inform run --model Qwen/Qwen2.5-Coder-7B-Instruct --cache-dir /Volumes/MyDrive/models --port 8081

# Manage downloaded models & free up disk space
inform models list --cache-dir /Volumes/MyDrive/models
inform models rm Qwen2.5-3B-Instruct --cache-dir /Volumes/MyDrive/models

# Check your hardware probe, catalog, and installed runtimes
inform doctor

# Check version (offline by default; --check makes one GitHub releases request)
inform version
inform version --check

# Size a custom open-weight model from its config.json (no weights download)
inform catalog import-hf --id amazon/Ergo-1.0 --config ./config.json > ergo.json
inform local --catalog-models ./ergo.json --model amazon/Ergo-1.0 --ctx 32768

# Cluster planning, lockfiles & CI verification
inform init
inform plan -f inform.yaml --out plan.lock.json --emit ./out
inform verify --strict -f inform.yaml
inform diff old.lock.json new.lock.json
```

## What's in the web UI (`inform ui`)

- **For my machine:** Pick a goal (**Best fit**, **Coding**, **Reasoning**, **Fastest**), get one clear recommendation with a memory bar and **Copy command** button.
- **Any model:** Check what it takes to run any open-weight model (presets like Amazon Ergo 1.1T / DeepSeek 671B, manual size, or drop in a Hugging Face `config.json`).
- **Downloaded:** See models on your internal or external drive, check disk usage, and delete old ones with safe two-click confirmation.
- **Guide:** Plain-English overview and CLI quick reference.
- **Lockfile:** Inspect cluster `plan.lock.json` files locally (never uploaded).

## Product homepage

Serve the static marketing site locally:

```bash
python3 -m http.server 8090 --directory site
# → http://127.0.0.1:8090/
```

## Docs

- **[FEATURES.md](FEATURES.md)** — Full capability matrix
- **[docs/manifests.md](docs/manifests.md)** — YAML schema & units for cluster planning
- **[docs/architecture.md](docs/architecture.md)** — System architecture & trust boundaries
- **[docs/rfcs/](docs/rfcs/)** — Deep math, evals, and benchmark specs

## Disclaimers & legal

- All memory, speed (`tok/s`), latency, and cost figures are **planning estimates** (default **uncalibrated ±18%** until benchmarked on your machine).
- `inform` does **not** host weights, serve tokens, or autoscale live pods. Verify upstream model licenses and checksums before downloading or deploying third-party models.
- See **[TERMS.md](TERMS.md)**, **[SECURITY.md](SECURITY.md)**, **[CONTRIBUTING.md](CONTRIBUTING.md)**, and **[LICENSE](LICENSE)** (Apache-2.0).
