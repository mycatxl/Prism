package checks

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func builtinTestRule(t *testing.T, id string) *Rule {
	t.Helper()
	rules, errs := LoadFS(builtinFiles, builtinDir, "builtin")
	if len(errs) > 0 {
		t.Fatalf("load builtin checks: %v", errs)
	}
	for _, rule := range rules {
		if rule.ID == id {
			return rule
		}
	}
	t.Fatalf("builtin rule %q missing", id)
	return nil
}

func TestFollowedRedirectPreservesRegionAndUsesFinalBody(t *testing.T) {
	rule := builtinTestRule(t, "netflix")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			http.Redirect(w, r, "/jp-en/title/80100172", http.StatusMovedPermanently)
		case "/jp-en/title/80100172":
			_, _ = w.Write([]byte(`<html><title>Watch Dark | Netflix</title><div data-uia="title-info">Netflix</div></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	engine := NewEngine(Options{BuiltinFS: minimalEngineFS()})
	step := Step{ID: "original", Request: &Request{URL: server.URL + "/start", FollowRedirects: true, MaxBodyBytes: 8192}}
	result := engine.executeRequest(context.Background(), step, &testOutbound{})
	if result.Status != 200 || result.ErrKind != "" {
		t.Fatalf("final response=%+v", result)
	}
	if got := extractRegion(rule.Region, map[string]stepResult{"original": result}); got != "JP" {
		t.Fatalf("region=%q, want JP from followed redirect", got)
	}
}

func TestFollowedRedirectLoopIsBounded(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "/loop", http.StatusFound)
	}))
	defer server.Close()
	engine := NewEngine(Options{BuiltinFS: minimalEngineFS()})
	result := engine.executeRequest(context.Background(), Step{ID: "original", Request: &Request{URL: server.URL + "/loop", FollowRedirects: true}}, &testOutbound{})
	if result.ErrKind == "" && result.Unavailable == "" {
		t.Fatalf("redirect loop accepted: %+v", result)
	}
	if got := hits.Load(); got > 10 {
		t.Fatalf("redirect loop made %d requests, want <=10", got)
	}
}
