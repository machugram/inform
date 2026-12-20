// Package ui serves the local inform web console on loopback only.
package ui

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/machugram/inform/pkg/calibrate"
	"github.com/machugram/inform/pkg/catalog"
	"github.com/machugram/inform/pkg/emit"
	"github.com/machugram/inform/pkg/fleet"
	"github.com/machugram/inform/pkg/localcache"
	"github.com/machugram/inform/pkg/solver"
	"github.com/machugram/inform/pkg/workload"
)

//go:embed static/*
var staticFS embed.FS

// Options configures the local UI server.
type Options struct {
	Addr    string // host:port, must be loopback
	Version string
	Open    bool
}

// Server is the localhost-only inform GUI.
type Server struct {
	opts Options
	mux  *http.ServeMux
	cat  *catalog.Catalog
}

// New builds a UI server. Addr defaults to 127.0.0.1:7420.
func New(opts Options) (*Server, error) {
	if opts.Addr == "" {
		opts.Addr = "127.0.0.1:7420"
	}
	host, _, err := net.SplitHostPort(opts.Addr)
	if err != nil {
		return nil, fmt.Errorf("ui addr: %w", err)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("ui must bind to loopback (got %q); refusing non-local listen", opts.Addr)
	}
	if opts.Version == "" {
		opts.Version = "dev"
	}
	s := &Server{opts: opts, mux: http.NewServeMux(), cat: catalog.Default()}
	s.routes()
	return s, nil
}

func (s *Server) routes() {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(sub))
	s.mux.Handle("/static/", http.StripPrefix("/static/", fileServer))
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		b, err := staticFS.ReadFile("static/index.html")
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(b)
	})
	s.mux.HandleFunc("/api/health", s.handleHealth)
	s.mux.HandleFunc("/api/probe", s.handleProbe)
	s.mux.HandleFunc("/api/catalog", s.handleCatalog)
	s.mux.HandleFunc("/api/local", s.handleLocal)
	s.mux.HandleFunc("/api/models", s.handleModels)
}

// ListenAndServe starts the server and optionally opens a browser.
func (s *Server) ListenAndServe(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.opts.Addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           s.mux,
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	url := "http://" + ln.Addr().String() + "/"
	fmt.Printf("inform ui — %s  (Ctrl+C to stop)\n", url)
	if s.opts.Open {
		go func() {
			time.Sleep(200 * time.Millisecond)
			_ = openBrowser(url)
		}()
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		return nil
	case err := <-errCh:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"ok":      true,
		"version": s.opts.Version,
		"bind":    s.opts.Addr,
	})
}

func (s *Server) handleProbe(w http.ResponseWriter, r *http.Request) {
	fl, err := fleet.ProbeLocal()
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, map[string]any{
		"fleet":   fl,
		"engines": s.supportedEngines(fl),
		"version": s.opts.Version,
		"bind":    s.opts.Addr,
	})
}

func (s *Server) supportedEngines(fl *fleet.Fleet) []string {
	var engines []string
	if fl == nil || len(fl.Pools) == 0 || fl.Pools[0].GPU == nil {
		return []string{"llamacpp", "ollama"}
	}
	pool := fl.Pools[0]
	accel, err := pool.ResolveAcceleratorSpecs(s.cat)
	if err != nil {
		return []string{"llamacpp", "ollama"}
	}
	isUnified := accel.MemoryArchitecture == "unified"
	for _, eng := range s.cat.Engines {
		if isUnified && eng.SupportsUnified {
			engines = append(engines, eng.Engine)
		} else if !isUnified && eng.SupportsDiscrete {
			engines = append(engines, eng.Engine)
		}
	}
	return engines
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	if id := strings.TrimSpace(r.URL.Query().Get("id")); id != "" {
		m, ok := s.cat.GetModel(id)
		if !ok {
			writeErr(w, 404, fmt.Errorf("model %q not in catalog", id))
			return
		}
		writeJSON(w, map[string]any{
			"catalog_id": s.cat.ID,
			"model":      m,
			"fields":     m.CardFields(),
		})
		return
	}
	models := s.cat.ListModels()
	sort.Slice(models, func(i, j int) bool {
		if models[i].TotalParamsB != models[j].TotalParamsB {
			return models[i].TotalParamsB < models[j].TotalParamsB
		}
		return models[i].ID < models[j].ID
	})
	writeJSON(w, map[string]any{"models": models, "catalog_id": s.cat.ID})
}

type localReq struct {
	Models        []string                           `json:"models"`
	Ctx           int                                `json:"ctx"`
	Limit         int                                `json:"limit"`
	Engine        string                             `json:"engine"`
	Quant         string                             `json:"quant"`
	Sort          string                             `json:"sort"`
	CacheDir      string                             `json:"cache_dir"`
	Calibration   map[string]solver.CalibMultipliers `json:"calibration"`
	NoCalibration bool                               `json:"no_calibration"`
}

