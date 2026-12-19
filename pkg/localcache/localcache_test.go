package localcache

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanAndRemoveHFCache(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("HF_HOME", "")
	modelDir := filepath.Join(tmp, "hub", "models--mlx-community--Qwen2.5-3B-Instruct-4bit", "snapshots", "rev1")
	if err := os.MkdirAll(modelDir, 0o755); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 2048)
	if err := os.WriteFile(filepath.Join(modelDir, "weights.safetensors"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	entries, err := Scan(tmp)
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d (%+v)", len(entries), entries)
	}
	e := entries[0]
	if e.ModelID != "mlx-community/Qwen2.5-3B-Instruct-4bit" {
		t.Fatalf("unexpected model_id: %q", e.ModelID)
	}
	if e.SizeBytes != 2048 {
		t.Fatalf("expected 2048 bytes, got %d", e.SizeBytes)
	}

	if err := Remove(Entry{Path: tmp}); err == nil {
		t.Fatalf("expected Remove to refuse non models--* directory")
	}
	if err := Remove(e); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	after, err := Scan(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 0 {
		t.Fatalf("expected 0 entries after Remove, got %d", len(after))
	}
}
