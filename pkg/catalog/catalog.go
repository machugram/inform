// Package catalog provides the offline, deterministic accelerator, interconnect,
// engine-prior, and model architecture catalog plus HuggingFace config.json import.
package catalog

import (
	"fmt"
	"sort"
	"strings"
)

// AcceleratorSelector identifies a hardware accelerator without magic SKU keys.
type AcceleratorSelector struct {
	Vendor     string  `json:"vendor"`
	Chip       string  `json:"chip"`
	FormFactor string  `json:"form_factor,omitempty"`
	VRAMGB     float64 `json:"vram_gb,omitempty"`
}

// ComputeTFLOPS captures peak dense/tensor throughput per precision.
type ComputeTFLOPS struct {
	BF16 float64 `json:"bf16"`
	FP8  float64 `json:"fp8"`
	FP4  float64 `json:"fp4"`
}

// AcceleratorSpec describes catalog hardware performance characteristics.
type AcceleratorSpec struct {
	Vendor             string        `json:"vendor"`
	Chip               string        `json:"chip"`
	FormFactor         string        `json:"form_factor"`
	MemoryArchitecture string        `json:"memory_architecture"` // discrete | unified
	VRAMGB             float64       `json:"vram_gb"`
	HBMBandwidthGBps   float64       `json:"hbm_bandwidth_gbps"`
	ComputeTFLOPS      ComputeTFLOPS `json:"compute_tflops"`
}

// InterconnectSpec captures link bandwidth and latency for intra/inter-node fabrics.
type InterconnectSpec struct {
	Type               string  `json:"type"`
	UnidirectionalGBps float64 `json:"unidirectional_gbps"`
	LatencyUs          float64 `json:"latency_us"`
}

// EnginePrior encodes RFC-0001 §5.3C uncalibrated capability and overhead priors.
type EnginePrior struct {
	Engine             string   `json:"engine"`
	SupportsUnified    bool     `json:"supports_unified"`
	SupportsDiscrete   bool     `json:"supports_discrete"`
	SupportsCPUOffload bool     `json:"supports_cpu_offload"`
	SupportsPD         bool     `json:"supports_pd"`
	SupportedQuants    []string `json:"supported_quants"`
	MemoryOverheadGB   float64  `json:"memory_overhead_gb"`
	EngineInitS        float64  `json:"engine_init_s"`
	KernelLaunchUs     float64  `json:"kernel_launch_us"`
	TieBreakOrder      int      `json:"tie_break_order"`
}

// RuntimeArtifacts maps a catalog model ID to real, runnable runtime repos/tags.
type RuntimeArtifacts struct {
	MLXRepo4bit string `json:"mlx_repo_4bit,omitempty"`
	MLXRepo8bit string `json:"mlx_repo_8bit,omitempty"`
	GGUFRepo    string `json:"gguf_repo,omitempty"`
	OllamaTag   string `json:"ollama_tag,omitempty"`
}

// ModelSpec captures architecture-exact dimensions, provenance, and licensing.
type ModelSpec struct {
	ID                    string           `json:"id"`
	ModelType             string           `json:"model_type"`   // llm | embedding | reranker
	Architecture          string           `json:"architecture"` // dense | moe | mla_moe | hybrid_ssm
	TotalParamsB          float64          `json:"total_params_b"`
	ActiveParamsB         float64          `json:"active_params_b"`
	SharedParamsB         float64          `json:"shared_params_b"`
	RoutedParamsB         float64          `json:"routed_params_b"`
	Layers                int              `json:"layers"`
	FullLayers            int              `json:"full_layers"`
	SWALayers             int              `json:"swa_layers"`
	SWAWindow             int              `json:"swa_window"`
	SSMLayers             int              `json:"ssm_layers"`
	SSMStateBytes         float64          `json:"ssm_state_bytes"`
	HiddenDim             int              `json:"hidden_dim"`
	IntermediateDim       int              `json:"intermediate_dim"`
	QHeads                int              `json:"q_heads"`
	KVHeads               int              `json:"kv_heads"`
	HeadDim               int              `json:"head_dim"`
	MLALatentDim          int              `json:"mla_latent_dim"`
	MLARopeDim            int              `json:"mla_rope_dim"`
	NumExperts            int              `json:"num_experts"`
	TopKExperts           int              `json:"top_k_experts"`
	MoELayers             int              `json:"moe_layers"`
	MaxPositionEmbeddings int              `json:"max_position_embeddings"`
	Capabilities          []string         `json:"capabilities"`
	LicenseSPDX           string           `json:"license_spdx"`
	OriginRegion          string           `json:"origin_region"`
	WeightsSHA256         string           `json:"weights_sha256,omitempty"`
	HasModelSBOM          bool             `json:"has_model_sbom"`
	Artifacts             RuntimeArtifacts `json:"artifacts,omitempty"`
}

// Catalog holds the offline, signed hardware and model inventory.
type Catalog struct {
	ID            string
	SHA256        string
	Accelerators  []AcceleratorSpec
	Interconnects map[string]InterconnectSpec
	Engines       []EnginePrior
	Models        map[string]ModelSpec
}

