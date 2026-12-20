package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type hfConfig struct {
	ModelType             string   `json:"model_type"`
	Architectures         []string `json:"architectures"`
	NumHiddenLayers       int      `json:"num_hidden_layers"`
	HiddenSize            int      `json:"hidden_size"`
	IntermediateSize      int      `json:"intermediate_size"`
	MoEIntermediateSize   int      `json:"moe_intermediate_size"`
	NumAttentionHeads     int      `json:"num_attention_heads"`
	NumKeyValueHeads      int      `json:"num_key_value_heads"`
	HeadDim               int      `json:"head_dim"`
	VocabSize             int      `json:"vocab_size"`
	MaxPositionEmbeddings int      `json:"max_position_embeddings"`
	KVLoRARank            int      `json:"kv_lora_rank"`
	QKRopeHeadDim         int      `json:"qk_rope_head_dim"`
	NumLocalExperts       int      `json:"num_local_experts"`
	NRoutedExperts        int      `json:"n_routed_experts"`
	NSharedExperts        int      `json:"n_shared_experts"`
	NumExpertsPerTok      int      `json:"num_experts_per_tok"`
	SlidingWindow         int      `json:"sliding_window"`
	SlidingWindowPattern  int      `json:"sliding_window_pattern"`
	UseSlidingWindow      *bool    `json:"use_sliding_window"`
	TieWordEmbeddings     *bool    `json:"tie_word_embeddings"`
}

// ImportHFConfig parses a local HuggingFace config.json into an offline ModelSpec.
func ImportHFConfig(id, path string) (*ModelSpec, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read hf config %s: %w", path, err)
	}
	return importHFBytes(id, path, b)
}

func importHFBytes(id, path string, b []byte) (*ModelSpec, error) {
	var cfg hfConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("parse hf config %s: %w", path, err)
	}
	if cfg.NumHiddenLayers <= 0 || cfg.HiddenSize <= 0 || cfg.NumAttentionHeads <= 0 {
		return nil, fmt.Errorf("incomplete hf config %s: missing layers/hidden_size/heads", path)
	}
	kvHeads := cfg.NumKeyValueHeads
	if kvHeads <= 0 {
		kvHeads = cfg.NumAttentionHeads
	}
	headDim := cfg.HeadDim
	if headDim <= 0 {
		headDim = cfg.HiddenSize / cfg.NumAttentionHeads
	}
	maxCtx := cfg.MaxPositionEmbeddings
	if maxCtx <= 0 {
		maxCtx = 32768
	}
	experts := cfg.NumLocalExperts
	if cfg.NRoutedExperts > experts {
		experts = cfg.NRoutedExperts
	}
	fullLayers := cfg.NumHiddenLayers
	swaLayers := 0
	slidingActive := cfg.SlidingWindow > 0 && (cfg.UseSlidingWindow == nil || *cfg.UseSlidingWindow) &&
		(cfg.SlidingWindowPattern > 1 || cfg.SlidingWindow < maxCtx)
	if slidingActive && cfg.SlidingWindowPattern > 1 {
		fullLayers = cfg.NumHiddenLayers / cfg.SlidingWindowPattern
		if fullLayers < 1 {
			fullLayers = 1
		}
		swaLayers = cfg.NumHiddenLayers - fullLayers
	}

	arch := "dense"
	if cfg.KVLoRARank > 0 && experts > 0 {
		arch = "mla_moe"
	} else if experts > 1 {
		arch = "moe"
	} else if slidingActive {
		arch = "hybrid_ssm"
	}

	embedMult := 2.0
	if cfg.TieWordEmbeddings != nil && *cfg.TieWordEmbeddings {
		embedMult = 1.0
	}
	attnParams := float64(cfg.NumHiddenLayers) * float64(cfg.HiddenSize) * float64(2*cfg.NumAttentionHeads*headDim+2*kvHeads*headDim)
	embedParams := float64(cfg.VocabSize) * float64(cfg.HiddenSize) * embedMult

	topK := 0
	var sharedB, routedB, activeB, totalB float64
	if experts > 1 {
		moeInter := cfg.MoEIntermediateSize
		if moeInter <= 0 {
			moeInter = cfg.IntermediateSize
		}
		topK = cfg.NumExpertsPerTok
		if topK <= 0 {
			topK = 2
		}
		perExpert := 3.0 * float64(cfg.HiddenSize) * float64(moeInter)
		sharedExpertB := float64(cfg.NumHiddenLayers) * float64(cfg.NSharedExperts) * perExpert / 1e9
		routedB = float64(cfg.NumHiddenLayers) * float64(experts) * perExpert / 1e9
		sharedB = (attnParams+embedParams)/1e9 + sharedExpertB
		totalB = sharedB + routedB
		activeB = sharedB + float64(cfg.NumHiddenLayers)*float64(topK)*perExpert/1e9
	} else {
		ffnParams := float64(cfg.NumHiddenLayers) * 3.0 * float64(cfg.HiddenSize) * float64(cfg.IntermediateSize)
		totalB = (attnParams + ffnParams + embedParams) / 1e9
		sharedB = totalB
		activeB = totalB
	}

	moeLayers := 0
	if experts > 1 {
		moeLayers = cfg.NumHiddenLayers
	}

	caps := []string{"chat"}
	if maxCtx >= 32768 {
		caps = append(caps, "long_context")
	}
	if totalB >= 7.0 {
		caps = append(caps, "tool_calling", "structured_json")
	}

	return &ModelSpec{
		ID:                    id,
		ModelType:             "llm",
		Architecture:          arch,
		TotalParamsB:          totalB,
		ActiveParamsB:         activeB,
		SharedParamsB:         sharedB,
		RoutedParamsB:         routedB,
		Layers:                cfg.NumHiddenLayers,
		FullLayers:            fullLayers,
		SWALayers:             swaLayers,
		SWAWindow:             cfg.SlidingWindow,
		HiddenDim:             cfg.HiddenSize,
		IntermediateDim:       cfg.IntermediateSize,
		QHeads:                cfg.NumAttentionHeads,
		KVHeads:               kvHeads,
		HeadDim:               headDim,
		MLALatentDim:          cfg.KVLoRARank,
		MLARopeDim:            cfg.QKRopeHeadDim,
		NumExperts:            experts,
		TopKExperts:           topK,
		MoELayers:             moeLayers,
		MaxPositionEmbeddings: maxCtx,
		Capabilities:          caps,
		LicenseSPDX:           "UNKNOWN",
		OriginRegion:          "UNKNOWN",
	}, nil
}

