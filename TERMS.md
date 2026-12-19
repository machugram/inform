# Terms of Use & Disclaimers

By using `inform` (the CLI, web UI, catalog, emitted artifacts, or documentation), you acknowledge and agree to the following terms and disclaimers.

## 1. Planning Estimates Only (Not Guarantees)

- All memory footprints, KV cache sizes, decode speeds (`tok/s`), latency figures (`TTFT`, `ITL`), cost/TCO projections, and hardware recommendations are **analytical estimates**.
- Unless explicitly marked calibrated from your own measured benchmarks, outputs carry wide uncertainty bands (default **uncalibrated ±18%**).
- Actual runtime behavior depends on engine versions, OS/Metal/CUDA drivers, background memory pressure, quantization kernels, and workload shape. **Do not rely on `inform` output as a guarantee against OOM, swap thrash, or SLO violations.**

## 2. Third-Party Model Licenses, Checksums & Provenance

- `inform` does **not** host, distribute, endorse, or license any model weights.
- Built-in catalog entries provide convenience metadata only. `LicenseSPDX`, `OriginRegion`, artifact repo pointers, and unverified fields **may be incomplete or outdated** — always verify the upstream model card, license terms, cryptographic hashes (`SHA-256`), and acceptable-use restrictions before downloading or deploying any model.
- References to external runtimes (`mlx_lm`, `llama.cpp`, `ollama`, `vLLM`, `SGLang`) do not imply affiliation or endorsement.

## 3. Governance, Policy & Compliance Disclaimer

- `inform` is an engineering planning aid, **not legal, regulatory, or InfoSec advice or certification**.
- **v0.1 limitations:** Waiver signatures are checked for **presence and expiration only** (no cryptographic ECDSA verification yet). Custom OPA/Rego rules outside the built-in subset emit warnings and are **not evaluated**.
- You are solely responsible for validating compliance with applicable laws and frameworks (e.g., ISO-42001, EU AI Act, SOC 2, NIST AI RMF, export controls).

## 4. User-Executed Commands

- `inform` emits CLI commands and deployment manifests for review; it does not automatically download weights or execute those commands.
- You are responsible for reviewing emitted commands, disk space, network egress, and runtime permissions before running them on your machine or infrastructure.

## 5. License & No Warranty

`inform` is licensed under the **Apache License, Version 2.0** (see [`LICENSE`](LICENSE)). The software is provided **"AS IS"**, without warranties or conditions of any kind, either express or implied. In no event shall the authors or contributors be liable for damages arising from the use of `inform` or any emitted command, manifest, or plan.
