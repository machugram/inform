package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/machugram/inform/pkg/calibrate"
	"github.com/machugram/inform/pkg/catalog"
	"github.com/machugram/inform/pkg/economics"
	"github.com/machugram/inform/pkg/emit"
	"github.com/machugram/inform/pkg/fleet"
	"github.com/machugram/inform/pkg/localcache"
	"github.com/machugram/inform/pkg/lockfile"
	"github.com/machugram/inform/pkg/policy"
	"github.com/machugram/inform/pkg/project"
	"github.com/machugram/inform/pkg/solver"
	"github.com/machugram/inform/pkg/tui"
	"github.com/machugram/inform/pkg/ui"
	"github.com/machugram/inform/pkg/workload"
)

const version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}
	sub := os.Args[1]
	args := os.Args[2:]
	var err error
	switch sub {
	case "local":
		err = cmdLocal(args)
	case "run":
		err = cmdRun(args)
	case "models":
		err = cmdModels(args)
	case "init":
		err = cmdInit(args)
	case "diff":
		err = cmdDiff(args)
	case "doctor":
		err = cmdDoctor(args)
	case "probe":
		err = cmdProbe(args)
	case "plan":
		err = cmdPlan(args, false)
	case "verify":
		err = cmdPlan(args, true)
	case "catalog":
		err = cmdCatalog(args)
	case "calibrate":
		err = cmdCalibrate(args)
	case "ui", "serve", "dashboard":
		err = cmdUI(args)
	case "tui":
		err = cmdTUI(args)
	case "version", "--version", "-v":
		err = cmdVersion(args)
		if err != nil {
			break
		}
		return
	case "help", "-h", "--help":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", sub)
		printUsage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`inform — Terraform for inference capacity · Docker for runnable plans

Usage:
  inform ui        [--addr 127.0.0.1:7420] [--no-open]
  inform tui       [--ctx <tokens>] [--cache-dir <path>]
  inform local     [--model <id>] [--ctx <tokens>] [--engine <name>] [--quant <fmt>] [--cache-dir <path>] [--sort tok_s|mem|model] [--fleet <yaml>] [--workload <yaml>] [--calibration <json>] [--no-calibration] [--catalog-models <json>] [--limit N] [--json]
  inform run       [--model <id>] [--ctx <tokens>] [--engine <name>] [--cache-dir <path>] [--port <n>] [--calibration <json>] [--no-calibration] [--dry-run] [--yes]
  inform models    <list | rm <model-id>> [--cache-dir <path>] [--yes] [--json]
  inform init      [--dir .] [--force]
  inform diff      <old-plan.lock.json> <new-plan.lock.json>
  inform doctor    [--json]
  inform version   [--check]
  inform probe     [--redact] [--json]
  inform plan      [-f inform.yaml | --fleet <yaml> --workload <yaml> ...] [--calibration <json>] [--catalog-models <json>] [--out plan.lock.json] [--emit dir/] [--json]
  inform verify    --strict [-f inform.yaml | ...] [--calibration <json>] [--catalog-models <json>]
  inform catalog   <list | show [--json] <id> | import-hf --id <name> --config <config.json>>
  inform calibrate fit --bench <telemetry.json> [--out calib.json] [--save]

Local golden path:
  inform ui                                          # GUI on loopback (opens browser)
  inform local                                       # CLI table + run command
  inform local --model Qwen/Qwen2.5-32B-Instruct --ctx 32768
  inform doctor                                      # Check host probe, runtimes, and catalog`)
}

func cmdUI(args []string) error {
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:7420", "loopback host:port only")
	noOpen := fs.Bool("no-open", false, "do not open a browser")
	if err := fs.Parse(args); err != nil {
		return err
	}
	srv, err := ui.New(ui.Options{
		Addr:    ui.NormalizeAddr(*addr),
		Version: version,
		Open:    !*noOpen,
	})
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return srv.ListenAndServe(ctx)
}