// LoadModelCards reads a ModelSpec JSON object, JSON array of ModelSpecs, or raw HF config.json.
func LoadModelCards(path string) ([]ModelSpec, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read catalog models %s: %w", path, err)
	}
	trimmed := strings.TrimSpace(string(b))
	if strings.HasPrefix(trimmed, "[") {
		var list []ModelSpec
		if err := json.Unmarshal(b, &list); err != nil {
			return nil, fmt.Errorf("parse model list %s: %w", path, err)
		}
		for i := range list {
			if list[i].ID == "" {
				return nil, fmt.Errorf("model list entry %d in %s missing id", i, path)
			}
			if list[i].ModelType == "" {
				list[i].ModelType = "llm"
			}
		}
		return list, nil
	}

	var spec ModelSpec
	if err := json.Unmarshal(b, &spec); err == nil && spec.ID != "" && spec.TotalParamsB > 0 {
		if spec.ModelType == "" {
			spec.ModelType = "llm"
		}
		return []ModelSpec{spec}, nil
	}

	// Fall back to raw HF config.json using filename stem as model ID.
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	imported, err := importHFBytes(stem, path, b)
	if err != nil {
		return nil, err
	}
	return []ModelSpec{*imported}, nil
}

// MergeModels inserts or updates models in the catalog and refreshes the deterministic SHA-256 digest.
func (c *Catalog) MergeModels(models []ModelSpec) {
	for _, m := range models {
		c.RegisterModel(m)
	}
	ids := make([]string, 0, len(c.Models))
	for id := range c.Models {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	h := sha256.New()
	_, _ = h.Write([]byte(c.ID))
	for _, id := range ids {
		m := c.Models[id]
		_, _ = fmt.Fprintf(h, "|%s:%s:%.4f:%s", m.ID, m.Architecture, m.TotalParamsB, m.WeightsSHA256)
	}
	c.SHA256 = hex.EncodeToString(h.Sum(nil))
}
