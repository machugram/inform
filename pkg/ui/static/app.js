(() => {
  const $ = (id) => document.getElementById(id);
  const ctx = $("ctx");
  const ctxOut = $("ctx-out");
  const filterEngine = $("filter-engine");
  const filterSort = $("filter-sort");
  const modelSearch = $("model-search");
  const modelList = $("model-list");
  const status = $("status");
  const hwPill = $("hw-pill");
  const heroCard = $("hero-card");
  const optionsSection = $("options-section");
  const optionsList = $("options-list");
  const prunedList = $("pruned-list");
  const prunedCount = $("pruned-count");

  let allRecs = [];
  let activeGoal = "all";
  let selectedRecId = "";
  let allLLMs = [];
  let selectedIds = new Set();
  let downloadedIds = new Set();
  let currentFleet = null;
  let loadedCalibration = null;
  let disableDefaultCalibration = false;
  let lastCalibrationSource = "";

  // Theme toggle
  $("btn-theme").addEventListener("click", () => {
    const dark = document.documentElement.classList.toggle("dark");
    try { localStorage.setItem("inform-ui-theme", dark ? "dark" : "light"); } catch {}
  });

  // Simple tab switching with active pill state
  function showView(name) {
    $("view-local").hidden = name !== "local";
    $("view-custom").hidden = name !== "custom";
    $("view-downloaded").hidden = name !== "downloaded";
    $("view-guide").hidden = name !== "guide";
    $("view-lock").hidden = name !== "lock";
    document.querySelectorAll(".nav-pill").forEach((b) => {
      const active = b.dataset.view === name;
      b.classList.toggle("active", active);
      b.setAttribute("aria-selected", String(active));
    });
  }
  $("btn-tab-local").addEventListener("click", () => showView("local"));
  $("btn-tab-custom").addEventListener("click", () => { showView("custom"); updateCustomSizer(); });
  $("btn-tab-downloaded").addEventListener("click", () => { showView("downloaded"); loadDownloaded(); });
  $("btn-tab-guide").addEventListener("click", () => showView("guide"));
  $("btn-tab-lock").addEventListener("click", () => showView("lock"));
  $("btn-back-local").addEventListener("click", () => showView("local"));
  $("btn-back-from-guide").addEventListener("click", () => showView("local"));
  $("btn-back-from-custom").addEventListener("click", () => showView("local"));
  $("btn-back-from-downloaded").addEventListener("click", () => showView("local"));

  // Goal pills
  document.querySelectorAll(".goal").forEach((btn) => {
    btn.addEventListener("click", () => {
      activeGoal = btn.dataset.goal;
      document.querySelectorAll(".goal").forEach((b) => b.classList.toggle("active", b === btn));
      selectedRecId = "";
      renderView();
    });
  });

  ctx.addEventListener("input", () => { ctxOut.textContent = ctx.value; });
  ctx.addEventListener("change", () => size());
  filterEngine.addEventListener("change", () => size());
  filterSort.addEventListener("change", () => size());
  $("cache-dir").addEventListener("change", () => size());
  modelSearch.addEventListener("input", () => renderModelList());

  $("calib-file").addEventListener("change", async (e) => {
    const file = e.target.files && e.target.files[0];
    if (!file) return;
    try {
      const parsed = JSON.parse(await file.text());
      if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
        throw new Error("Expected a calibration profile JSON object from inform calibrate fit");
      }
      loadedCalibration = parsed;
      disableDefaultCalibration = false;
      $("btn-calib-clear").hidden = false;
      size();
    } catch (err) {
      showStatus(`Could not load calib.json: ${err.message || err}`, true);
    }
  });
  $("btn-calib-clear").addEventListener("click", () => {
    loadedCalibration = null;
    disableDefaultCalibration = true;
    $("calib-file").value = "";
    $("btn-calib-clear").hidden = true;
    size();
  });

  function showStatus(msg, isErr) {
    status.hidden = !msg;
    status.textContent = msg || "";
    status.classList.toggle("err", !!isErr);
  }

  function esc(s) {
    return String(s == null ? "" : s).replace(/[&<>"']/g, (c) => ({
      "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
    })[c]);
  }

  function shortName(id) {
    const parts = String(id || "").split("/");
    return parts.length > 1 ? parts[parts.length - 1] : id;
  }

  function prettyQuant(q) {
    if (!q) return "";
    if (q.includes("4bit") || q.includes("q4") || q.includes("int4") || q.includes("fp4")) return "4-bit";
    if (q.includes("8bit") || q.includes("q8") || q.includes("fp8")) return "8-bit";
    if (q.includes("q6")) return "6-bit";
    if (q.includes("q5")) return "5-bit";
    return q;
  }

  function hwLabel(fleet) {
    const pool = fleet && fleet.pools && fleet.pools[0];
    if (!pool) return "Unknown machine";
    if (pool.gpu) {
      const g = pool.gpu;
      const vendor = g.vendor === "apple" ? "Apple " : (g.vendor === "nvidia" ? "NVIDIA " : "");
      return `${vendor}${g.chip.replace(/-/g, " ")} · ${g.vram_gb} GB`;
    }
    return `${pool.cpu.cores} CPU · ${pool.cpu.ram_gb} GB RAM`;
  }

  function totalHostMemGB() {
    const pool = currentFleet && currentFleet.pools && currentFleet.pools[0];
    if (!pool) return 0;
    if (pool.gpu && pool.gpu.vram_gb > 0) return pool.gpu.vram_gb;
    return (pool.cpu && pool.cpu.ram_gb) || 0;
  }

  async function api(path, opts) {
    const res = await fetch(path, {
      headers: { Accept: "application/json", ...(opts && opts.body ? { "Content-Type": "application/json" } : {}) },
      ...opts,
    });
    const text = await res.text();
    let data;
    try { data = JSON.parse(text); } catch { data = { raw: text }; }
    if (!res.ok) throw new Error((data && (data.error || data.message)) || res.statusText || "request failed");
    return data;
  }

  function goalFilteredRecs() {
    const recs = allRecs.slice();
    if (activeGoal === "coding") {
      const coding = recs.filter((r) => r.selected_model.id.toLowerCase().includes("coder"));
      if (coding.length) return coding;
    }
    if (activeGoal === "reasoning") {
      const r1 = recs.filter((r) => {
        const id = r.selected_model.id.toLowerCase();
        return id.includes("r1") || id.includes("qwen3");
      });
      if (r1.length) return r1;
    }
    if (activeGoal === "fast") {
      return recs.sort((a, b) => b.performance_estimate.replica_decode_tok_s - a.performance_estimate.replica_decode_tok_s);
    }
    return recs;
  }

  function friendlyReason(p) {
    if (p.remediation) {
      return p.remediation
        .replace(/^try /, "Try ")
        .replace(/^needs /, "Needs ")
        .replace(/--ctx (\d+)/, "$1 context");
    }
    return p.detail || p.reason;
  }

  function renderHero(r) {
    const w = r.memory_per_gpu_gb.weights || 0;
    const a = r.memory_per_gpu_gb.activations || 0;
    const o = r.memory_per_gpu_gb.runtime_overhead || 0;
    const used = w + a + o;
    const hostGB = totalHostMemGB();
    const pct = hostGB > 0 ? Math.min(100, (used / hostGB) * 100) : 50;
    const toks = Math.round(r.performance_estimate.replica_decode_tok_s);
    const model = allLLMs.find((m) => m.id === r.selected_model.id);
    const sizeLabel = model ? `${Number(model.total_params_b).toFixed(1)}B params` : "";
    const meta = [sizeLabel, prettyQuant(r.selected_model.quantization), r.placement.engine].filter(Boolean).join(" · ");

    heroCard.hidden = false;
    $("hero-name").textContent = shortName(r.selected_model.id);
    $("hero-meta").textContent = meta;
    $("hero-toks").textContent = `~${toks}`;
    $("hero-mem-label").textContent = hostGB > 0 ? `${used.toFixed(1)} of ${hostGB.toFixed(0)} GB` : `${used.toFixed(1)} GB`;
    $("hero-mem-fill").style.width = `${pct}%`;
    $("hero-cmd").textContent = r.command || "";
    const pe = r.performance_estimate || {};
    const calNote = $("cal-note");
    if (calNote) {
      if (pe.calibration_status === "calibrated") {
        const src = lastCalibrationSource && lastCalibrationSource !== "uploaded" ? ` · ${lastCalibrationSource}` : "";
        calNote.textContent = `Calibrated to your machine (±${Number(pe.confidence_band_pct || 0).toFixed(1)}% fitted band)${src}.`;
        $("btn-calib-clear").hidden = false;
      } else if (loadedCalibration || lastCalibrationSource) {
        calNote.textContent = `Calibration loaded, no matching profile for ${r.placement.engine} — showing uncalibrated (±18%).`;
      } else {
        calNote.textContent = "Estimates are uncalibrated (±18%) until you load a local calibration file.";
      }
    }
  }

  function renderView() {
    const recs = goalFilteredRecs();
    if (!recs.length) {
      heroCard.hidden = true;
      optionsSection.hidden = true;
      showStatus("Nothing fits safely with these settings. Try lowering context in Customize below.");
      return;
    }
    showStatus("");
    let chosen = recs.find((r) => r.selected_model.id === selectedRecId) || recs[0];
    selectedRecId = chosen.selected_model.id;
    renderHero(chosen);

    const others = recs.filter((r) => r !== chosen);
    optionsSection.hidden = others.length === 0;
    optionsList.innerHTML = others.map((r) => {
      const used = (r.memory_per_gpu_gb.weights + r.memory_per_gpu_gb.activations + r.memory_per_gpu_gb.runtime_overhead).toFixed(1);
      const toks = Math.round(r.performance_estimate.replica_decode_tok_s);
      const q = prettyQuant(r.selected_model.quantization);
      const nameKey = shortName(r.selected_model.id).toLowerCase();
      const onDisk = Array.from(downloadedIds).some((d) => d.includes(nameKey));
      const badge = onDisk ? `<span class="on-disk-badge">On disk</span>` : "";
      return `
        <button type="button" class="option-row" data-id="${esc(r.selected_model.id)}">
          <div>
            <div class="opt-name">${esc(shortName(r.selected_model.id))}${badge}</div>
            <div class="opt-sub">${esc(q)} · ${esc(r.placement.engine)}</div>
          </div>
          <div class="opt-stats">
            <div>~${toks} tok/s</div>
            <div class="opt-mem">${used} GB</div>
          </div>
        </button>`;
    }).join("");

    optionsList.querySelectorAll(".option-row").forEach((btn) => {
      btn.addEventListener("click", () => {
        selectedRecId = btn.dataset.id;
        renderView();
        heroCard.scrollIntoView({ behavior: "smooth", block: "nearest" });
      });
    });
  }

  function renderPruned(pruned) {
    const rows = pruned || [];
    prunedCount.textContent = String(rows.length);
    if (!rows.length) {
      prunedList.innerHTML = `<p class="muted">Every model in the catalog fits.</p>`;
      return;
    }
    prunedList.innerHTML = rows.map((p) => `
      <div class="pruned-row">
        <span class="pruned-name">${esc(shortName(p.model_id))}</span>
        <span class="pruned-why">${esc(friendlyReason(p))}</span>
      </div>`).join("");
  }

  function renderModelList() {
    const q = modelSearch.value.trim().toLowerCase();
    const filtered = allLLMs.filter((m) => !q || m.id.toLowerCase().includes(q));
    modelList.innerHTML = "";
    for (const m of filtered) {
      const lbl = document.createElement("label");
      lbl.className = "model-item";
      const cb = document.createElement("input");
      cb.type = "checkbox";
      cb.checked = selectedIds.has(m.id);
      cb.addEventListener("change", () => {
        if (cb.checked) selectedIds.add(m.id);
        else selectedIds.delete(m.id);
        size();
      });
      const name = document.createElement("span");
      name.className = "m-name";
      name.textContent = shortName(m.id);
      const meta = document.createElement("span");
      meta.className = "m-meta";
      meta.textContent = `${m.total_params_b}B`;
      lbl.append(cb, name, meta);
      modelList.appendChild(lbl);
    }
  }

  const engineLabels = {
    mlx: "mlx",
    llamacpp: "llama.cpp",
    ollama: "ollama",
    vllm: "vLLM",
    sglang: "SGLang",
    trtllm: "TensorRT-LLM",
  };

  function populateEngines(engines) {
    if (!Array.isArray(engines) || !engines.length) return;
    const prev = filterEngine.value;
    filterEngine.innerHTML = `<option value="">Any engine</option>` + engines
      .map((e) => `<option value="${esc(e)}">${esc(engineLabels[e] || e)}</option>`)
      .join("");
    if (prev && engines.includes(prev)) filterEngine.value = prev;
  }

  async function loadProbe() {
    const data = await api("/api/probe");
    currentFleet = data.fleet;
    hwPill.textContent = hwLabel(data.fleet);
    populateEngines(data.engines);
    $("bind").textContent = data.bind || "127.0.0.1";
    if (data.version) $("version").textContent = `v${data.version}`;
  }

  async function loadCatalog() {
    const data = await api("/api/catalog");
    allLLMs = (data.models || []).filter((m) => m.model_type === "llm");
    renderModelList();
  }

  async function size() {
    showStatus("");
    try {
      const data = await api("/api/local", {
        method: "POST",
        body: JSON.stringify({
          ctx: Number(ctx.value),
          models: Array.from(selectedIds),
          engine: filterEngine.value,
          sort: filterSort.value,
          cache_dir: $("cache-dir").value.trim(),
          ...(loadedCalibration ? { calibration: loadedCalibration } : {}),
          ...(disableDefaultCalibration ? { no_calibration: true } : {}),
        }),
      });
      allRecs = data.recommendations || [];
      lastCalibrationSource = data.calibration_source || "";
      renderView();
      renderPruned((data.policy_evaluation && data.policy_evaluation.candidate_audit && data.policy_evaluation.candidate_audit.pruned) || []);
    } catch (e) {
      showStatus(String(e.message || e), true);
    }
  }

  // Lockfile Explorer (client-side only)
  $("lock-file").addEventListener("change", async (e) => {
    const file = e.target.files && e.target.files[0];
    if (!file) return;
    try {
      const lock = JSON.parse(await file.text());
      renderLockfile(lock);
    } catch (err) {
      $("lock-empty").hidden = false;
      $("lock-empty").textContent = `Could not parse lockfile: ${err.message || err}`;
      $("lock-summary").hidden = true;
      $("lock-recs").innerHTML = "";
    }
  });

  function renderLockfile(lock) {
    $("lock-empty").hidden = true;
    const sum = $("lock-summary");
    sum.hidden = false;
    const digest = (lock.deterministic_digest_sha256 || "—").slice(0, 12);
    const fits = lock.fleet_allocation_summary && lock.fleet_allocation_summary.fits_in_fleet;
    const pol = (lock.policy_evaluation && lock.policy_evaluation.selected_plan_status) || "—";
    const recs = lock.recommendations || [];
    sum.innerHTML = `
      <div class="stat-card"><div class="label">Digest</div><div class="val">${esc(digest)}</div></div>
      <div class="stat-card"><div class="label">Fits fleet</div><div class="val">${fits ? "Yes" : "No"}</div></div>
      <div class="stat-card"><div class="label">Policy</div><div class="val">${esc(pol)}</div></div>
      <div class="stat-card"><div class="label">Workloads</div><div class="val">${recs.length}</div></div>`;
    $("lock-recs").innerHTML = recs.map((r) => {
      const cost = r.economics_usd ? `$${Number(r.economics_usd.monthly_total_fleet_cost || 0).toFixed(0)}/mo` : "";
      const p = r.placement || {};
      const par = p.parallelism || {};
      return `
        <div class="lock-rec">
          <div class="lock-rec-head">
            <strong>${esc(r.workload_id)} → ${esc(shortName(r.selected_model && r.selected_model.id))}</strong>
            <span class="mono">${esc(cost)}</span>
          </div>
          <div class="lock-rec-meta">
            <span>${esc(p.engine)} · ${esc(prettyQuant(r.selected_model && r.selected_model.quantization))}</span>
            <span>TP=${par.tp || 1} PP=${par.pp || 1}</span>
            <span>${p.total_gpus_allocated || 0} GPUs</span>
          </div>
        </div>`;
    }).join("");
  }

  $("btn-copy").addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText($("hero-cmd").textContent);
      $("btn-copy").textContent = "Copied!";
      setTimeout(() => { $("btn-copy").textContent = "Copy command"; }, 1400);
    } catch {
      showStatus("Select the command above and copy it manually.", true);
    }
  });
  $("btn-probe").addEventListener("click", () => loadProbe().then(() => size()).catch((e) => showStatus(String(e), true)));
  $("btn-clear-sel").addEventListener("click", () => {
    selectedIds.clear();
    modelSearch.value = "";
    renderModelList();
    size();
  });

  // Intuitive Open-Weight Model Sizer
  function fmtMem(gb) {
    if (gb >= 1000) return `${(gb / 1000).toFixed(2)} TB`;
    return `${Math.round(gb)} GB`;
  }

  function updateCustomSizer() {
    const paramsB = Math.max(0.5, Number($("custom-params").value) || 70);
    const prec = $("custom-prec").value;
    const ctxTokens = Number($("custom-ctx").value) || 32768;
    const name = $("custom-name").value.trim() || "Custom model";
    const bytesPerParam = prec === "4bit" ? 0.55 : (prec === "fp8" ? 1.05 : 2.0);
    const weightsGB = paramsB * bytesPerParam;
    // Rough KV + activation/runtime overhead estimate scaled by context & size
    const kvBaseGB = (paramsB <= 15 ? 0.08 : (paramsB <= 80 ? 0.18 : 0.35)) * (ctxTokens / 1024);
    const ovhGB = Math.max(2, weightsGB * 0.06);
    const totalGB = weightsGB + kvBaseGB + ovhGB;

    $("custom-w-gb").textContent = fmtMem(weightsGB);
    $("custom-kv-gb").textContent = fmtMem(kvBaseGB + ovhGB);
    $("custom-total-gb").textContent = fmtMem(totalGB);

    const hostGB = totalHostMemGB();
    const usableHost = hostGB > 0 ? hostGB * 0.55 : 0;
    const verdict = $("custom-verdict");
    if (usableHost > 0 && totalGB <= usableHost) {
      verdict.textContent = `Yes — ${name} fits comfortably on your machine (~${fmtMem(totalGB)} of ${fmtMem(hostGB)}).`;
    } else if (hostGB > 0) {
      const ratio = (totalGB / Math.max(usableHost, 1)).toFixed(0);
      verdict.textContent = `Too large for this machine — needs ~${fmtMem(totalGB)} (~${ratio}× your usable memory).`;
    } else {
      verdict.textContent = `${name} needs roughly ${fmtMem(totalGB)} total GPU/unified memory.`;
    }

    const tiers = [
      { label: "Apple Silicon laptop (18–36 GB)", cap: 24 },
      { label: "Apple Mac Studio / M4 Max (128 GB)", cap: 96 },
      { label: "1× H100 / A100 (80 GB)", cap: 72 },
      { label: "1× H200 (141 GB)", cap: 126 },
      { label: "1× 8×H100 node (640 GB)", cap: 576 },
      { label: "1× 8×H200 node (1.13 TB)", cap: 1015 },
      { label: "1× 8×B200 / MI300X node (1.54 TB)", cap: 1380 },
      { label: "2× 8×H200 / B200 nodes (2.2–3.1 TB)", cap: 2760 },
      { label: "4× 8×H200 nodes (4.5 TB)", cap: 4060 },
    ];
    $("custom-hw-list").innerHTML = tiers.map((t) => {
      const fits = totalGB <= t.cap;
      const tight = !fits && totalGB <= t.cap * 1.15;
      const badge = fits ? "Fits" : (tight ? "Tight" : "Too small");
      const cls = fits ? "hw-tier-badge fits" : "hw-tier-badge";
      return `<div class="hw-tier-row"><span>${esc(t.label)}</span><span class="${cls}">${badge}</span></div>`;
    }).join("");
  }

  ["custom-name", "custom-params", "custom-prec", "custom-ctx"].forEach((id) => {
    $(id).addEventListener("input", updateCustomSizer);
    $(id).addEventListener("change", updateCustomSizer);
  });

  document.querySelectorAll(".preset-btn").forEach((btn) => {
    btn.addEventListener("click", () => {
      document.querySelectorAll(".preset-btn").forEach((b) => b.classList.toggle("active", b === btn));
      $("custom-name").value = btn.dataset.name;
      $("custom-params").value = btn.dataset.params;
      $("custom-ctx").value = btn.dataset.ctx;
      updateCustomSizer();
    });
  });

  $("custom-config-file").addEventListener("change", async (e) => {
    const file = e.target.files && e.target.files[0];
    if (!file) return;
    try {
      const cfg = JSON.parse(await file.text());
      const L = Number(cfg.num_hidden_layers || 32);
      const H = Number(cfg.hidden_size || 4096);
      const I = Number(cfg.intermediate_size || H * 3);
      const V = Number(cfg.vocab_size || 32000);
      const experts = Number(cfg.num_local_experts || cfg.n_routed_experts || 1);
      const moeI = Number(cfg.moe_intermediate_size || I);
      const attn = 4 * H * H;
      const ffn = experts > 1 ? experts * 3 * H * moeI : 3 * H * I;
      const emb = 2 * V * H;
      const estB = (L * (attn + ffn) + emb) / 1e9;
      $("custom-name").value = file.name.replace(/\.json$/i, "") || "Imported model";
      $("custom-params").value = estB.toFixed(1);
      if (cfg.max_position_embeddings) {
        const ctxVal = Number(cfg.max_position_embeddings);
        if (ctxVal >= 131072) $("custom-ctx").value = "131072";
        else if (ctxVal >= 32768) $("custom-ctx").value = "32768";
        else if (ctxVal >= 16384) $("custom-ctx").value = "16384";
        else $("custom-ctx").value = "8192";
      }
      document.querySelectorAll(".preset-btn").forEach((b) => b.classList.remove("active"));
      updateCustomSizer();
    } catch (err) {
      $("custom-verdict").textContent = `Could not parse config.json: ${err.message || err}`;
    }
  });

  // Downloaded models manager
  try {
    const savedCacheDir = localStorage.getItem("inform-cache-dir") || "";
    if (savedCacheDir) {
      $("cache-dir").value = savedCacheDir;
      $("dl-cache-dir").value = savedCacheDir;
    }
  } catch {}

  function saveCacheDir(val) {
    try { localStorage.setItem("inform-cache-dir", val); } catch {}
    $("cache-dir").value = val;
    $("dl-cache-dir").value = val;
  }
  $("cache-dir").addEventListener("change", () => saveCacheDir($("cache-dir").value.trim()));
  $("dl-cache-dir").addEventListener("change", () => saveCacheDir($("dl-cache-dir").value.trim()));

  async function loadDownloaded() {
    const dir = $("dl-cache-dir").value.trim() || $("cache-dir").value.trim();
    if (dir) saveCacheDir(dir);
    const qs = dir ? `?cache_dir=${encodeURIComponent(dir)}` : "";
    try {
      const data = await api(`/api/models${qs}`);
      const entries = data.entries || [];
      downloadedIds = new Set(entries.map((e) => String(e.model_id || "").toLowerCase()));
      renderView();
      $("dl-empty").hidden = entries.length > 0;
      $("dl-list").hidden = entries.length === 0;
      $("dl-summary").textContent = entries.length
        ? `${entries.length} model(s) · ${Number(data.total_gb || 0).toFixed(2)} GB total`
        : "";
      $("dl-list").innerHTML = entries.map((e) => `
        <div class="option-row" style="cursor:default;">
          <div style="min-width:0; flex:1;">
            <div class="opt-name">${esc(e.model_id)}</div>
            <div class="opt-sub mono" style="overflow:hidden; text-overflow:ellipsis; white-space:nowrap;">${esc(e.runtime)} · ${esc(e.path)}</div>
          </div>
          <div style="display:flex; align-items:center; gap:12px;">
            <span class="mono" style="font-size:0.82rem;">${Number(e.size_gb || 0).toFixed(2)} GB</span>
            <button type="button" class="ghost tiny btn-del-model" data-path="${esc(e.path)}" data-name="${esc(e.model_id)}">Delete</button>
          </div>
        </div>`).join("");
      $("dl-list").querySelectorAll(".btn-del-model").forEach((btn) => {
        let timer = null;
        btn.addEventListener("click", async () => {
          if (!btn.classList.contains("confirming")) {
            btn.classList.add("confirming");
            btn.textContent = "Confirm delete";
            timer = setTimeout(() => {
              btn.classList.remove("confirming");
              btn.textContent = "Delete";
            }, 4000);
            return;
          }
          clearTimeout(timer);
          btn.disabled = true;
          btn.textContent = "Deleting…";
          try {
            await api("/api/models", {
              method: "DELETE",
              body: JSON.stringify({ path: btn.dataset.path, cache_dir: $("dl-cache-dir").value.trim() }),
            });
            loadDownloaded();
          } catch (err) {
            btn.disabled = false;
            btn.classList.remove("confirming");
            btn.textContent = "Delete";
            $("dl-summary").textContent = String(err.message || err);
          }
        });
      });
    } catch (err) {
      $("dl-summary").textContent = String(err.message || err);
    }
  }
  $("btn-scan-dl").addEventListener("click", loadDownloaded);
  $("btn-refresh-downloaded").addEventListener("click", loadDownloaded);

  Promise.all([loadProbe(), loadCatalog()])
    .then(() => size())
    .then(() => loadDownloaded())
    .then(() => updateCustomSizer())
    .catch((e) => showStatus(String(e), true));
})();