func cmdTUI(args []string) error {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	ctxFlag := fs.Int("ctx", 16384, "initial target max_context_len")
	cacheDir := fs.String("cache-dir", "", "optional model storage directory (e.g. /Volumes/SSD/models)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cmd, err := tui.Run(tui.Options{Ctx: *ctxFlag, CacheDir: *cacheDir})
	if err != nil {
		return err
	}
	if cmd != "" {
		fmt.Println(cmd)
	}
	return nil
}

func cmdLocal(args []string) error {
	fs := flag.NewFlagSet("local", flag.ContinueOnError)
	modelFlag := fs.String("model", "", "comma-separated candidate model IDs")
	ctxFlag := fs.Int("ctx", 16384, "target max_context_len")
	fleetPath := fs.String("fleet", "", "optional local fleet.yaml")
	workloadPath := fs.String("workload", "", "optional local workload.yaml")
	calibPath := fs.String("calibration", "", "optional calibration profiles/samples JSON")
	noCalib := fs.Bool("no-calibration", false, "ignore saved default calibration profile")
	catModelsPath := fs.String("catalog-models", "", "optional model cards or HF config JSON")
	engineFilter := fs.String("engine", "", "filter feasible rows by engine (mlx, llamacpp, ollama, vllm, sglang)")
	quantFilter := fs.String("quant", "", "filter feasible rows by quantization")
	cacheDir := fs.String("cache-dir", "", "optional model storage directory (e.g. external drive path)")
	sortBy := fs.String("sort", "", "sort feasible rows by: tok_s | mem | model")
	limitFlag := fs.Int("limit", 0, "max feasible rows to print (0 = all)")
	jsonOut := fs.Bool("json", false, "emit JSON output")
	if err := fs.Parse(args); err != nil {
		return err
	}

	t0 := time.Now()
	var fl *fleet.Fleet
	var err error
	if *fleetPath != "" {
		b, err := os.ReadFile(*fleetPath)
		if err != nil {
			return err
		}
		fl, err = fleet.ParseYAML(b)
		if err != nil {
			return err
		}
	} else {
		fl, err = fleet.ProbeLocal()
		if err != nil {
			return err
		}
	}

	cat := catalog.Default()
	if *catModelsPath != "" {
		extra, err := catalog.LoadModelCards(*catModelsPath)
		if err != nil {
			return err
		}
		cat.MergeModels(extra)
	}
	var calib map[string]solver.CalibMultipliers
	var calibSource string
	if !*noCalib {
		if *calibPath != "" {
			calib, err = calibrate.LoadProfiles(*calibPath)
			if err != nil {
				return err
			}
			calibSource = *calibPath
		} else {
			calib, calibSource, err = calibrate.LoadDefaultProfiles()
			if err != nil {
				return err
			}
		}
	}

	var wl *workload.WorkloadSpec
	if *workloadPath != "" {
		b, err := os.ReadFile(*workloadPath)
		if err != nil {
			return err
		}
		wl, err = workload.ParseYAML(b)
		if err != nil {
			return err
		}
	} else {
		var models []string
		if *modelFlag != "" {
			models = strings.Split(*modelFlag, ",")
			for i := range models {
				models[i] = strings.TrimSpace(models[i])
			}
		} else {
			var llms []catalog.ModelSpec
			for _, m := range cat.ListModels() {
				if m.ModelType == "llm" {
					llms = append(llms, m)
				}
			}
			sort.Slice(llms, func(i, j int) bool {
				if llms[i].TotalParamsB != llms[j].TotalParamsB {
					return llms[i].TotalParamsB < llms[j].TotalParamsB
				}
				return llms[i].ID < llms[j].ID
			})
			for _, m := range llms {
				models = append(models, m.ID)
			}
		}
		wl = &workload.WorkloadSpec{
			Name: "local-session",
			Profiles: []workload.Profile{{
				ID:              "local-interactive",
				Class:           "interactive",
				SelectionPolicy: "per_model_compare",
				Traffic:         workload.TrafficConfig{Concurrency: 1},
				Tokens: workload.TokenConfig{
					InputP50: min(4096, (*ctxFlag*3)/4), InputP95: (*ctxFlag * 3) / 4,
					OutputP50: 512, OutputP95: 1024, MaxContextLen: *ctxFlag,
				},
				SLO:    workload.SLOConfig{ITLP95Ms: 80},
				Models: models,
			}},
		}
	}

	res, err := solver.Solve(solver.SolveRequest{Fleet: fl, Workload: wl, Catalog: cat, Calibration: calib, Now: time.Now().UTC()})
	if err != nil {
		return err
	}
	res.Recommendations = filterAndSortRecs(res.Recommendations, *engineFilter, *quantFilter, *sortBy)
	elapsed := time.Since(t0)

	if *jsonOut {
		b, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	if calibSource != "" && !*jsonOut {
		fmt.Fprintf(os.Stderr, "using calibration: %s\n", calibSource)
	}
	printLocalHuman(fl, cat, res, elapsed, *limitFlag, *ctxFlag, *cacheDir)
	return nil
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	modelFlag := fs.String("model", "", "model ID to run (defaults to top recommendation)")
	ctxFlag := fs.Int("ctx", 16384, "target max_context_len")
	engineFlag := fs.String("engine", "", "preferred runtime engine (mlx, llamacpp, ollama)")
	cacheDir := fs.String("cache-dir", "", "optional model storage directory (e.g. /Volumes/SSD/models)")
	port := fs.Int("port", 0, "optional server port override (e.g. 8081)")
	catModelsPath := fs.String("catalog-models", "", "optional model cards or HF config JSON")
	calibPath := fs.String("calibration", "", "optional calibration profiles/samples JSON")
	noCalib := fs.Bool("no-calibration", false, "ignore saved default calibration profile")
	dryRun := fs.Bool("dry-run", false, "print command and checks without executing")
	yes := fs.Bool("yes", false, "skip confirmation prompt")
	if err := fs.Parse(args); err != nil {
		return err
	}

	fl, err := fleet.ProbeLocal()
	if err != nil {
		return err
	}
	cat := catalog.Default()
	if *catModelsPath != "" {
		extra, err := catalog.LoadModelCards(*catModelsPath)
		if err != nil {
			return err
		}
		cat.MergeModels(extra)
	}
	var models []string
	if *modelFlag != "" {
		models = []string{strings.TrimSpace(*modelFlag)}
	} else {
		for _, m := range cat.ListModels() {
			if m.ModelType == "llm" {
				models = append(models, m.ID)
			}
		}
	}
	wl := &workload.WorkloadSpec{
		Name: "local-run",
		Profiles: []workload.Profile{{
			ID:              "local-interactive",
			Class:           "interactive",
			SelectionPolicy: "per_model_compare",
			Traffic:         workload.TrafficConfig{Concurrency: 1},
			Tokens: workload.TokenConfig{
				InputP50: min(4096, (*ctxFlag*3)/4), InputP95: (*ctxFlag * 3) / 4,
				OutputP50: 512, OutputP95: 1024, MaxContextLen: *ctxFlag,
			},
			SLO:    workload.SLOConfig{ITLP95Ms: 80},
			Models: models,
		}},
	}
	var calib map[string]solver.CalibMultipliers
	var calibSource string
	if !*noCalib {
		if *calibPath != "" {
			calib, err = calibrate.LoadProfiles(*calibPath)
			if err != nil {
				return err
			}
			calibSource = *calibPath
		} else {
			calib, calibSource, err = calibrate.LoadDefaultProfiles()
			if err != nil {
				return err
			}
		}
	}
	if calibSource != "" {
		fmt.Fprintf(os.Stderr, "using calibration: %s\n", calibSource)
	}
	res, err := solver.Solve(solver.SolveRequest{Fleet: fl, Workload: wl, Catalog: cat, Calibration: calib, Now: time.Now().UTC()})
	if err != nil {
		return err
	}
	recs := filterAndSortRecs(res.Recommendations, *engineFlag, "", "")
	if len(recs) == 0 {
		return fmt.Errorf("no feasible model found for ctx=%d (try lowering --ctx or running `inform local`)", *ctxFlag)
	}
	top := recs[0]
	cmdStr := emit.LocalCommandWithOptions(top, cat, *cacheDir)
	if *port > 0 {
		switch top.Placement.Engine {
		case "mlx":
			cmdStr = strings.Replace(cmdStr, "  #", fmt.Sprintf(" --port %d  #", *port), 1)
			if !strings.Contains(cmdStr, "--port ") {
				cmdStr += fmt.Sprintf(" --port %d", *port)
			}
		case "llamacpp":
			cmdStr = strings.Replace(cmdStr, "--port 8080", fmt.Sprintf("--port %d", *port), 1)
		}
	}
	usedGB := top.MemoryPerGPU.Weights + top.MemoryPerGPU.Activations + top.MemoryPerGPU.RuntimeOverhead

	fmt.Printf("inform run — %s (%s, %s)\n", top.SelectedModel.ID, top.Placement.Engine, top.SelectedModel.Quantization)
	fmt.Printf("  Est. memory : %.1f GB (weights %.1f + act %.1f + overhead %.1f)\n",
		usedGB, top.MemoryPerGPU.Weights, top.MemoryPerGPU.Activations, top.MemoryPerGPU.RuntimeOverhead)
	fmt.Printf("  Est. speed  : ~%.0f tok/s (%s ±%.0f%%)\n",
		top.PerformanceEstimate.ReplicaDecodeTokS, top.PerformanceEstimate.CalibrationStatus, top.PerformanceEstimate.ConfidenceBandPct)
	if *cacheDir != "" {
		fmt.Printf("  Storage dir : %s\n", *cacheDir)
	}
	fmt.Printf("  Note        : inform makes no network calls; the runtime below may download weights.\n\n")
	fmt.Printf("  %s\n\n", cmdStr)

	binName, installHint := runtimeBinaryAndHint(top.Placement.Engine)
	binPath, lookErr := exec.LookPath(binName)
	if lookErr != nil {
		fmt.Printf("Runtime %q is not installed (or not on PATH).\n", binName)
		fmt.Printf("Install it with:\n  %s\n", installHint)
		fmt.Println("Then re-run the command above.")
		return nil
	}
	if *dryRun {
		fmt.Printf("dry-run: found %s at %s (not executing).\n", binName, binPath)
		return nil
	}
	if !*yes {
		fmt.Print("Execute this command now? [y/N]: ")
		ans, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		ans = strings.ToLower(strings.TrimSpace(ans))
		if ans != "y" && ans != "yes" {
			fmt.Println("Aborted.")
			return nil
		}
	}
	// Strip trailing "# comment" before running via shell
	execCmdStr := cmdStr
	if idx := strings.Index(execCmdStr, "  #"); idx >= 0 {
		execCmdStr = strings.TrimSpace(execCmdStr[:idx])
	}
	c := exec.Command("sh", "-c", execCmdStr)
	c.Stdin = os.Stdin
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr

	watchPort := *port
	if watchPort <= 0 && (top.Placement.Engine == "mlx" || top.Placement.Engine == "llamacpp") {
		watchPort = 8080
	}
	ctx, cancelWatch := context.WithCancel(context.Background())
	defer cancelWatch()
	if top.Placement.Engine == "mlx" || top.Placement.Engine == "llamacpp" {
		fmt.Printf("Starting %s on http://127.0.0.1:%d (first download/load can take a minute)…\n", binName, watchPort)
		go watchServerReady(ctx, watchPort, top.SelectedModel.ID)
	}
	return c.Run()
}

func watchServerReady(ctx context.Context, port int, modelID string) {
	modelsURL := fmt.Sprintf("http://127.0.0.1:%d/v1/models", port)
	chatURL := fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", port)
	start := time.Now()

	// Phase 1: wait for the HTTP server to accept connections.
	probeClient := &http.Client{Timeout: 1 * time.Second}
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsURL, nil)
		if err != nil {
			return
		}
		resp, err := probeClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(1 * time.Second):
		}
	}

	// Phase 2: send a tiny 1-token warmup request so we only print Ready! after
	// weights are fully downloaded, reconstructed, and loaded into memory.
	warmCtx, cancelWarm := context.WithCancel(ctx)
	defer cancelWarm()
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-warmCtx.Done():
				return
			case <-ticker.C:
				fmt.Printf("\n… still downloading/loading weights (%ds elapsed)\n", int(time.Since(start).Seconds()))
			}
		}
	}()

	payload := []byte(`{"messages":[{"role":"user","content":"hi"}],"max_tokens":1}`)
	warmClient := &http.Client{Timeout: 30 * time.Minute}
	for {
		req, err := http.NewRequestWithContext(warmCtx, http.MethodPost, chatURL, bytes.NewReader(payload))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := warmClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				fmt.Printf("\n✓ Ready! Model loaded & responding at http://127.0.0.1:%d/v1 (took %.0fs)\n", port, time.Since(start).Seconds())
				fmt.Printf("  Model : %s\n", modelID)
				fmt.Printf("  Test  : curl http://127.0.0.1:%d/v1/models\n", port)
				fmt.Printf("  Stop  : press Ctrl+C\n\n")
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func runtimeBinaryAndHint(engine string) (string, string) {
	switch engine {
	case "mlx":
		return "mlx_lm.server", "uv tool install mlx-lm  (or: pipx install mlx-lm)"
	case "ollama":
		return "ollama", "brew install ollama  (or https://ollama.com/download)"
	case "llamacpp":
		return "llama-server", "brew install llama.cpp"
	default:
		return engine, "install the " + engine + " runtime"
	}
}

func cmdModels(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: inform models <list|rm <model-id>> [--cache-dir <path>] [--yes] [--json]")
	}
	sub := args[0]
	switch sub {
	case "list", "ls":
		fs := flag.NewFlagSet("models list", flag.ContinueOnError)
		cacheDir := fs.String("cache-dir", "", "optional model storage directory (e.g. /Volumes/SSD/models)")
		jsonOut := fs.Bool("json", false, "emit JSON output")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		entries, err := localcache.Scan(*cacheDir)
		if err != nil {
			return err
		}
		if *jsonOut {
			b, _ := json.MarshalIndent(entries, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		if len(entries) == 0 {
			fmt.Println("No downloaded models found in local caches.")
			return nil
		}
		var totalBytes int64
		fmt.Printf("%-46s %-8s %8s  %s\n", "MODEL", "RUNTIME", "SIZE", "PATH")
		for _, e := range entries {
			totalBytes += e.SizeBytes
			fmt.Printf("%-46s %-8s %6.2fGB  %s\n", truncateID(e.ModelID, 46), e.Runtime, e.SizeGB, e.Path)
		}
		fmt.Printf("\nTotal: %d model(s), %.2f GB\n", len(entries), float64(totalBytes)/(1024*1024*1024))
		return nil
	case "rm", "delete":
		fs := flag.NewFlagSet("models rm", flag.ContinueOnError)
		cacheDir := fs.String("cache-dir", "", "optional model storage directory (e.g. /Volumes/SSD/models)")
		yes := fs.Bool("yes", false, "skip confirmation prompt")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		rest := fs.Args()
		if len(rest) != 1 {
			return fmt.Errorf("usage: inform models rm [--cache-dir <path>] [--yes] <model-id>")
		}
		target := strings.TrimSpace(rest[0])
		entries, err := localcache.Scan(*cacheDir)
		if err != nil {
			return err
		}
		var match *localcache.Entry
		for i := range entries {
			if strings.EqualFold(entries[i].ModelID, target) || strings.Contains(strings.ToLower(entries[i].ModelID), strings.ToLower(target)) {
				match = &entries[i]
				break
			}
		}
		if match == nil {
			return fmt.Errorf("model %q not found in local caches (try `inform models list --cache-dir ...`)", target)
		}
		fmt.Printf("About to delete:\n  Model : %s\n  Size  : %.2f GB\n  Path  : %s\n", match.ModelID, match.SizeGB, match.Path)
		if !*yes {
			fmt.Print("Delete this cached model? [y/N]: ")
			ans, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			ans = strings.ToLower(strings.TrimSpace(ans))
			if ans != "y" && ans != "yes" {
				fmt.Println("Aborted.")
				return nil
			}
		}
		if err := localcache.Remove(*match); err != nil {
			return err
		}
		fmt.Printf("Deleted %s (freed ~%.2f GB).\n", match.ModelID, match.SizeGB)
		return nil
	default:
		return fmt.Errorf("unknown models subcommand %q (want list|rm)", sub)
	}
}

func filterAndSortRecs(recs []solver.Recommendation, engineFilter, quantFilter, sortBy string) []solver.Recommendation {
	eng := strings.ToLower(strings.TrimSpace(engineFilter))
	q := strings.ToLower(strings.TrimSpace(quantFilter))
	var out []solver.Recommendation
	for _, r := range recs {
		if eng != "" && !strings.EqualFold(r.Placement.Engine, eng) {
			continue
		}
		if q != "" && !strings.EqualFold(r.SelectedModel.Quantization, q) {
			continue
		}
		out = append(out, r)
	}
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case "tok_s", "speed", "decode":
		sort.SliceStable(out, func(i, j int) bool {
			return out[i].PerformanceEstimate.ReplicaDecodeTokS > out[j].PerformanceEstimate.ReplicaDecodeTokS
		})
	case "mem", "memory":
		sort.SliceStable(out, func(i, j int) bool {
			mi := out[i].MemoryPerGPU.Weights + out[i].MemoryPerGPU.Activations + out[i].MemoryPerGPU.RuntimeOverhead
			mj := out[j].MemoryPerGPU.Weights + out[j].MemoryPerGPU.Activations + out[j].MemoryPerGPU.RuntimeOverhead
			return mi < mj
		})
	case "model", "name":
		sort.SliceStable(out, func(i, j int) bool {
			return out[i].SelectedModel.ID < out[j].SelectedModel.ID
		})
	}
	return out
}

func printLocalHuman(fl *fleet.Fleet, cat *catalog.Catalog, res *solver.PlanResult, elapsed time.Duration, limit, ctx int, cacheDir string) {
	pool := fl.Pools[0]
	hw := fmt.Sprintf("%d CPU cores / %.0f GB RAM", pool.CPU.Cores, pool.CPU.RAMGB)
	if pool.GPU != nil {
		hw = fmt.Sprintf("%s %s (%.0f GB %s)", pool.GPU.Vendor, pool.GPU.Chip, pool.GPU.VRAMGB, pool.GPU.MemoryArchitecture)
	}

	fmt.Printf("inform local — %s · ctx=%d · %.2f ms\n", hw, ctx, float64(elapsed.Microseconds())/1000.0)
	fmt.Println("All tok/s and latency figures are estimates; calibration_status shown per row.")
	fmt.Println()

	recs := res.Recommendations
	if limit > 0 && len(recs) > limit {
		recs = recs[:limit]
	}

	if len(recs) == 0 {
		fmt.Println("No feasible models under safe memory / SLO constraints.")
	} else {
		fmt.Printf("%-34s %-8s %-10s %7s %8s %11s %-17s %s\n",
			"MODEL", "ENGINE", "QUANT", "MEM", "DECODE", "90% BAND", "CALIBRATION", "CLIFFS")
		for _, r := range recs {
			used := r.MemoryPerGPU.Weights + r.MemoryPerGPU.Activations + r.MemoryPerGPU.RuntimeOverhead
			cliffs := "-"
			if len(r.Warnings) > 0 {
				cliffs = strings.Join(r.Warnings, ",")
			}
			cal := fmt.Sprintf("%s±%.0f%%", r.PerformanceEstimate.CalibrationStatus, r.PerformanceEstimate.ConfidenceBandPct)
			band := "-"
			if r.Intervals90Pct != nil {
				band = fmt.Sprintf("%.0f–%.0f", r.Intervals90Pct.DecodeTokS[0], r.Intervals90Pct.DecodeTokS[1])
			}
			fmt.Printf("%-34s %-8s %-10s %5.1fGB %6.0ft/s %11s %-17s %s\n",
				truncateID(r.SelectedModel.ID, 34), r.Placement.Engine, r.SelectedModel.Quantization,
				used, r.PerformanceEstimate.ReplicaDecodeTokS, band, cal, cliffs)
		}

		fmt.Println()
		fmt.Println("Run (copy-paste):")
		top := recs[0]
		cmd := emit.LocalCommandWithOptions(top, cat, cacheDir)
		fmt.Printf("  # %s · %s · mem=%.1fGB (w=%.1f + act=%.1f + ovh=%.1f) · %s±%.0f%%\n",
			top.SelectedModel.ID, top.SelectedModel.Quantization,
			top.MemoryPerGPU.Weights+top.MemoryPerGPU.Activations+top.MemoryPerGPU.RuntimeOverhead,
			top.MemoryPerGPU.Weights, top.MemoryPerGPU.Activations, top.MemoryPerGPU.RuntimeOverhead,
			top.PerformanceEstimate.CalibrationStatus, top.PerformanceEstimate.ConfidenceBandPct)
		fmt.Printf("  %s\n", cmd)
		if len(top.Warnings) > 0 {
			fmt.Printf("  # cliffs: %s\n", strings.Join(top.Warnings, ", "))
		}
	}

	pruned := res.PolicyEvaluation.CandidateAudit.Pruned
	if len(pruned) > 0 {
		fmt.Println()
		fmt.Println("Pruned (physics / context cliffs):")
		shown := 0
		for _, p := range pruned {
			fmt.Printf("  ✗ %-38s %s", truncateID(p.ModelID, 38), p.Reason)
			if p.Detail != "" {
				fmt.Printf(" (%s)", p.Detail)
			}
			fmt.Println()
			if p.Remediation != "" {
				fmt.Printf("      → %s\n", p.Remediation)
			}
			shown++
			if shown >= 12 {
				fmt.Printf("  … %d more\n", len(pruned)-shown)
				break
			}
		}
	}
	blocked := res.PolicyEvaluation.CandidateAudit.Blocked
	if len(blocked) > 0 {
		fmt.Println()
		fmt.Println("Blocked by policy:")
		for i, b := range blocked {
			reason := ""
			if len(b.Reasons) > 0 {
				reason = b.Reasons[0].Message
			}
			fmt.Printf("  ✗ %-38s %s\n", truncateID(b.ModelID, 38), reason)
			if i >= 7 {
				fmt.Printf("  … %d more\n", len(blocked)-i-1)
				break
			}
		}
	}
}

func truncateID(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 3 {
		return s[:n]
	}
	return s[:n-1] + "…"
}

func cmdProbe(args []string) error {
	fs := flag.NewFlagSet("probe", flag.ContinueOnError)
	redact := fs.Bool("redact", false, "redact host/domain labels")
	if err := fs.Parse(args); err != nil {
		return err
	}
	fl, err := fleet.ProbeLocal()
	if err != nil {
		return err
	}
	if *redact {
		fl = fl.Redact()
	}
	b, _ := json.MarshalIndent(fl, "", "  ")
	fmt.Println(string(b))
	return nil
}

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	dir := fs.String("dir", ".", "directory to scaffold inform project files into")
	force := fs.Bool("force", false, "overwrite existing manifest files")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		return err
	}

	fl, err := fleet.ProbeLocal()
	if err != nil {
		return err
	}
	pool := fl.Pools[0]
	var gpuBlock string
	if pool.GPU != nil {
		gpuBlock = fmt.Sprintf("    gpu:\n      vendor: %s\n      chip: %s\n      form_factor: %s\n      memory_architecture: %s\n      vram_gb: %.0f\n      count: %d\n",
			pool.GPU.Vendor, pool.GPU.Chip, pool.GPU.FormFactor, pool.GPU.MemoryArchitecture, pool.GPU.VRAMGB, pool.GPU.Count)
	}
	fleetYAML := fmt.Sprintf(`name: %s
environment: local_workstation
air_gapped: true

pools:
  - id: %s
    nodes: 1
    cpu:
      cores: %d
      ram_gb: %.0f
      ram_bandwidth_gbs: %.0f
%s`, fl.Name, pool.ID, pool.CPU.Cores, pool.CPU.RAMGB, pool.CPU.RAMBandwidthGBs, gpuBlock)

	workloadYAML := `name: local-workloads

profiles:
  - id: interactive-dev
    class: interactive
    selection_policy: per_model_compare
    traffic:
      concurrency: 1
    tokens:
      input_p50: 4096
      input_p95: 12288
      output_p50: 512
      output_p95: 1024
      max_context_len: 16384
    slo:
      itl_p95_ms: 80
    models:
      - Qwen/Qwen2.5-Coder-7B-Instruct
      - Qwen/Qwen3-8B
      - meta-llama/Llama-3.1-8B-Instruct
`
	informYAML := fmt.Sprintf(`name: %s-project

fleet: ./fleet.yaml
workload: ./workload.yaml

catalog:
  id: %s
  allow_network_sync: false

output:
  lockfile: ./plan.lock.json
  emit_dir: ./out
`, fl.Name, catalog.Default().ID)

	files := map[string]string{
		"inform.yaml":   informYAML,
		"fleet.yaml":    fleetYAML,
		"workload.yaml": workloadYAML,
	}
	for name, content := range files {
		p := filepath.Join(*dir, name)
		if !*force {
			if _, err := os.Stat(p); err == nil {
				return fmt.Errorf("%s already exists (use --force to overwrite)", p)
			}
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return err
		}
		fmt.Printf("wrote %s\n", p)
	}
	fmt.Printf("\nNext:\n  inform plan -f %s --out %s\n", filepath.Join(*dir, "inform.yaml"), filepath.Join(*dir, "plan.lock.json"))
	return nil
}