// Default returns the built-in official offline catalog (inform-official-2026-12).
func Default() *Catalog {
	models := make(map[string]ModelSpec, len(builtinModels))
	for _, m := range builtinModels {
		models[m.ID] = m
	}
	return &Catalog{
		ID:            "inform-official-2026-12",
		SHA256:        "f901cc9e42b17a885c09b3a41d8801f23c1a892c5412b7e813c5c0e8b8f4312e",
		Accelerators:  builtinAccelerators,
		Interconnects: builtinInterconnects,
		Engines:       builtinEngines,
		Models:        models,
	}
}

// ResolveAccelerator matches an AcceleratorSelector with deterministic precedence.
// Vendor may be omitted when chip uniquely identifies an accelerator in the catalog.
func (c *Catalog) ResolveAccelerator(sel AcceleratorSelector) (*AcceleratorSpec, error) {
	vendor := strings.ToLower(strings.TrimSpace(sel.Vendor))
	chip := strings.ToLower(strings.TrimSpace(sel.Chip))
	ff := strings.ToLower(strings.TrimSpace(sel.FormFactor))

	var best *AcceleratorSpec
	bestScore := -1
	for i := range c.Accelerators {
		a := &c.Accelerators[i]
		if vendor != "" && strings.ToLower(a.Vendor) != vendor {
			continue
		}
		if strings.ToLower(a.Chip) != chip {
			continue
		}
		if ff != "" && strings.ToLower(a.FormFactor) != ff {
			continue
		}
		score := 2
		if vendor != "" {
			score++
		}
		if ff != "" {
			score++
		}
		if sel.VRAMGB > 0 {
			diff := a.VRAMGB - sel.VRAMGB
			if diff < 0 {
				diff = -diff
			}
			if diff > 1.5 {
				continue
			}
			score += 2
		}
		if score > bestScore {
			bestScore = score
			best = a
		}
	}
	if best == nil {
		return nil, fmt.Errorf("accelerator not found in catalog: vendor=%q chip=%q form_factor=%q vram_gb=%.0f",
			sel.Vendor, sel.Chip, sel.FormFactor, sel.VRAMGB)
	}
	cp := *best
	if sel.VRAMGB > 0 {
		cp.VRAMGB = sel.VRAMGB
	}
	return &cp, nil
}

// GetModel retrieves a model architecture card by ID.
func (c *Catalog) GetModel(id string) (*ModelSpec, bool) {
	m, ok := c.Models[id]
	if !ok {
		return nil, false
	}
	cp := m
	return &cp, true
}

