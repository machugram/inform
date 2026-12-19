package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNewRejectsNonLoopback(t *testing.T) {
	if _, err := New(Options{Addr: "0.0.0.0:7420"}); err == nil {
		t.Fatal("expected non-loopback bind to fail")
	}
}

func TestAPILocalAndCatalog(t *testing.T) {
	s, err := New(Options{Addr: "127.0.0.1:0", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	// catalog
	rr := httptest.NewRecorder()
	s.mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/catalog", nil))
	if rr.Code != 200 {
		t.Fatalf("catalog status %d", rr.Code)
	}
	var cat map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &cat); err != nil {
		t.Fatal(err)
	}
	models, _ := cat["models"].([]any)
	if len(models) < 1 {
		t.Fatal("expected catalog models")
	}

	rr = httptest.NewRecorder()
	s.mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/catalog?id=Qwen/Qwen2.5-Coder-7B-Instruct", nil))
	if rr.Code != 200 {
		t.Fatalf("catalog by id status %d body=%s", rr.Code, rr.Body.String())
	}
	var one map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &one); err != nil {
		t.Fatal(err)
	}
	if one["model"] == nil {
		t.Fatalf("expected model object: %v", one)
	}
	fields, _ := one["fields"].([]any)
	if len(fields) < 5 {
		t.Fatalf("expected card fields, got %v", one)
	}

	rr = httptest.NewRecorder()
	s.mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/catalog?id=missing/model", nil))
	if rr.Code != 404 {
		t.Fatalf("expected 404 for missing model, got %d", rr.Code)
	}

	// local size
	body := []byte(`{"models":["Qwen/Qwen2.5-Coder-7B-Instruct"],"ctx":8192}`)
	rr = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/local", bytes.NewReader(body))
	s.mux.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("local status %d body=%s", rr.Code, rr.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	recs, _ := out["recommendations"].([]any)
	if len(recs) < 1 {
		t.Fatalf("expected feasible recs, got %v", out)
	}
	rec0 := recs[0].(map[string]any)
	if rec0["command"] == nil || rec0["command"] == "" {
		t.Fatalf("missing command on recommendation: %v", rec0)
	}
}

func TestHealthEndpoint(t *testing.T) {
	s, err := New(Options{Addr: "127.0.0.1:7420", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	rr := httptest.NewRecorder()
	s.mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if rr.Code != 200 {
		t.Fatalf("health %d", rr.Code)
	}
}

func TestListenAndServeShutdown(t *testing.T) {
	s, err := New(Options{Addr: "127.0.0.1:0", Version: "test", Open: false})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.ListenAndServe(ctx) }()
	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not shut down")
	}
}