func cmdDiff(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: inform diff <old-plan.lock.json> <new-plan.lock.json>")
	}
	oldB, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	newB, err := os.ReadFile(args[1])
	if err != nil {
		return err
	}
	var oldL, newL lockfile.PlanLock
	if err := json.Unmarshal(oldB, &oldL); err != nil {
		return fmt.Errorf("parse %s: %w", args[0], err)
	}
	if err := json.Unmarshal(newB, &newL); err != nil {
		return fmt.Errorf("parse %s: %w", args[1], err)
	}

	fmt.Printf("inform diff\n")
	fmt.Printf("  old: %s (digest=%s)\n", args[0], truncateID(oldL.DeterministicDigestSHA, 16))
	fmt.Printf("  new: %s (digest=%s)\n", args[1], truncateID(newL.DeterministicDigestSHA, 16))
	if oldL.DeterministicDigestSHA == newL.DeterministicDigestSHA {
		fmt.Println("\nNo changes (digests match identically).")
		return nil
	}
	fmt.Println()
	if oldL.PolicyEvaluation.SelectedPlanStatus != newL.PolicyEvaluation.SelectedPlanStatus ||
		oldL.PolicyEvaluation.SelectedWaiverCount != newL.PolicyEvaluation.SelectedWaiverCount {
		fmt.Printf("  policy: %s (waivers=%d) -> %s (waivers=%d)\n",
			oldL.PolicyEvaluation.SelectedPlanStatus, oldL.PolicyEvaluation.SelectedWaiverCount,
			newL.PolicyEvaluation.SelectedPlanStatus, newL.PolicyEvaluation.SelectedWaiverCount)
	}
	if oldL.FleetAllocationSummary.FitsInFleet != newL.FleetAllocationSummary.FitsInFleet {
		fmt.Printf("  fits_in_fleet: %v -> %v\n",
			oldL.FleetAllocationSummary.FitsInFleet, newL.FleetAllocationSummary.FitsInFleet)
	}

	oldMap := make(map[string]solver.Recommendation)
	for _, r := range oldL.Recommendations {
		oldMap[r.WorkloadID+"/"+r.SelectedModel.ID] = r
	}
	newMap := make(map[string]solver.Recommendation)
	for _, r := range newL.Recommendations {
		newMap[r.WorkloadID+"/"+r.SelectedModel.ID] = r
	}
	keys := make(map[string]bool)
	for k := range oldMap {
		keys[k] = true
	}
	for k := range newMap {
		keys[k] = true
	}
	var sortedKeys []string
	for k := range keys {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Strings(sortedKeys)

	for _, k := range sortedKeys {
		o, okO := oldMap[k]
		n, okN := newMap[k]
		switch {
		case !okO && okN:
			fmt.Printf("  + %s [%s/%s TP=%d, %.1f tok/s]\n", k, n.Placement.Engine, n.SelectedModel.Quantization, n.Placement.Parallelism.TP, n.PerformanceEstimate.ReplicaDecodeTokS)
		case okO && !okN:
			fmt.Printf("  - %s [%s/%s TP=%d]\n", k, o.Placement.Engine, o.SelectedModel.Quantization, o.Placement.Parallelism.TP)
		default:
			var changes []string
			if o.Placement.Engine != n.Placement.Engine || o.SelectedModel.Quantization != n.SelectedModel.Quantization {
				changes = append(changes, fmt.Sprintf("%s/%s -> %s/%s", o.Placement.Engine, o.SelectedModel.Quantization, n.Placement.Engine, n.SelectedModel.Quantization))
			}
			if o.Placement.TotalGPUsAllocated != n.Placement.TotalGPUsAllocated {
				changes = append(changes, fmt.Sprintf("gpus %d -> %d", o.Placement.TotalGPUsAllocated, n.Placement.TotalGPUsAllocated))
			}
			if o.Placement.Parallelism.TP != n.Placement.Parallelism.TP {
				changes = append(changes, fmt.Sprintf("TP %d -> %d", o.Placement.Parallelism.TP, n.Placement.Parallelism.TP))
			}
			if strings.Join(o.Warnings, ",") != strings.Join(n.Warnings, ",") {
				changes = append(changes, fmt.Sprintf("cliffs [%s] -> [%s]", strings.Join(o.Warnings, ","), strings.Join(n.Warnings, ",")))
			}
			if o.EconomicsUSD != nil && n.EconomicsUSD != nil && o.EconomicsUSD.MonthlyTotalFleetCost != n.EconomicsUSD.MonthlyTotalFleetCost {
				delta := n.EconomicsUSD.MonthlyTotalFleetCost - o.EconomicsUSD.MonthlyTotalFleetCost
				changes = append(changes, fmt.Sprintf("cost $%.2f -> $%.2f (%+.2f/mo)", o.EconomicsUSD.MonthlyTotalFleetCost, n.EconomicsUSD.MonthlyTotalFleetCost, delta))
			}
			if len(changes) > 0 {
				fmt.Printf("  ~ %s: %s\n", k, strings.Join(changes, " | "))
			}
		}
	}
	return nil
}

