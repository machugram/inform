package project

import (
	"path/filepath"
	"testing"
)

func TestLoadSovereignProjectResolvesRelativePaths(t *testing.T) {
	projDir := filepath.Join("..", "..", "examples", "sovereign-regulated")
	p, err := Load(filepath.Join(projDir, "inform.yaml"))
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if p.Name != "sovereign-regulated-2026" {
		t.Fatalf("unexpected project name %q", p.Name)
	}
	if p.Fleet != filepath.Join(projDir, "fleet.yaml") {
		t.Fatalf("unexpected resolved fleet path: %s", p.Fleet)
	}
	if p.Workload != filepath.Join(projDir, "workload.yaml") {
		t.Fatalf("unexpected resolved workload path: %s", p.Workload)
	}
	if p.Policy != filepath.Join(projDir, "policy.yaml") {
		t.Fatalf("unexpected resolved policy path: %s", p.Policy)
	}
}