func (s *Server) handleLocal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, fmt.Errorf("POST required"))
		return
	}
	var req localReq
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeErr(w, 400, err)
		return
	}
	if req.Ctx <= 0 {
		req.Ctx = 16384
	}

	fl, err := fleet.ProbeLocal()
	if err != nil {
		writeErr(w, 500, err)
		return
	}

	models := req.Models
	if len(models) == 0 {
		for _, m := range s.cat.ListModels() {
			if m.ModelType == "llm" {
				models = append(models, m.ID)
			}
		}
		sort.Slice(models, func(i, j int) bool { return models[i] < models[j] })
	}

	wl := &workload.WorkloadSpec{
		Name: "local-ui",
		Profiles: []workload.Profile{{
			ID:              "local-interactive",
			Class:           "interactive",
			SelectionPolicy: "per_model_compare",
			Traffic:         workload.TrafficConfig{Concurrency: 1},
			Tokens: workload.TokenConfig{
				InputP50: min(4096, (req.Ctx*3)/4), InputP95: (req.Ctx * 3) / 4,
				OutputP50: 512, OutputP95: 1024, MaxContextLen: req.Ctx,
			},
			SLO:    workload.SLOConfig{ITLP95Ms: 80},
			Models: models,
		}},
	}

	calib := req.Calibration
	calibSource := ""
	if len(calib) > 0 {
		calibSource = "uploaded"
	} else if !req.NoCalibration {
		if defProfs, defPath, err := calibrate.LoadDefaultProfiles(); err == nil && len(defProfs) > 0 {
			calib = defProfs
			calibSource = defPath
		}
	}

	t0 := time.Now()
	res, err := solver.Solve(solver.SolveRequest{
		Fleet: fl, Workload: wl, Catalog: s.cat, Calibration: calib, Now: time.Now().UTC(),
	})
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	elapsed := float64(time.Since(t0).Microseconds()) / 1000.0

	type enriched struct {
		solver.Recommendation
		Command string `json:"command"`
	}
	recs := res.Recommendations
	if eng := strings.ToLower(strings.TrimSpace(req.Engine)); eng != "" {
		filtered := recs[:0]
		for _, r := range recs {
			if strings.EqualFold(r.Placement.Engine, eng) {
				filtered = append(filtered, r)
			}
		}
		recs = filtered
	}
	if q := strings.ToLower(strings.TrimSpace(req.Quant)); q != "" {
		filtered := recs[:0]
		for _, r := range recs {
			if strings.EqualFold(r.SelectedModel.Quantization, q) {
				filtered = append(filtered, r)
			}
		}
		recs = filtered
	}
	switch strings.ToLower(strings.TrimSpace(req.Sort)) {
	case "tok_s", "speed":
		sort.SliceStable(recs, func(i, j int) bool {
			return recs[i].PerformanceEstimate.ReplicaDecodeTokS > recs[j].PerformanceEstimate.ReplicaDecodeTokS
		})
	case "mem", "memory":
		sort.SliceStable(recs, func(i, j int) bool {
			mi := recs[i].MemoryPerGPU.Weights + recs[i].MemoryPerGPU.Activations + recs[i].MemoryPerGPU.RuntimeOverhead
			mj := recs[j].MemoryPerGPU.Weights + recs[j].MemoryPerGPU.Activations + recs[j].MemoryPerGPU.RuntimeOverhead
			return mi < mj
		})
	}
	if req.Limit > 0 && len(recs) > req.Limit {
		recs = recs[:req.Limit]
	}
	out := make([]enriched, 0, len(recs))
	for _, rec := range recs {
		out = append(out, enriched{Recommendation: rec, Command: emit.LocalCommandWithOptions(rec, s.cat, req.CacheDir)})
	}

	writeJSON(w, map[string]any{
		"elapsed_ms":         elapsed,
		"fleet":              fl,
		"recommendations":    out,
		"policy_evaluation":  res.PolicyEvaluation,
		"ctx":                req.Ctx,
		"calibration_source": calibSource,
	})
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cacheDir := strings.TrimSpace(r.URL.Query().Get("cache_dir"))
		entries, err := localcache.Scan(cacheDir)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		var totalBytes int64
		for _, e := range entries {
			totalBytes += e.SizeBytes
		}
		writeJSON(w, map[string]any{
			"entries":  entries,
			"total_gb": float64(totalBytes) / (1024 * 1024 * 1024),
		})
	case http.MethodDelete:
		var req struct {
			Path     string `json:"path"`
			CacheDir string `json:"cache_dir"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, 400, err)
			return
		}
		entries, err := localcache.Scan(strings.TrimSpace(req.CacheDir))
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		for _, e := range entries {
			if e.Path == req.Path {
				if err := localcache.Remove(e); err != nil {
					writeErr(w, 500, err)
					return
				}
				writeJSON(w, map[string]any{"deleted": e.ModelID, "freed_gb": e.SizeGB})
				return
			}
		}
		writeErr(w, 404, fmt.Errorf("model path not found in scanned caches"))
	default:
		writeErr(w, 405, fmt.Errorf("GET or DELETE required"))
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

// NormalizeAddr ensures host:port form.
func NormalizeAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "127.0.0.1:7420"
	}
	if !strings.Contains(addr, ":") {
		return "127.0.0.1:" + addr
	}
	return addr
}