func cmdVersion(args []string) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	check := fs.Bool("check", false, "opt-in check against GitHub releases for a newer version (makes one outbound request)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	fmt.Printf("inform v%s (catalog: %s)\n", version, catalog.Default().ID)
	if !*check {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/machugram/inform/releases/latest", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "inform/"+version)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		fmt.Printf("update check skipped (offline or unreachable): %v\n", err)
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		fmt.Println("update check: no published GitHub releases yet.")
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		fmt.Printf("update check: unexpected HTTP %d from GitHub releases API.\n", resp.StatusCode)
		return nil
	}
	var rel struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return fmt.Errorf("parse release response: %w", err)
	}
	latest := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	if latest == "" {
		fmt.Println("update check: no release tag found.")
		return nil
	}
	if compareSemver(latest, version) > 0 {
		fmt.Printf("update available: v%s -> v%s\n", version, latest)
		if rel.HTMLURL != "" {
			fmt.Printf("  %s\n", rel.HTMLURL)
		}
	} else {
		fmt.Printf("✓ Up to date (v%s)\n", version)
	}
	return nil
}

func compareSemver(a, b string) int {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < 3; i++ {
		var na, nb int
		if i < len(pa) {
			_, _ = fmt.Sscanf(pa[i], "%d", &na)
		}
		if i < len(pb) {
			_, _ = fmt.Sscanf(pb[i], "%d", &nb)
		}
		if na != nb {
			if na > nb {
				return 1
			}
			return -1
		}
	}
	return 0
}

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "emit JSON report")
	if err := fs.Parse(args); err != nil {
		return err
	}
	fl, err := fleet.ProbeLocal()
	if err != nil {
		return err
	}
	cat := catalog.Default()
	pool := fl.Pools[0]
	hwKnown := true
	if pool.GPU != nil && strings.HasPrefix(pool.GPU.Chip, "unknown-") {
		hwKnown = false
	}

	runtimes := []struct {
		name string
		bin  string
	}{
		{"mlx", "mlx_lm.server"},
		{"llamacpp", "llama-server"},
		{"ollama", "ollama"},
		{"vllm", "vllm"},
	}
	rtStatus := make(map[string]string)
	for _, rt := range runtimes {
		if path, err := exec.LookPath(rt.bin); err == nil {
			rtStatus[rt.name] = path
		} else {
			rtStatus[rt.name] = ""
		}
	}

	if *jsonOut {
		report := map[string]any{
			"version":        version,
			"hardware_known": hwKnown,
			"fleet":          fl,
			"catalog_id":     cat.ID,
			"catalog_models": len(cat.ListModels()),
			"runtimes":       rtStatus,
			"egress":         "disabled (zero-egress core)",
		}
		b, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	fmt.Printf("inform doctor — v%s\n", version)
	if pool.GPU != nil {
		status := "ok"
		if !hwKnown {
			status = "warn (unrecognized chip; check catalog)"
		}
		fmt.Printf("  hardware : %s %s (%.0f GB %s) [%s]\n", pool.GPU.Vendor, pool.GPU.Chip, pool.GPU.VRAMGB, pool.GPU.MemoryArchitecture, status)
	} else {
		fmt.Printf("  hardware : %d CPU cores / %.0f GB RAM (CPU-only)\n", pool.CPU.Cores, pool.CPU.RAMGB)
	}
	fmt.Printf("  catalog  : %s (%d models, %d accelerators)\n", cat.ID, len(cat.ListModels()), len(cat.Accelerators))
	fmt.Printf("  egress   : none (air-gapped default)\n")
	fmt.Println("  runtimes :")
	for _, rt := range runtimes {
		if p := rtStatus[rt.name]; p != "" {
			fmt.Printf("    ✓ %-10s %s\n", rt.name, p)
		} else {
			fmt.Printf("    - %-10s not found (%s)\n", rt.name, rt.bin)
		}
	}
	return nil
}

