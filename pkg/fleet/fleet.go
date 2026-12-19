// Package fleet models cluster and local hardware pools, validation invariants,
// local hardware probing, and deterministic redaction.
package fleet

import (
	"fmt"
	"sort"

	"github.com/machugram/inform/pkg/catalog"
	"github.com/machugram/inform/pkg/yaml"
)

type Fleet struct {
	Name              string            `json:"name"`
	SnapshotTimestamp string            `json:"snapshot_timestamp,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
	Environment       string            `json:"environment"` // local_workstation | on_prem_airgapped | sovereign_byoc | hybrid
	Jurisdiction      string            `json:"jurisdiction,omitempty"`
	AirGapped         bool              `json:"air_gapped"`
	Redacted          bool              `json:"redacted"`
	FailureDomains    FailureDomains    `json:"failure_domains,omitempty"`
	Pools             []NodePool        `json:"pools"`
}

type FailureDomains struct {
	TopologyKey string   `json:"topology_key,omitempty"`
	Domains     []string `json:"domains,omitempty"`
}

type NodePool struct {
	ID            string           `json:"id"`
	Provider      string           `json:"provider,omitempty"`
	Zone          string           `json:"zone,omitempty"`
	Nodes         int              `json:"nodes,omitempty"`
	NodesByDomain map[string]int   `json:"nodes_by_domain,omitempty"`
	GPU           *GPUConfig       `json:"gpu,omitempty"`
	CPU           CPUConfig        `json:"cpu"`
	IntraNode     *IntraNodeConfig `json:"intra_node,omitempty"`
	InterNode     *InterNodeConfig `json:"inter_node,omitempty"`
	StorageGBps   float64          `json:"storage_gbps,omitempty"`
	Resilience    PoolResilience   `json:"resilience,omitempty"`
}

type GPUConfig struct {
	Vendor             string                   `json:"vendor,omitempty"`
	Chip               string                   `json:"chip"`
	FormFactor         string                   `json:"form_factor,omitempty"`
	MemoryArchitecture string                   `json:"memory_architecture,omitempty"` // discrete | unified
	VRAMGB             float64                  `json:"vram_gb,omitempty"`
	Count              int                      `json:"count,omitempty"`
	MIG                *MIGConfig               `json:"mig,omitempty"`
	SpecOverrides      *catalog.AcceleratorSpec `json:"spec_overrides,omitempty"`
}

type MIGConfig struct {
	Mode     string   `json:"mode"` // disabled | fixed | auto
	Profiles []string `json:"profiles,omitempty"`
}

type CPUConfig struct {
	Cores           int     `json:"cores"`
	RAMGB           float64 `json:"ram_gb"`
	NUMANodes       int     `json:"numa_nodes,omitempty"`
	RAMBandwidthGBs float64 `json:"ram_bandwidth_gbps,omitempty"`
}

type IntraNodeConfig struct {
	Type               string  `json:"type"`
	DomainSize         int     `json:"domain_size"`
	UnidirectionalGBps float64 `json:"unidirectional_gbps,omitempty"`
	LatencyUs          float64 `json:"latency_us,omitempty"`
}

type InterNodeConfig struct {
	Type    string  `json:"type"`
	NICs    int     `json:"nics,omitempty"`
	NICGbps float64 `json:"nic_gbps,omitempty"`
	RDMA    bool    `json:"rdma"`
}

type PoolResilience struct {
	MaxConcurrentDrainDomains int `json:"max_concurrent_drain_domains,omitempty"`
}

// ParseYAML decodes a Fleet manifest, resolves catalog silicon specs, derives
// domain keys when omitted, and validates invariants.
func ParseYAML(data []byte) (*Fleet, error) {
	var f Fleet
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse fleet.yaml: %w", err)
	}
	f.applyDefaults(catalog.Default())
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

func (f *Fleet) applyDefaults(cat *catalog.Catalog) {
	if len(f.FailureDomains.Domains) == 0 {
		seen := make(map[string]bool)
		for _, p := range f.Pools {
			for d := range p.NodesByDomain {
				seen[d] = true
			}
		}
		if len(seen) > 0 {
			domains := make([]string, 0, len(seen))
			for d := range seen {
				domains = append(domains, d)
			}
			sort.Strings(domains)
			f.FailureDomains.Domains = domains
		}
	}

	for i := range f.Pools {
		p := &f.Pools[i]
		if p.GPU == nil {
			continue
		}
		if p.GPU.Count == 0 {
			p.GPU.Count = 1
		}
		spec, err := cat.ResolveAccelerator(catalog.AcceleratorSelector{
			Vendor:     p.GPU.Vendor,
			Chip:       p.GPU.Chip,
			FormFactor: p.GPU.FormFactor,
			VRAMGB:     p.GPU.VRAMGB,
		})
		if err == nil && spec != nil {
			if p.GPU.Vendor == "" {
				p.GPU.Vendor = spec.Vendor
			}
			if p.GPU.FormFactor == "" {
				p.GPU.FormFactor = spec.FormFactor
			}
			if p.GPU.MemoryArchitecture == "" {
				p.GPU.MemoryArchitecture = spec.MemoryArchitecture
			}
			if p.GPU.VRAMGB == 0 {
				p.GPU.VRAMGB = spec.VRAMGB
			}
		}
	}
}

// TotalNodes returns the derived node count for a pool.
func (p *NodePool) TotalNodes() int {
	if len(p.NodesByDomain) > 0 {
		sum := 0
		for _, n := range p.NodesByDomain {
			sum += n
		}
		return sum
	}
	return p.Nodes
}

// FailureDomainCount returns active domains for HA rounding.
func (p *NodePool) FailureDomainCount() int {
	if len(p.NodesByDomain) > 0 {
		return len(p.NodesByDomain)
	}
	return 1
}

// EffectiveInterNodeBandwidthGBps returns total node egress bandwidth in GB/s.
func (p *NodePool) EffectiveInterNodeBandwidthGBps() float64 {
	if p.InterNode == nil {
		return 0
	}
	nics := p.InterNode.NICs
	if nics <= 0 {
		nics = 1
	}
	// nic_gbps is in Gbps; convert to GB/s (decimal SI: / 8).
	return float64(nics) * p.InterNode.NICGbps / 8.0
}

// ResolveAcceleratorSpecs resolves catalog specs and applies any spec_overrides.
func (p *NodePool) ResolveAcceleratorSpecs(cat *catalog.Catalog) (*catalog.AcceleratorSpec, error) {
	if p.GPU == nil {
		return nil, nil
	}
	spec, err := cat.ResolveAccelerator(catalog.AcceleratorSelector{
		Vendor:     p.GPU.Vendor,
		Chip:       p.GPU.Chip,
		FormFactor: p.GPU.FormFactor,
		VRAMGB:     p.GPU.VRAMGB,
	})
	if err != nil {
		if p.GPU.SpecOverrides != nil {
			cp := *p.GPU.SpecOverrides
			return &cp, nil
		}
		return nil, err
	}
	if p.GPU.MemoryArchitecture != "" {
		spec.MemoryArchitecture = p.GPU.MemoryArchitecture
	}
	if ov := p.GPU.SpecOverrides; ov != nil {
		if ov.HBMBandwidthGBps > 0 {
			spec.HBMBandwidthGBps = ov.HBMBandwidthGBps
		}
		if ov.ComputeTFLOPS.BF16 > 0 {
			spec.ComputeTFLOPS.BF16 = ov.ComputeTFLOPS.BF16
		}
		if ov.ComputeTFLOPS.FP8 > 0 {
			spec.ComputeTFLOPS.FP8 = ov.ComputeTFLOPS.FP8
		}
		if ov.ComputeTFLOPS.FP4 > 0 {
			spec.ComputeTFLOPS.FP4 = ov.ComputeTFLOPS.FP4
		}
	}
	return spec, nil
}

// Validate checks flat fleet invariants.
func (f *Fleet) Validate() error {
	if len(f.Pools) == 0 {
		return fmt.Errorf("fleet must define at least one pool")
	}
	knownDomains := make(map[string]bool, len(f.FailureDomains.Domains))
	for _, d := range f.FailureDomains.Domains {
		knownDomains[d] = true
	}
	isLocal := f.Environment == "local_workstation"
	for i := range f.Pools {
		p := &f.Pools[i]
		if p.ID == "" {
			return fmt.Errorf("pools[%d].id is required", i)
		}
		if !isLocal && p.Zone == "" {
			return fmt.Errorf("pools[%s].zone is required when environment != local_workstation", p.ID)
		}
		if len(p.NodesByDomain) > 0 && p.Nodes > 0 {
			return fmt.Errorf("pools[%s] cannot specify both nodes_by_domain and nodes", p.ID)
		}
		if p.TotalNodes() <= 0 {
			return fmt.Errorf("pools[%s] total nodes must be >= 1", p.ID)
		}
		for d, cnt := range p.NodesByDomain {
			if len(knownDomains) > 0 && !knownDomains[d] {
				return fmt.Errorf("pools[%s] references unknown failure domain %q", p.ID, d)
			}
			if cnt < 0 {
				return fmt.Errorf("pools[%s] domain %q count must be >= 0", p.ID, d)
			}
		}
		if p.GPU != nil {
			if p.GPU.Vendor == "" || p.GPU.Chip == "" || p.GPU.VRAMGB <= 0 || p.GPU.Count < 1 {
				return fmt.Errorf("pools[%s].gpu requires vendor, chip, vram_gb > 0, and count >= 1", p.ID)
			}
			if p.GPU.Count > 1 {
				if p.IntraNode == nil || p.IntraNode.DomainSize < 1 {
					return fmt.Errorf("pools[%s] with gpu.count > 1 requires explicit intra_node.domain_size >= 1", p.ID)
				}
			}
		}
	}
	return nil
}

// Redact strips sensitive identifiers for off-site consultancy modeling.
func (f *Fleet) Redact() *Fleet {
	cp := *f
	cp.Redacted = true
	cp.Labels = map[string]string{"redacted": "true"}
	keys := make([]string, 0, len(f.FailureDomains.Domains))
	for i := range f.FailureDomains.Domains {
		keys = append(keys, fmt.Sprintf("zone-%d", i+1))
	}
	sort.Strings(keys)
	if len(keys) > 0 {
		domainMap := make(map[string]string, len(f.FailureDomains.Domains))
		for i, d := range f.FailureDomains.Domains {
			domainMap[d] = keys[i]
		}
		cp.FailureDomains.Domains = keys
		cp.FailureDomains.TopologyKey = "redacted"
		pools := make([]NodePool, len(f.Pools))
		for i, p := range f.Pools {
			pools[i] = p
			if len(p.NodesByDomain) > 0 {
				nb := make(map[string]int, len(p.NodesByDomain))
				for d, cnt := range p.NodesByDomain {
					if alias, ok := domainMap[d]; ok {
						nb[alias] = cnt
					} else {
						nb[d] = cnt
					}
				}
				pools[i].NodesByDomain = nb
			}
		}
		cp.Pools = pools
	}
	return &cp
}
