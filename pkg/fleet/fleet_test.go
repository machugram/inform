package fleet

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/machugram/inform/pkg/catalog"
)

func TestParseExampleFleetsAndResolveSpecs(t *testing.T) {
	cat := catalog.Default()

	localBytes, err := os.ReadFile(filepath.Join("..", "..", "examples", "local-workstation", "fleet.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	localFleet, err := ParseYAML(localBytes)
	if err != nil {
		t.Fatalf("ParseYAML local fleet failed: %v", err)
	}
	if localFleet.Pools[0].TotalNodes() != 1 || localFleet.Pools[0].FailureDomainCount() != 1 {
		t.Fatalf("unexpected local nodes/domains: total=%d domains=%d",
			localFleet.Pools[0].TotalNodes(), localFleet.Pools[0].FailureDomainCount())
	}
	localAccel, err := localFleet.Pools[0].ResolveAcceleratorSpecs(cat)
	if err != nil || localAccel.MemoryArchitecture != "unified" {
		t.Fatalf("expected unified accelerator spec, got spec=%+v err=%v", localAccel, err)
	}

	sovBytes, err := os.ReadFile(filepath.Join("..", "..", "examples", "sovereign-regulated", "fleet.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	sovFleet, err := ParseYAML(sovBytes)
	if err != nil {
		t.Fatalf("ParseYAML sovereign fleet failed: %v", err)
	}
	h200Pool := sovFleet.Pools[0]
	if h200Pool.TotalNodes() != 6 || h200Pool.FailureDomainCount() != 2 {
		t.Fatalf("expected 6 nodes / 2 domains on H200 pool, got total=%d domains=%d",
			h200Pool.TotalNodes(), h200Pool.FailureDomainCount())
	}
	if h200Pool.GPU.Vendor != "nvidia" || h200Pool.GPU.VRAMGB != 141 ||
		h200Pool.IntraNode == nil || h200Pool.IntraNode.Type != "nvlink_nvswitch_gen4" ||
		h200Pool.IntraNode.DomainSize != 8 {
		t.Fatalf("catalog defaults or explicit intra_node incorrect on H200 pool: %+v", h200Pool)
	}
	if len(sovFleet.FailureDomains.Domains) != 2 || sovFleet.FailureDomains.Domains[0] != "dc-eu-az1" {
		t.Fatalf("expected auto-derived failure domains, got %+v", sovFleet.FailureDomains.Domains)
	}
	if bw := h200Pool.EffectiveInterNodeBandwidthGBps(); bw != 400.0 {
		t.Fatalf("expected 8x400Gbps = 400 GB/s inter-node bandwidth, got %.2f", bw)
	}

	redacted := sovFleet.Redact()
	if !redacted.Redacted {
		t.Fatal("expected Redacted=true")
	}
	if redacted.FailureDomains.TopologyKey != "redacted" {
		t.Fatalf("expected redacted topology_key, got %q", redacted.FailureDomains.TopologyKey)
	}
	for _, d := range redacted.FailureDomains.Domains {
		if strings.Contains(d, "eu") {
			t.Fatalf("leaked region domain identifier %q after Redact()", d)
		}
	}
}

func TestFleetValidationRejectsNodesAndDomainOverlapAndMissingIntraNode(t *testing.T) {
	overlap := []byte(`name: invalid
environment: on_prem_airgapped
pools:
  - id: p1
    zone: restricted-tier
    nodes: 2
    nodes_by_domain: { az1: 2 }
    cpu: { cores: 32, ram_gb: 256 }
`)
	if _, err := ParseYAML(overlap); err == nil {
		t.Fatal("expected ParseYAML error when both nodes and nodes_by_domain are set")
	}

	missingIntra := []byte(`name: missing-intra
environment: on_prem_airgapped
pools:
  - id: p1
    zone: restricted-tier
    nodes: 2
    gpu: { chip: H200, form_factor: SXM, count: 8 }
    cpu: { cores: 128, ram_gb: 2048 }
`)
	if _, err := ParseYAML(missingIntra); err == nil {
		t.Fatal("expected ParseYAML error when gpu.count > 1 omits explicit intra_node")
	}
}

func TestProbeLocalReturnsValidWorkstationFleet(t *testing.T) {
	fl, err := ProbeLocal()
	if err != nil {
		t.Fatalf("ProbeLocal failed: %v", err)
	}
	if fl.Environment != "local_workstation" || len(fl.Pools) == 0 {
		t.Fatalf("unexpected ProbeLocal fleet: %+v", fl)
	}
	if fl.Pools[0].CPU.Cores < 1 || fl.Pools[0].CPU.RAMGB <= 0 {
		t.Fatalf("unexpected CPU info: %+v", fl.Pools[0].CPU)
	}
}
