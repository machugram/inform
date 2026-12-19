package fleet

import (
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// ProbeLocal inspects the local host (Apple Silicon Metal / macOS sysctl, NVIDIA nvidia-smi,
// or CPU/RAM fallback) and returns a zero-boilerplate local_workstation Fleet manifest.
func ProbeLocal() (*Fleet, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	pool := NodePool{
		ID:    "local-host",
		Nodes: 1,
		CPU: CPUConfig{
			Cores:           runtime.NumCPU(),
			RAMGB:           32,
			RAMBandwidthGBs: 50,
		},
		StorageGBps: 5,
	}

	name := "local-workstation"
	if runtime.GOOS == "darwin" {
		brand := runTrim("sysctl", "-n", "machdep.cpu.brand_string")
		memBytesStr := runTrim("sysctl", "-n", "hw.memsize")
		coresStr := runTrim("sysctl", "-n", "hw.ncpu")
		if c, err := strconv.Atoi(coresStr); err == nil && c > 0 {
			pool.CPU.Cores = c
		}
		if memBytes, err := strconv.ParseFloat(memBytesStr, 64); err == nil && memBytes > 0 {
			memGB := float64(int(memBytes/(1024*1024*1024) + 0.5))
			pool.CPU.RAMGB = memGB
			if strings.Contains(brand, "Apple") {
				chip := parseAppleChip(brand)
				name = strings.ToLower(strings.ReplaceAll(chip, " ", "-"))
				pool.GPU = &GPUConfig{
					Vendor:             "apple",
					Chip:               chip,
					FormFactor:         "Unified",
					MemoryArchitecture: "unified",
					VRAMGB:             memGB,
					Count:              1,
				}
				pool.StorageGBps = 7
			}
		}
	} else {
		// Linux / Windows: try nvidia-smi first
		if out := runTrim("nvidia-smi", "--query-gpu=name,memory.total", "--format=csv,noheader,nounits"); out != "" {
			lines := strings.Split(strings.TrimSpace(out), "\n")
			if len(lines) > 0 {
				parts := strings.Split(lines[0], ",")
				if len(parts) == 2 {
					gpuName := strings.TrimSpace(parts[0])
					memMB, _ := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
					chip := mapNvidiaChip(gpuName)
					vramGB := float64(int(memMB/1024.0 + 0.5))
					if vramGB <= 0 {
						vramGB = 24
					}
					pool.GPU = &GPUConfig{
						Vendor:             "nvidia",
						Chip:               chip,
						FormFactor:         "PCIe",
						MemoryArchitecture: "discrete",
						VRAMGB:             vramGB,
						Count:              len(lines),
					}
					if len(lines) > 1 {
						pool.IntraNode = &IntraNodeConfig{Type: "pcie_gen4", DomainSize: 1}
					}
				}
			}
		} else if out := runTrim("rocm-smi", "--showproductname", "--csv"); out != "" {
			upper := strings.ToUpper(out)
			chip := "unknown-amd"
			for _, k := range []string{"MI325X", "MI300X", "MI250X"} {
				if strings.Contains(upper, k) {
					chip = k
					break
				}
			}
			vramGB := 192.0
			if chip == "MI325X" {
				vramGB = 256.0
			}
			pool.GPU = &GPUConfig{
				Vendor:             "amd",
				Chip:               chip,
				FormFactor:         "OAM",
				MemoryArchitecture: "discrete",
				VRAMGB:             vramGB,
				Count:              1,
			}
		}
		if memKBStr := runTrim("awk", "/MemTotal/ {print $2}", "/proc/meminfo"); memKBStr != "" {
			if kb, err := strconv.ParseFloat(memKBStr, 64); err == nil && kb > 0 {
				pool.CPU.RAMGB = float64(int(kb/(1024*1024) + 0.5))
			}
		}
	}

	return &Fleet{
		Name:              name,
		SnapshotTimestamp: now,
		Environment:       "local_workstation",
		AirGapped:         true,
		Pools:             []NodePool{pool},
	}, nil
}

func runTrim(bin string, args ...string) string {
	out, err := exec.Command(bin, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func parseAppleChip(brand string) string {
	for _, gen := range []string{"M5", "M4", "M3", "M2", "M1"} {
		if strings.Contains(brand, gen) {
			for _, tier := range []string{"Ultra", "Max", "Pro"} {
				if strings.Contains(brand, tier) {
					return gen + "-" + tier
				}
			}
			return gen
		}
	}
	return "unknown-apple"
}

func mapNvidiaChip(name string) string {
	upper := strings.ToUpper(name)
	for _, k := range []string{"GB200", "B200", "H200", "H100", "L40S", "A100", "A10G", "5090", "5080", "4090", "4080", "3090"} {
		if strings.Contains(upper, k) {
			switch k {
			case "3090", "4080", "4090", "5080", "5090":
				return "RTX-" + k
			default:
				return k
			}
		}
	}
	return "unknown-nvidia"
}