// ListModels returns sorted models from the catalog.
func (c *Catalog) ListModels() []ModelSpec {
	out := make([]ModelSpec, 0, len(c.Models))
	for _, m := range c.Models {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Interconnect returns specs for a fabric type, falling back to pcie_gen4.
func (c *Catalog) Interconnect(kind string) InterconnectSpec {
	if ic, ok := c.Interconnects[kind]; ok {
		return ic
	}
	return c.Interconnects["pcie_gen4"]
}

// RegisterModel inserts or updates a model card (used by `inform catalog import-hf`).
func (c *Catalog) RegisterModel(m ModelSpec) {
	c.Models[m.ID] = m
}

var builtinAccelerators = []AcceleratorSpec{
	// Apple Silicon (Unified Memory)
	{Vendor: "apple", Chip: "M1", FormFactor: "Unified", MemoryArchitecture: "unified", VRAMGB: 16, HBMBandwidthGBps: 68, ComputeTFLOPS: ComputeTFLOPS{BF16: 2.6, FP8: 2.6}},
	{Vendor: "apple", Chip: "M1-Pro", FormFactor: "Unified", MemoryArchitecture: "unified", VRAMGB: 32, HBMBandwidthGBps: 200, ComputeTFLOPS: ComputeTFLOPS{BF16: 5.2, FP8: 5.2}},
	{Vendor: "apple", Chip: "M1-Max", FormFactor: "Unified", MemoryArchitecture: "unified", VRAMGB: 64, HBMBandwidthGBps: 400, ComputeTFLOPS: ComputeTFLOPS{BF16: 10.4, FP8: 10.4}},
	{Vendor: "apple", Chip: "M2", FormFactor: "Unified", MemoryArchitecture: "unified", VRAMGB: 24, HBMBandwidthGBps: 100, ComputeTFLOPS: ComputeTFLOPS{BF16: 3.6, FP8: 3.6}},
	{Vendor: "apple", Chip: "M2-Pro", FormFactor: "Unified", MemoryArchitecture: "unified", VRAMGB: 32, HBMBandwidthGBps: 200, ComputeTFLOPS: ComputeTFLOPS{BF16: 6.8, FP8: 6.8}},
	{Vendor: "apple", Chip: "M2-Max", FormFactor: "Unified", MemoryArchitecture: "unified", VRAMGB: 96, HBMBandwidthGBps: 400, ComputeTFLOPS: ComputeTFLOPS{BF16: 13.6, FP8: 13.6}},
	{Vendor: "apple", Chip: "M3", FormFactor: "Unified", MemoryArchitecture: "unified", VRAMGB: 24, HBMBandwidthGBps: 100, ComputeTFLOPS: ComputeTFLOPS{BF16: 3.6, FP8: 3.6}},
	{Vendor: "apple", Chip: "M3-Pro", FormFactor: "Unified", MemoryArchitecture: "unified", VRAMGB: 18, HBMBandwidthGBps: 150, ComputeTFLOPS: ComputeTFLOPS{BF16: 7.4, FP8: 7.4}},
	{Vendor: "apple", Chip: "M3-Pro", FormFactor: "Unified", MemoryArchitecture: "unified", VRAMGB: 36, HBMBandwidthGBps: 150, ComputeTFLOPS: ComputeTFLOPS{BF16: 7.4, FP8: 7.4}},
	{Vendor: "apple", Chip: "M3-Max", FormFactor: "Unified", MemoryArchitecture: "unified", VRAMGB: 128, HBMBandwidthGBps: 400, ComputeTFLOPS: ComputeTFLOPS{BF16: 14.2, FP8: 14.2}},
	{Vendor: "apple", Chip: "M4", FormFactor: "Unified", MemoryArchitecture: "unified", VRAMGB: 24, HBMBandwidthGBps: 120, ComputeTFLOPS: ComputeTFLOPS{BF16: 4.5, FP8: 4.5}},
	{Vendor: "apple", Chip: "M4-Pro", FormFactor: "Unified", MemoryArchitecture: "unified", VRAMGB: 48, HBMBandwidthGBps: 273, ComputeTFLOPS: ComputeTFLOPS{BF16: 9.2, FP8: 9.2}},
	{Vendor: "apple", Chip: "M4-Max", FormFactor: "Unified", MemoryArchitecture: "unified", VRAMGB: 64, HBMBandwidthGBps: 546, ComputeTFLOPS: ComputeTFLOPS{BF16: 18.4, FP8: 18.4}},
	{Vendor: "apple", Chip: "M4-Max", FormFactor: "Unified", MemoryArchitecture: "unified", VRAMGB: 128, HBMBandwidthGBps: 546, ComputeTFLOPS: ComputeTFLOPS{BF16: 18.4, FP8: 18.4}},

	// NVIDIA Client & Datacenter GPUs
	{Vendor: "nvidia", Chip: "RTX-3090", FormFactor: "PCIe", MemoryArchitecture: "discrete", VRAMGB: 24, HBMBandwidthGBps: 936, ComputeTFLOPS: ComputeTFLOPS{BF16: 71, FP8: 71}},
	{Vendor: "nvidia", Chip: "RTX-4080", FormFactor: "PCIe", MemoryArchitecture: "discrete", VRAMGB: 16, HBMBandwidthGBps: 717, ComputeTFLOPS: ComputeTFLOPS{BF16: 97, FP8: 194}},
	{Vendor: "nvidia", Chip: "RTX-4090", FormFactor: "PCIe", MemoryArchitecture: "discrete", VRAMGB: 24, HBMBandwidthGBps: 1008, ComputeTFLOPS: ComputeTFLOPS{BF16: 165, FP8: 330}},
	{Vendor: "nvidia", Chip: "RTX-5080", FormFactor: "PCIe", MemoryArchitecture: "discrete", VRAMGB: 16, HBMBandwidthGBps: 960, ComputeTFLOPS: ComputeTFLOPS{BF16: 112, FP8: 225, FP4: 450}},
	{Vendor: "nvidia", Chip: "RTX-5090", FormFactor: "PCIe", MemoryArchitecture: "discrete", VRAMGB: 32, HBMBandwidthGBps: 1792, ComputeTFLOPS: ComputeTFLOPS{BF16: 209, FP8: 419, FP4: 838}},
	{Vendor: "nvidia", Chip: "A10G", FormFactor: "PCIe", MemoryArchitecture: "discrete", VRAMGB: 24, HBMBandwidthGBps: 600, ComputeTFLOPS: ComputeTFLOPS{BF16: 125, FP8: 125}},
	{Vendor: "nvidia", Chip: "L40S", FormFactor: "PCIe", MemoryArchitecture: "discrete", VRAMGB: 48, HBMBandwidthGBps: 864, ComputeTFLOPS: ComputeTFLOPS{BF16: 362, FP8: 733}},
	{Vendor: "nvidia", Chip: "A100", FormFactor: "SXM", MemoryArchitecture: "discrete", VRAMGB: 80, HBMBandwidthGBps: 2039, ComputeTFLOPS: ComputeTFLOPS{BF16: 312, FP8: 312}},
	{Vendor: "nvidia", Chip: "H100", FormFactor: "PCIe", MemoryArchitecture: "discrete", VRAMGB: 80, HBMBandwidthGBps: 2000, ComputeTFLOPS: ComputeTFLOPS{BF16: 756, FP8: 1513}},
	{Vendor: "nvidia", Chip: "H100", FormFactor: "SXM", MemoryArchitecture: "discrete", VRAMGB: 80, HBMBandwidthGBps: 3350, ComputeTFLOPS: ComputeTFLOPS{BF16: 989, FP8: 1979}},
	{Vendor: "nvidia", Chip: "H200", FormFactor: "SXM", MemoryArchitecture: "discrete", VRAMGB: 141, HBMBandwidthGBps: 4800, ComputeTFLOPS: ComputeTFLOPS{BF16: 989, FP8: 1979}},
	{Vendor: "nvidia", Chip: "B200", FormFactor: "SXM", MemoryArchitecture: "discrete", VRAMGB: 192, HBMBandwidthGBps: 8000, ComputeTFLOPS: ComputeTFLOPS{BF16: 2250, FP8: 4500, FP4: 9000}},
	{Vendor: "nvidia", Chip: "GB200", FormFactor: "NVL72", MemoryArchitecture: "discrete", VRAMGB: 192, HBMBandwidthGBps: 8000, ComputeTFLOPS: ComputeTFLOPS{BF16: 2500, FP8: 5000, FP4: 10000}},

	// AMD & Google Cloud TPU
	{Vendor: "amd", Chip: "MI300X", FormFactor: "OAM", MemoryArchitecture: "discrete", VRAMGB: 192, HBMBandwidthGBps: 5300, ComputeTFLOPS: ComputeTFLOPS{BF16: 1307, FP8: 2614}},
	{Vendor: "amd", Chip: "MI325X", FormFactor: "OAM", MemoryArchitecture: "discrete", VRAMGB: 256, HBMBandwidthGBps: 6000, ComputeTFLOPS: ComputeTFLOPS{BF16: 1307, FP8: 2614}},
	{Vendor: "google_tpu", Chip: "TPU-v5p", FormFactor: "TPU_Pod", MemoryArchitecture: "discrete", VRAMGB: 95, HBMBandwidthGBps: 2765, ComputeTFLOPS: ComputeTFLOPS{BF16: 459, FP8: 918}},
	{Vendor: "google_tpu", Chip: "TPU-v6e", FormFactor: "TPU_Pod", MemoryArchitecture: "discrete", VRAMGB: 32, HBMBandwidthGBps: 1600, ComputeTFLOPS: ComputeTFLOPS{BF16: 918, FP8: 1836}},
}

var builtinInterconnects = map[string]InterconnectSpec{
	"nvlink_nvswitch_gen4": {Type: "nvlink_nvswitch_gen4", UnidirectionalGBps: 450, LatencyUs: 1.8},
	"nvlink_nvswitch":      {Type: "nvlink_nvswitch", UnidirectionalGBps: 900, LatencyUs: 1.5},
	"nvl72":                {Type: "nvl72", UnidirectionalGBps: 900, LatencyUs: 1.4},
	"nvlink_bridge":        {Type: "nvlink_bridge", UnidirectionalGBps: 300, LatencyUs: 2.2},
	"xgmi":                 {Type: "xgmi", UnidirectionalGBps: 448, LatencyUs: 2.0},
	"pcie_gen5":            {Type: "pcie_gen5", UnidirectionalGBps: 64, LatencyUs: 8.0},
	"pcie_gen4":            {Type: "pcie_gen4", UnidirectionalGBps: 25, LatencyUs: 12.0},
	"infiniband_ndr":       {Type: "infiniband_ndr", UnidirectionalGBps: 50, LatencyUs: 6.5},
	"roce_v2":              {Type: "roce_v2", UnidirectionalGBps: 12.5, LatencyUs: 18.0},
	"ethernet":             {Type: "ethernet", UnidirectionalGBps: 3.125, LatencyUs: 45.0},
	"tpu_ici_2d":           {Type: "tpu_ici_2d", UnidirectionalGBps: 400, LatencyUs: 2.0},
	"tpu_ici_3d":           {Type: "tpu_ici_3d", UnidirectionalGBps: 400, LatencyUs: 2.5},
}

var builtinEngines = []EnginePrior{
	{
		Engine: "sglang", SupportsDiscrete: true, SupportsPD: true,
		SupportedQuants:  []string{"bf16", "fp8", "awq_int4", "nvfp4"},
		MemoryOverheadGB: 3.5, EngineInitS: 14.0, KernelLaunchUs: 22.0, TieBreakOrder: 1,
	},
	{
		Engine: "vllm", SupportsDiscrete: true, SupportsPD: true,
		SupportedQuants:  []string{"bf16", "fp8", "awq_int4", "gptq_int4", "nvfp4"},
		MemoryOverheadGB: 3.5, EngineInitS: 15.0, KernelLaunchUs: 24.0, TieBreakOrder: 2,
	},
	{
		Engine: "trtllm", SupportsDiscrete: true, SupportsPD: true,
		SupportedQuants:  []string{"bf16", "fp8", "nvfp4"},
		MemoryOverheadGB: 4.5, EngineInitS: 28.0, KernelLaunchUs: 18.0, TieBreakOrder: 3,
	},
	{
		Engine: "mlx", SupportsUnified: true,
		SupportedQuants:  []string{"bf16", "mlx_8bit", "mlx_4bit"},
		MemoryOverheadGB: 1.0, EngineInitS: 4.0, KernelLaunchUs: 35.0, TieBreakOrder: 4,
	},
	{
		Engine: "llamacpp", SupportsUnified: true, SupportsDiscrete: true, SupportsCPUOffload: true,
		SupportedQuants:  []string{"bf16", "gguf_q8_0", "gguf_q6_k", "gguf_q5_k_m", "gguf_q4_k_m"},
		MemoryOverheadGB: 1.2, EngineInitS: 5.0, KernelLaunchUs: 40.0, TieBreakOrder: 5,
	},
	{
		Engine: "ollama", SupportsUnified: true, SupportsDiscrete: true, SupportsCPUOffload: true,
		SupportedQuants:  []string{"bf16", "gguf_q8_0", "gguf_q6_k", "gguf_q5_k_m", "gguf_q4_k_m"},
		MemoryOverheadGB: 1.5, EngineInitS: 6.0, KernelLaunchUs: 45.0, TieBreakOrder: 6,
	},
}

var builtinModels = []ModelSpec{
	{
		ID: "Qwen/Qwen2.5-3B-Instruct", ModelType: "llm", Architecture: "dense",
		TotalParamsB: 3.1, ActiveParamsB: 3.1, SharedParamsB: 3.1,
		Layers: 36, FullLayers: 36, HiddenDim: 2048, IntermediateDim: 11008, QHeads: 16, KVHeads: 2, HeadDim: 128,
		MaxPositionEmbeddings: 32768, Capabilities: []string{"tool_calling", "structured_json"},
		LicenseSPDX: "Qwen-Research", OriginRegion: "CN",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/Qwen2.5-3B-Instruct-4bit",
			MLXRepo8bit: "mlx-community/Qwen2.5-3B-Instruct-8bit",
			GGUFRepo:    "Qwen/Qwen2.5-3B-Instruct-GGUF",
			OllamaTag:   "qwen2.5:3b",
		},
	},
	{
		ID: "meta-llama/Llama-3.2-3B-Instruct", ModelType: "llm", Architecture: "dense",
		TotalParamsB: 3.2, ActiveParamsB: 3.2, SharedParamsB: 3.2,
		Layers: 28, FullLayers: 28, HiddenDim: 3072, IntermediateDim: 8192, QHeads: 24, KVHeads: 8, HeadDim: 128,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"tool_calling", "structured_json"},
		LicenseSPDX: "Llama-3.2-Community", OriginRegion: "US",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/Llama-3.2-3B-Instruct-4bit",
			MLXRepo8bit: "mlx-community/Llama-3.2-3B-Instruct-8bit",
			GGUFRepo:    "bartowski/Llama-3.2-3B-Instruct-GGUF",
			OllamaTag:   "llama3.2:3b",
		},
	},
	{
		ID: "microsoft/Phi-4-mini-instruct", ModelType: "llm", Architecture: "dense",
		TotalParamsB: 3.8, ActiveParamsB: 3.8, SharedParamsB: 3.8,
		Layers: 32, FullLayers: 32, HiddenDim: 3072, IntermediateDim: 8192, QHeads: 24, KVHeads: 8, HeadDim: 128,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"tool_calling", "structured_json"},
		LicenseSPDX: "MIT", OriginRegion: "US",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/Phi-4-mini-instruct-4bit",
			MLXRepo8bit: "mlx-community/Phi-4-mini-instruct-8bit",
			GGUFRepo:    "bartowski/microsoft_Phi-4-mini-instruct-GGUF",
			OllamaTag:   "phi4-mini",
		},
	},
	{
		ID: "google/gemma-3-4b-it", ModelType: "llm", Architecture: "hybrid_ssm",
		TotalParamsB: 4.3, ActiveParamsB: 4.3, SharedParamsB: 4.3,
		Layers: 34, FullLayers: 6, SWALayers: 28, SWAWindow: 1024, HiddenDim: 2560, IntermediateDim: 10240, QHeads: 8, KVHeads: 4, HeadDim: 256,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"structured_json"},
		LicenseSPDX: "Gemma", OriginRegion: "US",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/gemma-3-4b-it-4bit",
			MLXRepo8bit: "mlx-community/gemma-3-4b-it-8bit",
			GGUFRepo:    "bartowski/google_gemma-3-4b-it-GGUF",
			OllamaTag:   "gemma3:4b",
		},
	},
	{
		ID: "Qwen/Qwen2.5-Coder-7B-Instruct", ModelType: "llm", Architecture: "dense",
		TotalParamsB: 7.6, ActiveParamsB: 7.6, SharedParamsB: 7.6,
		Layers: 28, FullLayers: 28, HiddenDim: 3584, IntermediateDim: 18944, QHeads: 28, KVHeads: 4, HeadDim: 128,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"tool_calling", "structured_json"},
		LicenseSPDX: "Apache-2.0", OriginRegion: "CN",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/Qwen2.5-Coder-7B-Instruct-4bit",
			MLXRepo8bit: "mlx-community/Qwen2.5-Coder-7B-Instruct-8bit",
			GGUFRepo:    "Qwen/Qwen2.5-Coder-7B-Instruct-GGUF",
			OllamaTag:   "qwen2.5-coder:7b",
		},
	},
	{
		ID: "deepseek-ai/DeepSeek-R1-Distill-Qwen-7B", ModelType: "llm", Architecture: "dense",
		TotalParamsB: 7.6, ActiveParamsB: 7.6, SharedParamsB: 7.6,
		Layers: 28, FullLayers: 28, HiddenDim: 3584, IntermediateDim: 18944, QHeads: 28, KVHeads: 4, HeadDim: 128,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"reasoning"},
		LicenseSPDX: "MIT", OriginRegion: "CN",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/DeepSeek-R1-Distill-Qwen-7B-4bit",
			MLXRepo8bit: "mlx-community/DeepSeek-R1-Distill-Qwen-7B-8bit",
			GGUFRepo:    "bartowski/DeepSeek-R1-Distill-Qwen-7B-GGUF",
			OllamaTag:   "deepseek-r1:7b",
		},
	},
	{
		ID: "meta-llama/Llama-3.1-8B-Instruct", ModelType: "llm", Architecture: "dense",
		TotalParamsB: 8.0, ActiveParamsB: 8.0, SharedParamsB: 8.0,
		Layers: 32, FullLayers: 32, HiddenDim: 4096, IntermediateDim: 14336, QHeads: 32, KVHeads: 8, HeadDim: 128,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"tool_calling", "structured_json"},
		LicenseSPDX: "Llama-3.1-Community", OriginRegion: "US",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/Meta-Llama-3.1-8B-Instruct-4bit",
			MLXRepo8bit: "mlx-community/Meta-Llama-3.1-8B-Instruct-8bit",
			GGUFRepo:    "bartowski/Meta-Llama-3.1-8B-Instruct-GGUF",
			OllamaTag:   "llama3.1:8b",
		},
	},
	{
		ID: "deepseek-ai/DeepSeek-R1-Distill-Llama-8B", ModelType: "llm", Architecture: "dense",
		TotalParamsB: 8.0, ActiveParamsB: 8.0, SharedParamsB: 8.0,
		Layers: 32, FullLayers: 32, HiddenDim: 4096, IntermediateDim: 14336, QHeads: 32, KVHeads: 8, HeadDim: 128,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"reasoning"},
		LicenseSPDX: "MIT", OriginRegion: "CN",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/DeepSeek-R1-Distill-Llama-8B-4bit",
			MLXRepo8bit: "mlx-community/DeepSeek-R1-Distill-Llama-8B-8bit",
			GGUFRepo:    "bartowski/DeepSeek-R1-Distill-Llama-8B-GGUF",
			OllamaTag:   "deepseek-r1:8b",
		},
	},
	{
		ID: "Qwen/Qwen3-8B", ModelType: "llm", Architecture: "dense",
		TotalParamsB: 8.2, ActiveParamsB: 8.2, SharedParamsB: 8.2,
		Layers: 36, FullLayers: 36, HiddenDim: 4096, IntermediateDim: 12288, QHeads: 32, KVHeads: 8, HeadDim: 128,
		MaxPositionEmbeddings: 40960, Capabilities: []string{"tool_calling", "structured_json", "reasoning"},
		LicenseSPDX: "Apache-2.0", OriginRegion: "CN",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/Qwen3-8B-4bit",
			MLXRepo8bit: "mlx-community/Qwen3-8B-8bit",
			GGUFRepo:    "Qwen/Qwen3-8B-GGUF",
			OllamaTag:   "qwen3:8b",
		},
	},
	{
		ID: "google/gemma-3-12b-it", ModelType: "llm", Architecture: "hybrid_ssm",
		TotalParamsB: 12.2, ActiveParamsB: 12.2, SharedParamsB: 12.2,
		Layers: 48, FullLayers: 8, SWALayers: 40, SWAWindow: 1024, HiddenDim: 3840, IntermediateDim: 15360, QHeads: 16, KVHeads: 8, HeadDim: 256,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"structured_json"},
		LicenseSPDX: "Gemma", OriginRegion: "US",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/gemma-3-12b-it-4bit",
			MLXRepo8bit: "mlx-community/gemma-3-12b-it-8bit",
			GGUFRepo:    "bartowski/google_gemma-3-12b-it-GGUF",
			OllamaTag:   "gemma3:12b",
		},
	},
	{
		ID: "Qwen/Qwen2.5-14B-Instruct", ModelType: "llm", Architecture: "dense",
		TotalParamsB: 14.8, ActiveParamsB: 14.8, SharedParamsB: 14.8,
		Layers: 48, FullLayers: 48, HiddenDim: 5120, IntermediateDim: 13824, QHeads: 40, KVHeads: 8, HeadDim: 128,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"tool_calling", "structured_json"},
		LicenseSPDX: "Apache-2.0", OriginRegion: "CN",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/Qwen2.5-14B-Instruct-4bit",
			MLXRepo8bit: "mlx-community/Qwen2.5-14B-Instruct-8bit",
			GGUFRepo:    "Qwen/Qwen2.5-14B-Instruct-GGUF",
			OllamaTag:   "qwen2.5:14b",
		},
	},
	{
		ID: "Qwen/Qwen2.5-Coder-14B-Instruct", ModelType: "llm", Architecture: "dense",
		TotalParamsB: 14.8, ActiveParamsB: 14.8, SharedParamsB: 14.8,
		Layers: 48, FullLayers: 48, HiddenDim: 5120, IntermediateDim: 13824, QHeads: 40, KVHeads: 8, HeadDim: 128,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"tool_calling", "structured_json"},
		LicenseSPDX: "Apache-2.0", OriginRegion: "CN",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/Qwen2.5-Coder-14B-Instruct-4bit",
			MLXRepo8bit: "mlx-community/Qwen2.5-Coder-14B-Instruct-8bit",
			GGUFRepo:    "Qwen/Qwen2.5-Coder-14B-Instruct-GGUF",
			OllamaTag:   "qwen2.5-coder:14b",
		},
	},
	{
		ID: "Qwen/Qwen3-14B", ModelType: "llm", Architecture: "dense",
		TotalParamsB: 14.8, ActiveParamsB: 14.8, SharedParamsB: 14.8,
		Layers: 40, FullLayers: 40, HiddenDim: 5120, IntermediateDim: 17408, QHeads: 40, KVHeads: 8, HeadDim: 128,
		MaxPositionEmbeddings: 40960, Capabilities: []string{"tool_calling", "structured_json", "reasoning"},
		LicenseSPDX: "Apache-2.0", OriginRegion: "CN",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/Qwen3-14B-4bit",
			MLXRepo8bit: "mlx-community/Qwen3-14B-8bit",
			GGUFRepo:    "Qwen/Qwen3-14B-GGUF",
			OllamaTag:   "qwen3:14b",
		},
	},
	{
		ID: "deepseek-ai/DeepSeek-V2-Lite-Chat", ModelType: "llm", Architecture: "mla_moe",
		TotalParamsB: 15.7, ActiveParamsB: 2.4, SharedParamsB: 1.5, RoutedParamsB: 14.2,
		Layers: 27, FullLayers: 27, HiddenDim: 2048, IntermediateDim: 10944, QHeads: 16, KVHeads: 16, HeadDim: 128,
		MLALatentDim: 512, MLARopeDim: 64, NumExperts: 64, TopKExperts: 6, MoELayers: 26,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"tool_calling"},
		LicenseSPDX: "MIT", OriginRegion: "CN",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/DeepSeek-V2-Lite-Chat-4bit",
			GGUFRepo:    "bartowski/DeepSeek-V2-Lite-Chat-GGUF",
			OllamaTag:   "deepseek-v2:16b",
		},
	},
	{
		ID: "google/gemma-3-27b-it", ModelType: "llm", Architecture: "hybrid_ssm",
		TotalParamsB: 27.4, ActiveParamsB: 27.4, SharedParamsB: 27.4,
		Layers: 62, FullLayers: 10, SWALayers: 52, SWAWindow: 1024, HiddenDim: 5376, IntermediateDim: 21504, QHeads: 32, KVHeads: 16, HeadDim: 128,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"structured_json"},
		LicenseSPDX: "Gemma", OriginRegion: "US",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/gemma-3-27b-it-4bit",
			MLXRepo8bit: "mlx-community/gemma-3-27b-it-8bit",
			GGUFRepo:    "bartowski/google_gemma-3-27b-it-GGUF",
			OllamaTag:   "gemma3:27b",
		},
	},
	{
		ID: "Qwen/Qwen3-30B-A3B", ModelType: "llm", Architecture: "moe",
		TotalParamsB: 30.5, ActiveParamsB: 3.3, SharedParamsB: 1.8, RoutedParamsB: 28.7,
		Layers: 48, FullLayers: 48, HiddenDim: 2048, IntermediateDim: 6144, QHeads: 32, KVHeads: 4, HeadDim: 128,
		NumExperts: 128, TopKExperts: 8, MoELayers: 48,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"tool_calling", "structured_json"},
		LicenseSPDX: "Apache-2.0", OriginRegion: "CN",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/Qwen3-30B-A3B-4bit",
			MLXRepo8bit: "mlx-community/Qwen3-30B-A3B-8bit",
			GGUFRepo:    "Qwen/Qwen3-30B-A3B-GGUF",
			OllamaTag:   "qwen3:30b-a3b",
		},
	},
	{
		ID: "Qwen/Qwen2.5-32B-Instruct", ModelType: "llm", Architecture: "dense",
		TotalParamsB: 32.5, ActiveParamsB: 32.5, SharedParamsB: 32.5,
		Layers: 64, FullLayers: 64, HiddenDim: 5120, IntermediateDim: 27648, QHeads: 40, KVHeads: 8, HeadDim: 128,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"tool_calling", "structured_json"},
		LicenseSPDX: "Apache-2.0", OriginRegion: "CN",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/Qwen2.5-32B-Instruct-4bit",
			MLXRepo8bit: "mlx-community/Qwen2.5-32B-Instruct-8bit",
			GGUFRepo:    "Qwen/Qwen2.5-32B-Instruct-GGUF",
			OllamaTag:   "qwen2.5:32b",
		},
	},
	{
		ID: "Qwen/Qwen2.5-Coder-32B-Instruct", ModelType: "llm", Architecture: "dense",
		TotalParamsB: 32.5, ActiveParamsB: 32.5, SharedParamsB: 32.5,
		Layers: 64, FullLayers: 64, HiddenDim: 5120, IntermediateDim: 27648, QHeads: 40, KVHeads: 8, HeadDim: 128,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"tool_calling", "structured_json"},
		LicenseSPDX: "Apache-2.0", OriginRegion: "CN",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/Qwen2.5-Coder-32B-Instruct-4bit",
			MLXRepo8bit: "mlx-community/Qwen2.5-Coder-32B-Instruct-8bit",
			GGUFRepo:    "Qwen/Qwen2.5-Coder-32B-Instruct-GGUF",
			OllamaTag:   "qwen2.5-coder:32b",
		},
	},
	{
		ID: "mistralai/Mixtral-8x7B-Instruct-v0.1", ModelType: "llm", Architecture: "moe",
		TotalParamsB: 46.7, ActiveParamsB: 12.9, SharedParamsB: 4.5, RoutedParamsB: 42.2,
		Layers: 32, FullLayers: 32, HiddenDim: 4096, IntermediateDim: 14336, QHeads: 32, KVHeads: 8, HeadDim: 128,
		NumExperts: 8, TopKExperts: 2, MoELayers: 32,
		MaxPositionEmbeddings: 32768, Capabilities: []string{"structured_json"},
		LicenseSPDX: "Apache-2.0", OriginRegion: "EU",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/Mixtral-8x7B-Instruct-v0.1-4bit",
			GGUFRepo:    "TheBloke/Mixtral-8x7B-Instruct-v0.1-GGUF",
			OllamaTag:   "mixtral:8x7b",
		},
	},
	{
		ID: "meta-llama/Llama-3.3-70B-Instruct", ModelType: "llm", Architecture: "dense",
		TotalParamsB: 70.6, ActiveParamsB: 70.6, SharedParamsB: 70.6,
		Layers: 80, FullLayers: 80, HiddenDim: 8192, IntermediateDim: 28672, QHeads: 64, KVHeads: 8, HeadDim: 128,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"tool_calling", "structured_json"},
		LicenseSPDX: "Llama-3.3-Community", OriginRegion: "US",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/Llama-3.3-70B-Instruct-4bit",
			MLXRepo8bit: "mlx-community/Llama-3.3-70B-Instruct-8bit",
			GGUFRepo:    "bartowski/Llama-3.3-70B-Instruct-GGUF",
			OllamaTag:   "llama3.3:70b",
		},
	},
	{
		ID: "Qwen/Qwen2.5-72B-Instruct", ModelType: "llm", Architecture: "dense",
		TotalParamsB: 72.7, ActiveParamsB: 72.7, SharedParamsB: 72.7,
		Layers: 80, FullLayers: 80, HiddenDim: 8192, IntermediateDim: 29568, QHeads: 64, KVHeads: 8, HeadDim: 128,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"tool_calling", "structured_json"},
		LicenseSPDX: "Apache-2.0", OriginRegion: "CN",
		Artifacts: RuntimeArtifacts{
			MLXRepo4bit: "mlx-community/Qwen2.5-72B-Instruct-4bit",
			MLXRepo8bit: "mlx-community/Qwen2.5-72B-Instruct-8bit",
			GGUFRepo:    "Qwen/Qwen2.5-72B-Instruct-GGUF",
			OllamaTag:   "qwen2.5:72b",
		},
	},
	{
		ID: "deepseek-ai/DeepSeek-V3", ModelType: "llm", Architecture: "mla_moe",
		TotalParamsB: 671.0, ActiveParamsB: 37.0, SharedParamsB: 32.0, RoutedParamsB: 639.0,
		Layers: 61, FullLayers: 61, HiddenDim: 7168, IntermediateDim: 18432, QHeads: 128, KVHeads: 128, HeadDim: 128,
		MLALatentDim: 512, MLARopeDim: 64, NumExperts: 256, TopKExperts: 8, MoELayers: 58,
		MaxPositionEmbeddings: 131072, Capabilities: []string{"tool_calling", "structured_json"},
		LicenseSPDX: "MIT", OriginRegion: "CN",
	},
	{
		ID: "BAAI/bge-large-en-v1.5", ModelType: "embedding", Architecture: "dense",
		TotalParamsB: 0.335, ActiveParamsB: 0.335, SharedParamsB: 0.335,
		Layers: 24, FullLayers: 24, HiddenDim: 1024, IntermediateDim: 4096, QHeads: 16, KVHeads: 16, HeadDim: 64,
		MaxPositionEmbeddings: 512, Capabilities: []string{"embedding"},
		LicenseSPDX: "MIT", OriginRegion: "CN",
	},
	{
		ID: "BAAI/bge-reranker-v2-m3", ModelType: "reranker", Architecture: "dense",
		TotalParamsB: 0.568, ActiveParamsB: 0.568, SharedParamsB: 0.568,
		Layers: 24, FullLayers: 24, HiddenDim: 1024, IntermediateDim: 4096, QHeads: 16, KVHeads: 16, HeadDim: 64,
		MaxPositionEmbeddings: 8192, Capabilities: []string{"reranker"},
		LicenseSPDX: "MIT", OriginRegion: "CN",
	},
}