func cmdPlan(args []string, verifyStrict bool) error {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	projFile := fs.String("f", "", "path to inform.yaml")
	fleetPath := fs.String("fleet", "", "path to fleet.yaml")
	workloadPath := fs.String("workload", "", "path to workload.yaml")
	policyPath := fs.String("policy", "", "path to policy.yaml")
	waiversPath := fs.String("waivers", "", "path to waivers.yaml")
	econPath := fs.String("economics", "", "path to economics.yaml")
	calibPath := fs.String("calibration", "", "optional calibration profiles/samples JSON")
	catModelsPath := fs.String("catalog-models", "", "optional model cards or HF config JSON")
	outPath := fs.String("out", "", "path to write plan.lock.json")
	emitDir := fs.String("emit", "", "directory to write emitted artifacts")
	strictFlag := fs.Bool("strict", verifyStrict, "fail if policy waivers or fleet deficits exist")
	jsonOut := fs.Bool("json", false, "print plan.lock.json to stdout")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *projFile != "" {
		p, err := project.Load(*projFile)
		if err != nil {
			return err
		}
		if *fleetPath == "" {
			*fleetPath = p.Fleet
		}
		if *workloadPath == "" {
			*workloadPath = p.Workload
		}
		if *policyPath == "" {
			*policyPath = p.Policy
		}
		if *waiversPath == "" {
			*waiversPath = p.Waivers
		}
		if *econPath == "" {
			*econPath = p.Economics
		}
		if *calibPath == "" {
			*calibPath = p.Calibration
		}
		if *catModelsPath == "" {
			*catModelsPath = p.Catalog.ModelsOverlay
		}
	}
	if *fleetPath == "" || *workloadPath == "" {
		return fmt.Errorf("must specify -f inform.yaml or both --fleet and --workload")
	}

	flBytes, err := os.ReadFile(*fleetPath)
	if err != nil {
		return err
	}
	fl, err := fleet.ParseYAML(flBytes)
	if err != nil {
		return err
	}
	wlBytes, err := os.ReadFile(*workloadPath)
	if err != nil {
		return err
	}
	wl, err := workload.ParseYAML(wlBytes)
	if err != nil {
		return err
	}

	cat := catalog.Default()
	if *catModelsPath != "" {
		extra, err := catalog.LoadModelCards(*catModelsPath)
		if err != nil {
			return err
		}
		cat.MergeModels(extra)
	}
	var calib map[string]solver.CalibMultipliers
	if *calibPath != "" {
		calib, err = calibrate.LoadProfiles(*calibPath)
		if err != nil {
			return err
		}
	}
	inputs := lockfile.InputsSummary{
		Fleet:    lockfile.InputRef{Name: fl.Name, SHA256: lockfile.HashBytes(flBytes)},
		Workload: lockfile.InputRef{Name: wl.Name, SHA256: lockfile.HashBytes(wlBytes)},
		Catalog:  lockfile.InputRef{ID: cat.ID, SHA256: cat.SHA256},
	}

	var pol *policy.GovernancePolicy
	if *policyPath != "" {
		pb, err := os.ReadFile(*policyPath)
		if err != nil {
			return err
		}
		pol, err = policy.ParseYAML(pb)
		if err != nil {
			return err
		}
		inputs.Policy = &lockfile.InputRef{Name: pol.Name, SHA256: lockfile.HashBytes(pb)}
	}
	var wv *policy.PolicyWaiverSet
	if *waiversPath != "" {
		wb, err := os.ReadFile(*waiversPath)
		if err != nil {
			return err
		}
		wv, err = policy.ParseWaiversYAML(wb)
		if err != nil {
			return err
		}
	}
	var ec *economics.EconomicsSpec
	if *econPath != "" {
		eb, err := os.ReadFile(*econPath)
		if err != nil {
			return err
		}
		ec, err = economics.ParseYAML(eb)
		if err != nil {
			return err
		}
		inputs.Economics = &lockfile.InputRef{Name: ec.Name, SHA256: lockfile.HashBytes(eb)}
	}

	t0 := time.Now()
	res, err := solver.Solve(solver.SolveRequest{
		Fleet: fl, Workload: wl, Policy: pol, Waivers: wv, Economics: ec, Catalog: cat, Calibration: calib, Now: time.Now().UTC(),
	})
	if err != nil {
		return err
	}
	lock, err := lockfile.Build(version, inputs, res, time.Now().UTC())
	if err != nil {
		return err
	}
	elapsed := time.Since(t0)

	lockBytes, err := lock.MarshalPretty()
	if err != nil {
		return err
	}
	if *outPath != "" {
		if err := os.WriteFile(*outPath, append(lockBytes, '\n'), 0o644); err != nil {
			return err
		}
	}
	if *emitDir != "" {
		if _, err := emit.WriteArtifactsWithFleet(*emitDir, lock, fl); err != nil {
			return err
		}
	}
	if *jsonOut {
		fmt.Println(string(lockBytes))
	} else {
		modeName := "plan"
		if verifyStrict {
			modeName = "verify"
		}
		calLabel := "uncalibrated (±18%)"
		if len(lock.Recommendations) > 0 {
			pe := lock.Recommendations[0].PerformanceEstimate
			calLabel = fmt.Sprintf("%s (±%.0f%%)", pe.CalibrationStatus, pe.ConfidenceBandPct)
		}
		fmt.Printf("inform %s — digest=%s fits_in_fleet=%v policy=%s calibration=%q (%.2f ms)\n",
			modeName, lock.DeterministicDigestSHA[:16], lock.FleetAllocationSummary.FitsInFleet,
			lock.PolicyEvaluation.SelectedPlanStatus, calLabel, float64(elapsed.Microseconds())/1000.0)
		for _, r := range lock.Recommendations {
			cost := ""
			if r.EconomicsUSD != nil {
				cost = fmt.Sprintf(" | $%.2f/mo ($%.2f/1M @30%%)", r.EconomicsUSD.MonthlyTotalFleetCost, r.EconomicsUSD.EffectiveCostPer1MTokensByU["0.30"])
			}
			warn := ""
			if len(r.Warnings) > 0 {
				warn = fmt.Sprintf(" warnings=[%s]", strings.Join(r.Warnings, ","))
			}
			fmt.Printf("  • %-20s -> %s [%s/%s TP=%d, %d active / %d HA GPUs, %.1fms TTFT, %.1fms ITL%s%s]\n",
				r.WorkloadID, r.SelectedModel.ID, r.Placement.Engine, r.SelectedModel.Quantization,
				r.Placement.Parallelism.TP, r.Placement.ReplicasActive, r.Placement.TotalGPUsAllocated,
				r.PerformanceEstimate.TTFTP95Ms, r.PerformanceEstimate.ITLP95Ms, cost, warn)
		}
		for _, ch := range lock.ChainRecommendations {
			fmt.Printf("  • chain %-14s -> critical_path=%.1fms (SLO %.1fms, fits=%v, stages=%d)\n",
				ch.ChainID, ch.CriticalPathMs, ch.EndToEndSLOMs, ch.FitsSLO, len(ch.Stages))
		}
	}

	if *strictFlag {
		if len(lock.Recommendations) == 0 && len(lock.ChainRecommendations) == 0 {
			return fmt.Errorf("strict verify failed: plan produced zero recommendations")
		}
		if !lock.FleetAllocationSummary.FitsInFleet {
			return fmt.Errorf("strict verify failed: %s", lock.FleetAllocationSummary.ErrorCode)
		}
		if lock.PolicyEvaluation.SelectedPlanStatus != "PASS" || lock.PolicyEvaluation.SelectedWaiverCount > 0 {
			return fmt.Errorf("strict verify failed: selected_plan_status=%s waivers=%d",
				lock.PolicyEvaluation.SelectedPlanStatus, lock.PolicyEvaluation.SelectedWaiverCount)
		}
		for _, ch := range lock.ChainRecommendations {
			if !ch.FitsSLO {
				return fmt.Errorf("strict verify failed: chain %s violates end_to_end_slo_ms (critical_path=%.1fms > slo=%.1fms)",
					ch.ChainID, ch.CriticalPathMs, ch.EndToEndSLOMs)
			}
		}
	}
	return nil
}

