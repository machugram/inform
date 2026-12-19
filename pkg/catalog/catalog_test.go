package catalog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestModelSpecCardFieldsAndFormat(t *testing.T) {
	c := Default()
	m, ok := c.GetModel("Qwen/Qwen2.5-Coder-7B-Instruct")
	if !ok {
		t.Fatal("expected builtin Qwen coder model")
	}
	fields := m.CardFields()
	if len(fields) < 8 {
		t.Fatalf("expected card fields, got %d", len(fields))
	}
	if fields[0].Label != "ID" || fields[0].Value != m.ID {
		t.Fatalf("unexpected first field: %+v", fields[0])
	}
	text := m.FormatCard()
	if !strings.Contains(text, "Model card (inform ModelSpec)") {
		t.Fatalf("missing header: %s", text)
	}
	if !strings.Contains(text, m.ID) {
		t.Fatalf("missing model id in card: %s", text)
	}
}

func TestResolveAccelerator(t *testing.T) {
	c := Default()
	h200, err := c.ResolveAccelerator(AcceleratorSelector{
		Vendor: "nvidia", Chip: "H200", FormFactor: "SXM", VRAMGB: 141,
	})
	if err != nil {
		t.Fatalf("resolve H200: %v", err)
	}
	if h200.HBMBandwidthGBps != 4800 || h200.ComputeTFLOPS.FP8 != 1979 {
		t.Fatalf("unexpected H200 spec: %+v", h200)
	}

	m3pro, err := c.ResolveAccelerator(AcceleratorSelector{
		Vendor: "apple", Chip: "M3-Pro", VRAMGB: 18,
	})
	if err != nil {
		t.Fatalf("resolve M3-Pro: %v", err)
	}
	if m3pro.MemoryArchitecture != "unified" || m3pro.HBMBandwidthGBps != 150 {
		t.Fatalf("unexpected M3-Pro spec: %+v", m3pro)
	}
}

func TestImportHFConfig(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "config.json")
	cfg := `{
		"num_hidden_layers": 32,
		"hidden_size": 4096,
		"intermediate_size": 14336,
		"num_attention_heads": 32,
		"num_key_value_heads": 8,
		"vocab_size": 128256,
		"max_position_embeddings": 131072
	}`
	if err := os.WriteFile(tmp, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := ImportHFConfig("custom/Llama-3.1-8B-Test", tmp)
	if err != nil {
		t.Fatal(err)
	}
	if m.Architecture != "dense" || m.TotalParamsB < 7.0 || m.TotalParamsB > 9.0 {
		t.Fatalf("unexpected imported params: %+v", m)
	}
	if len(m.Capabilities) == 0 {
		t.Fatalf("expected default capabilities on imported HF config, got %v", m.Capabilities)
	}
}

func TestImportHFMoESharedExpertsTiedEmbeddingsAndMerge(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "moe-config.json")
	cfg := `{
		"num_hidden_layers": 28,
		"hidden_size": 2048,
		"intermediate_size": 6144,
		"moe_intermediate_size": 1408,
		"num_attention_heads": 16,
		"num_key_value_heads": 4,
		"vocab_size": 151936,
		"max_position_embeddings": 65536,
		"num_local_experts": 60,
		"n_shared_experts": 4,
		"tie_word_embeddings": true
	}`
	if err := os.WriteFile(tmp, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := ImportHFConfig("custom/Qwen-MoE-Test", tmp)
	if err != nil {
		t.Fatal(err)
	}
	if m.Architecture != "moe" || m.TopKExperts != 2 {
		t.Fatalf("expected moe with defaulted TopKExperts=2, got arch=%s topk=%d", m.Architecture, m.TopKExperts)
	}
	if m.SharedParamsB < 1.0 {
		t.Fatalf("expected shared_experts to be counted in SharedParamsB, got %.3f", m.SharedParamsB)
	}
	c := Default()
	origSHA := c.SHA256
	c.MergeModels([]ModelSpec{*m})
	if c.SHA256 == origSHA {
		t.Fatalf("expected MergeModels to update catalog SHA256")
	}
	if _, ok := c.GetModel("custom/Qwen-MoE-Test"); !ok {
		t.Fatalf("expected merged model in catalog")
	}
}
