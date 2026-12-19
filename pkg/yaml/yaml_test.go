package yaml

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseAllRepoYAMLFiles(t *testing.T) {
	root := filepath.Join("..", "..")
	patterns := []string{
		filepath.Join(root, "examples", "local-workstation", "*.yaml"),
		filepath.Join(root, "examples", "sovereign-regulated", "*.yaml"),
		filepath.Join(root, "evals", "scenarios.yaml"),
	}
	var files []string
	for _, pat := range patterns {
		matches, err := filepath.Glob(pat)
		if err != nil {
			t.Fatalf("glob %s: %v", pat, err)
		}
		files = append(files, matches...)
	}
	if len(files) < 9 {
		t.Fatalf("expected >= 9 yaml files, found %d", len(files))
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		v, err := Parse(data)
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		m, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("%s: expected top-level map, got %T", f, v)
		}
		if m["name"] == nil && m["metadata"] == nil {
			t.Fatalf("%s: expected top-level name or metadata", f)
		}
	}
}

func TestUnmarshalNestedFlowMap(t *testing.T) {
	flat := []byte(`name: nested-flow
hardware_costs:
  - { chip: H200, vram_gb: 141, capex: { node_purchase_cost: 340000.0, node_tdp_kw: 10.2 } }
`)
	var dst struct {
		Name          string `json:"name"`
		HardwareCosts []struct {
			Chip  string `json:"chip"`
			CapEx struct {
				NodePurchaseCost float64 `json:"node_purchase_cost"`
			} `json:"capex"`
		} `json:"hardware_costs"`
	}
	if err := Unmarshal(flat, &dst); err != nil {
		t.Fatalf("nested flow map decode failed: %v", err)
	}
	if dst.Name != "nested-flow" || dst.HardwareCosts[0].CapEx.NodePurchaseCost != 340000.0 {
		t.Fatalf("unexpected decoded struct: %+v", dst)
	}
}

func BenchmarkParseWorkloadYAML(b *testing.B) {
	data, err := os.ReadFile(filepath.Join("..", "..", "examples", "sovereign-regulated", "workload.yaml"))
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Parse(data); err != nil {
			b.Fatal(err)
		}
	}
}