func cmdCatalog(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: inform catalog <list|show|import-hf>")
	}
	cat := catalog.Default()
	switch args[0] {
	case "list":
		for _, m := range cat.ListModels() {
			fmt.Printf("%-38s %-10s %6.1fB  ctx=%-7d %s\n", m.ID, m.Architecture, m.TotalParamsB, m.MaxPositionEmbeddings, m.LicenseSPDX)
		}
		return nil
	case "show":
		fs := flag.NewFlagSet("show", flag.ContinueOnError)
		jsonOut := fs.Bool("json", false, "emit raw ModelSpec JSON")
		overlay := fs.String("catalog-models", "", "optional ModelSpec overlay JSON (same as inform local)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		rest := fs.Args()
		if len(rest) != 1 {
			return fmt.Errorf("usage: inform catalog show [--json] [--catalog-models path] <model-id>")
		}
		if *overlay != "" {
			extra, err := catalog.LoadModelCards(*overlay)
			if err != nil {
				return err
			}
			cat.MergeModels(extra)
		}
		m, ok := cat.GetModel(rest[0])
		if !ok {
			return fmt.Errorf("model %q not in catalog (try inform catalog list or --catalog-models)", rest[0])
		}
		if *jsonOut {
			b, err := json.MarshalIndent(m, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(b))
			return nil
		}
		fmt.Print(m.FormatCard())
		return nil
	case "import-hf":
		fs := flag.NewFlagSet("import-hf", flag.ContinueOnError)
		id := fs.String("id", "", "model identifier")
		cfgPath := fs.String("config", "", "path to config.json")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *id == "" || *cfgPath == "" {
			return fmt.Errorf("--id and --config are required")
		}
		m, err := catalog.ImportHFConfig(*id, *cfgPath)
		if err != nil {
			return err
		}
		b, _ := json.MarshalIndent(m, "", "  ")
		fmt.Println(string(b))
		return nil
	default:
		return fmt.Errorf("unknown catalog subcommand %q (want list|show|import-hf)", args[0])
	}
}

