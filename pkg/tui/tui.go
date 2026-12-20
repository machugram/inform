// Package tui provides a zero-dependency interactive terminal model browser
// for `inform tui`, using pure ANSI escape sequences and stty raw mode.
package tui

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/machugram/inform/pkg/calibrate"
	"github.com/machugram/inform/pkg/catalog"
	"github.com/machugram/inform/pkg/emit"
	"github.com/machugram/inform/pkg/fleet"
	"github.com/machugram/inform/pkg/solver"
	"github.com/machugram/inform/pkg/workload"
)

var (
	goals    = []string{"all", "coding", "reasoning", "fastest"}
	contexts = []int{8192, 16384, 32768, 65536}
)

// Options configures an interactive TUI session.
type Options struct {
	CacheDir string
	Ctx      int
}

// State holds the renderable snapshot of the TUI.
type State struct {
	HardwareLabel string
	Goal          string
	Ctx           int
	SelectedIdx   int
	ShowPruned    bool
	CacheDir      string
	Recs          []solver.Recommendation
	Pruned        []solver.PrunedEntry
	Catalog       *catalog.Catalog
}

// Run starts the interactive TUI loop and returns the chosen command (if Enter was pressed).
func Run(opts Options) (string, error) {
	fl, err := fleet.ProbeLocal()
	if err != nil {
		return "", err
	}
	cat := catalog.Default()
	calib, _, _ := calibrate.LoadDefaultProfiles()

	ctxIdx := 1 // 16384
	if opts.Ctx > 0 {
		for i, c := range contexts {
			if c == opts.Ctx {
				ctxIdx = i
				break
			}
		}
	}
	goalIdx := 0

	hw := hardwareLabel(fl)
	solveFor := func(ctxLen int) ([]solver.Recommendation, []solver.PrunedEntry, error) {
		var models []string
		for _, m := range cat.ListModels() {
			if m.ModelType == "llm" {
				models = append(models, m.ID)
			}
		}
		wl := &workload.WorkloadSpec{
			Name: "tui-session",
			Profiles: []workload.Profile{{
				ID:              "local-interactive",
				Class:           "interactive",
				SelectionPolicy: "per_model_compare",
				Traffic:         workload.TrafficConfig{Concurrency: 1},
				Tokens: workload.TokenConfig{
					InputP50: min(4096, (ctxLen*3)/4), InputP95: (ctxLen * 3) / 4,
					OutputP50: 512, OutputP95: 1024, MaxContextLen: ctxLen,
				},
				SLO:    workload.SLOConfig{ITLP95Ms: 80},
				Models: models,
			}},
		}
		res, err := solver.Solve(solver.SolveRequest{Fleet: fl, Workload: wl, Catalog: cat, Calibration: calib, Now: time.Now().UTC()})
		if err != nil {
			return nil, nil, err
		}
		return res.Recommendations, res.PolicyEvaluation.CandidateAudit.Pruned, nil
	}

	rawRecs, pruned, err := solveFor(contexts[ctxIdx])
	if err != nil {
		return "", err
	}

	restore, err := enableRawMode()
	if err != nil {
		return "", fmt.Errorf("tui requires an interactive terminal: %w", err)
	}
	defer restore()

	// Hide cursor & clear screen, restore on exit.
	fmt.Print("\x1b[?25l\x1b[2J")
	defer fmt.Print("\x1b[?25h\x1b[2J\x1b[H")

	st := State{
		HardwareLabel: hw,
		Goal:          goals[goalIdx],
		Ctx:           contexts[ctxIdx],
		CacheDir:      opts.CacheDir,
		Recs:          filterByGoal(rawRecs, goals[goalIdx]),
		Pruned:        pruned,
		Catalog:       cat,
	}

	buf := make([]byte, 3)
	for {
		if st.SelectedIdx >= len(st.Recs) {
			st.SelectedIdx = 0
		}
		if st.SelectedIdx < 0 {
			st.SelectedIdx = 0
		}
		fmt.Print("\x1b[H\x1b[J")
		fmt.Print(RenderFrame(st))

		n, err := os.Stdin.Read(buf)
		if err != nil || n == 0 {
			return "", nil
		}
		b := buf[0]
		switch {
		case b == 'q' || b == 'Q' || b == 3: // Ctrl+C
			return "", nil
		case b == 27: // Esc or arrow sequence
			if n == 3 && buf[1] == '[' {
				switch buf[2] {
				case 'A': // Up
					if st.SelectedIdx > 0 {
						st.SelectedIdx--
					}
				case 'B': // Down
					if st.SelectedIdx < len(st.Recs)-1 {
						st.SelectedIdx++
					}
				}
			} else {
				return "", nil
			}
		case b == 'k' || b == 'K':
			if st.SelectedIdx > 0 {
				st.SelectedIdx--
			}
		case b == 'j' || b == 'J':
			if st.SelectedIdx < len(st.Recs)-1 {
				st.SelectedIdx++
			}
		case b == 'g' || b == 'G':
			goalIdx = (goalIdx + 1) % len(goals)
			st.Goal = goals[goalIdx]
			st.Recs = filterByGoal(rawRecs, st.Goal)
			st.SelectedIdx = 0
		case b == 'c' || b == 'C':
			ctxIdx = (ctxIdx + 1) % len(contexts)
			st.Ctx = contexts[ctxIdx]
			rawRecs, pruned, err = solveFor(st.Ctx)
			if err == nil {
				st.Recs = filterByGoal(rawRecs, st.Goal)
				st.Pruned = pruned
				st.SelectedIdx = 0
			}
		case b == 'p' || b == 'P':
			st.ShowPruned = !st.ShowPruned
		case b == '\r' || b == '\n':
			if len(st.Recs) > 0 {
				return emit.LocalCommandWithOptions(st.Recs[st.SelectedIdx], cat, opts.CacheDir), nil
			}
			return "", nil
		}
	}
}

