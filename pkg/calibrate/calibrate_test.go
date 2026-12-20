package calibrate

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestFitBoundedNNLSHeldOut(t *testing.T) {
	// True hardware profile: comp=1.12, mem=1.18, comm=1.30, ovh=0.90
	mk := func(tc, tm, tcomm, tovh float64) Sample {
		meas := 1.12*tc + 1.18*tm + 1.30*tcomm + 0.90*tovh
		return Sample{
			Chip: "H200", Engine: "sglang", Architecture: "dense",
			TCompMs: tc, TMemMs: tm, TCommMs: tcomm, TOvhMs: tovh,
			MeasuredMs: meas,
		}
	}
	train := []Sample{
		mk(2.0, 14.0, 1.5, 0.5),
		mk(4.0, 16.0, 2.0, 0.5),
		mk(8.0, 18.0, 3.0, 0.6),
		mk(12.0, 22.0, 4.5, 0.7),
		mk(3.0, 25.0, 1.8, 0.5),
		mk(6.0, 12.0, 3.5, 0.8),
	}
	fit, err := FitBoundedNNLS(train)
	if err != nil {
		t.Fatal(err)
	}
	if fit.Band >= 10.0 {
		t.Fatalf("expected p95 residual < 10%%, got %.2f%% (%+v)", fit.Band, fit)
	}

	heldOut := []Sample{
		mk(16.0, 28.0, 5.0, 0.8),
		mk(1.0, 32.0, 1.2, 0.5),
	}
	for _, s := range heldOut {
		pred := fit.Comp*s.TCompMs + fit.Mem*s.TMemMs + fit.Comm*s.TCommMs + fit.Ovh*s.TOvhMs
		errPct := 100.0 * math.Abs(pred-s.MeasuredMs) / s.MeasuredMs
		if errPct >= 10.0 {
			t.Fatalf("held-out error %.2f%% >= 10%%", errPct)
		}
	}
}

func TestFitBoundedNNLSRejectsZeroValidAndLoadsProfiles(t *testing.T) {
	if _, err := FitBoundedNNLS([]Sample{{MeasuredMs: 0}, {MeasuredMs: -1}}); err == nil {
		t.Fatal("expected error when no samples have measured_ms > 0")
	}
	samples := []Sample{
		{Chip: "H200", Engine: "sglang", Architecture: "dense", TCompMs: 2, TMemMs: 14, TCommMs: 1.5, TOvhMs: 0.5, MeasuredMs: 21.0},
		{Chip: "H200", Engine: "sglang", Architecture: "dense", TCompMs: 4, TMemMs: 16, TCommMs: 2.0, TOvhMs: 0.5, MeasuredMs: 26.0},
	}
	profs, err := FitByProfile(samples)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := profs["H200|sglang|dense"]; !ok {
		t.Fatalf("expected H200|sglang|dense key in %+v", profs)
	}
	tmp := filepath.Join(t.TempDir(), "calib.json")
	if err := os.WriteFile(tmp, []byte(`{"H200|sglang|dense":{"comp":1.1,"mem":1.2,"comm":1.1,"ovh":1.0,"band_pct":6.0}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadProfiles(tmp)
	if err != nil || loaded["H200|sglang|dense"].Band != 6.0 {
		t.Fatalf("LoadProfiles failed: loaded=%+v err=%v", loaded, err)
	}
}

func TestLoadDefaultProfilesRespectsXDGConfigHome(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)

	profs, path, err := LoadDefaultProfiles()
	if err != nil || profs != nil || path != "" {
		t.Fatalf("expected missing default profile to return nil, got profs=%+v path=%q err=%v", profs, path, err)
	}

	target := DefaultProfilePath()
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(`{"M3-Pro|mlx|dense":{"comp":1.2,"mem":0.94,"comm":1.0,"ovh":1.1,"band_pct":10.9}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	profs, path, err = LoadDefaultProfiles()
	if err != nil {
		t.Fatalf("LoadDefaultProfiles failed: %v", err)
	}
	if path != target {
		t.Fatalf("expected path %q, got %q", target, path)
	}
	if profs["M3-Pro|mlx|dense"].Band != 10.9 {
		t.Fatalf("unexpected profile: %+v", profs)
	}
}