func cmdCalibrate(args []string) error {
	if len(args) == 0 || args[0] != "fit" {
		return fmt.Errorf("usage: inform calibrate fit --bench <telemetry.json> [--out calib.json] [--save]")
	}
	fs := flag.NewFlagSet("fit", flag.ContinueOnError)
	benchPath := fs.String("bench", "", "path to calibration samples JSON")
	outPath := fs.String("out", "", "optional path to write fitted calibration profiles JSON")
	saveDefault := fs.Bool("save", false, "save fitted profiles to default local path (~/.config/inform/calib.json)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *benchPath == "" {
		return fmt.Errorf("--bench is required")
	}
	samples, err := calibrate.LoadSamples(*benchPath)
	if err != nil {
		return err
	}
	profiles, err := calibrate.FitByProfile(samples)
	if err != nil {
		return err
	}
	var b []byte
	if len(profiles) == 1 {
		if def, ok := profiles["default"]; ok && *outPath == "" && !*saveDefault {
			b, _ = json.MarshalIndent(def, "", "  ")
		}
	}
	if len(b) == 0 {
		b, _ = json.MarshalIndent(profiles, "", "  ")
	}
	if *outPath != "" {
		if err := os.WriteFile(*outPath, append(b, '\n'), 0o644); err != nil {
			return err
		}
	}
	if *saveDefault {
		target := calibrate.DefaultProfilePath()
		if target == "" {
			return fmt.Errorf("could not determine default calibration path")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, append(b, '\n'), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "saved calibration to %s\n", target)
	}
	fmt.Println(string(b))
	return nil
}