// RenderFrame renders the TUI screen as plain ANSI text (unit-testable).
func RenderFrame(st State) string {
	var b strings.Builder
	const (
		bold  = "\x1b[1m"
		dim   = "\x1b[2m"
		rev   = "\x1b[7m"
		reset = "\x1b[0m"
	)

	fmt.Fprintf(&b, "%sinform tui%s  %s%s · ctx=%dk · goal=%s%s\r\n",
		bold, reset, dim, st.HardwareLabel, st.Ctx/1024, st.Goal, reset)
	fmt.Fprintf(&b, "%s────────────────────────────────────────────────────────────────────────%s\r\n", dim, reset)

	if len(st.Recs) == 0 {
		fmt.Fprintf(&b, "No models fit with goal=%s at ctx=%dk. Press [c] to lower context or [g] to change goal.\r\n", st.Goal, st.Ctx/1024)
	} else {
		fmt.Fprintf(&b, "  %-36s %-8s %-9s %7s %8s\r\n", "MODEL", "ENGINE", "QUANT", "MEM", "DECODE")
		for i, r := range st.Recs {
			used := r.MemoryPerGPU.Weights + r.MemoryPerGPU.Activations + r.MemoryPerGPU.RuntimeOverhead
			line := fmt.Sprintf("  %-36s %-8s %-9s %5.1fGB %6.0ft/s",
				shortID(r.SelectedModel.ID, 36), r.Placement.Engine, r.SelectedModel.Quantization,
				used, r.PerformanceEstimate.ReplicaDecodeTokS)
			if i == st.SelectedIdx {
				fmt.Fprintf(&b, "%s>%s%s\r\n", rev, line[1:], reset)
			} else {
				fmt.Fprintf(&b, "%s\r\n", line)
			}
		}

		sel := st.Recs[st.SelectedIdx]
		cmd := emit.LocalCommandWithOptions(sel, st.Catalog, st.CacheDir)
		fmt.Fprintf(&b, "\r\n%sCommand:%s %s\r\n", bold, reset, cmd)
	}

	if st.ShowPruned && len(st.Pruned) > 0 {
		fmt.Fprintf(&b, "\r\n%sPruned (%d):%s\r\n", bold, len(st.Pruned), reset)
		limit := len(st.Pruned)
		if limit > 8 {
			limit = 8
		}
		for _, p := range st.Pruned[:limit] {
			rem := p.Remediation
			if rem == "" {
				rem = p.Reason
			}
			fmt.Fprintf(&b, "  %s✗ %-34s %s%s\r\n", dim, shortID(p.ModelID, 34), rem, reset)
		}
	}

	fmt.Fprintf(&b, "\r\n%s[↑/↓ or j/k] select  [g] goal  [c] ctx  [p] pruned (%d)  [Enter] print cmd  [q] quit%s\r\n",
		dim, len(st.Pruned), reset)
	return b.String()
}

func filterByGoal(recs []solver.Recommendation, goal string) []solver.Recommendation {
	out := make([]solver.Recommendation, len(recs))
	copy(out, recs)
	switch goal {
	case "coding":
		var f []solver.Recommendation
		for _, r := range out {
			if strings.Contains(strings.ToLower(r.SelectedModel.ID), "coder") {
				f = append(f, r)
			}
		}
		if len(f) > 0 {
			return f
		}
	case "reasoning":
		var f []solver.Recommendation
		for _, r := range out {
			id := strings.ToLower(r.SelectedModel.ID)
			if strings.Contains(id, "r1") || strings.Contains(id, "qwen3") {
				f = append(f, r)
			}
		}
		if len(f) > 0 {
			return f
		}
	case "fastest":
		sort.SliceStable(out, func(i, j int) bool {
			return out[i].PerformanceEstimate.ReplicaDecodeTokS > out[j].PerformanceEstimate.ReplicaDecodeTokS
		})
	}
	return out
}

func hardwareLabel(fl *fleet.Fleet) string {
	if fl == nil || len(fl.Pools) == 0 {
		return "unknown host"
	}
	pool := fl.Pools[0]
	if pool.GPU != nil {
		return fmt.Sprintf("%s %s (%.0f GB %s)", pool.GPU.Vendor, pool.GPU.Chip, pool.GPU.VRAMGB, pool.GPU.MemoryArchitecture)
	}
	return fmt.Sprintf("%d CPU / %.0f GB RAM", pool.CPU.Cores, pool.CPU.RAMGB)
}

func shortID(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

func enableRawMode() (func(), error) {
	flag := "-f"
	if runtime.GOOS == "linux" {
		flag = "-F"
	}
	cmd := exec.Command("stty", flag, "/dev/tty", "raw", "-echo")
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return func() {
		_ = exec.Command("stty", flag, "/dev/tty", "-raw", "echo").Run()
	}, nil
}
