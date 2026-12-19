// Package project loads inform.yaml root manifests and resolves relative file paths.
package project

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/machugram/inform/pkg/yaml"
)

type InformProject struct {
	Name        string      `json:"name"`
	Fleet       string      `json:"fleet"`
	Workload    string      `json:"workload"`
	Policy      string      `json:"policy,omitempty"`
	Waivers     string      `json:"waivers,omitempty"`
	Economics   string      `json:"economics,omitempty"`
	Calibration string      `json:"calibration,omitempty"`
	Catalog     CatalogRef  `json:"catalog,omitempty"`
	Output      OutputSpecs `json:"output,omitempty"`
}

type CatalogRef struct {
	ID               string `json:"id"`
	AllowNetworkSync bool   `json:"allow_network_sync"`
	ModelsOverlay    string `json:"models_overlay,omitempty"`
}

type OutputSpecs struct {
	Lockfile  string   `json:"lockfile,omitempty"`
	EmitDir   string   `json:"emit_dir,omitempty"`
	Exporters []string `json:"exporters,omitempty"`
}

// Load parses inform.yaml and resolves all relative manifest paths against its directory.
func Load(path string) (*InformProject, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read project %s: %w", path, err)
	}
	var p InformProject
	if err := yaml.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("parse project %s: %w", path, err)
	}
	dir := filepath.Dir(path)
	resolve := func(rel string) string {
		if rel == "" || filepath.IsAbs(rel) {
			return rel
		}
		return filepath.Join(dir, rel)
	}
	p.Fleet = resolve(p.Fleet)
	p.Workload = resolve(p.Workload)
	p.Policy = resolve(p.Policy)
	p.Waivers = resolve(p.Waivers)
	p.Economics = resolve(p.Economics)
	p.Calibration = resolve(p.Calibration)
	p.Catalog.ModelsOverlay = resolve(p.Catalog.ModelsOverlay)
	p.Output.Lockfile = resolve(p.Output.Lockfile)
	p.Output.EmitDir = resolve(p.Output.EmitDir)
	return &p, nil
}
