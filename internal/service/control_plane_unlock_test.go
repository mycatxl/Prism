package service

import (
	"fmt"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"prism/internal/intel"
	"prism/internal/intel/checks"
)

func TestNodeUnlockProjectionOnlyFreshAvailable(t *testing.T) {
	engine := checks.NewEngine(checks.Options{Logf: func(string, ...any) {}})
	fixture := buildIntelNodeFixture(t, engine)
	snapshot := fixture.svc.Snapshot()
	entry, ok := fixture.cp.Pool.GetEntry(fixture.absent)
	if !ok {
		t.Fatal("fixture node entry missing")
	}
	checkVersion := 0
	for _, rule := range engine.Rules() {
		if rule.ID == "chatgpt" {
			checkVersion = rule.Version
			break
		}
	}
	if checkVersion == 0 {
		t.Fatal("chatgpt rule missing")
	}
	egressIP := entry.GetEgressIP().String()
	snapshot.SetCheck(fixture.absent.Hex(), "chatgpt", intel.OutcomeLite{
		Outcome: intel.OutcomeAvailable, CheckVersion: checkVersion, EgressIP: egressIP, ObservedAt: time.Now().UTC().UnixNano(), ValidUntil: time.Now().UTC().Add(time.Hour).UnixNano(),
	})
	snapshot.SetCheck(fixture.absent.Hex(), "youtube_premium", intel.OutcomeLite{
		Outcome: intel.OutcomeAvailable, CheckVersion: checkVersion, EgressIP: egressIP, ObservedAt: time.Now().UTC().Add(-time.Hour).UnixNano(), ValidUntil: time.Now().UTC().Add(-time.Second).UnixNano(),
	})
	now := time.Now().UTC()
	diagnostics := map[string]string{
		"claude": "blocked", "gemini": "region_limited", "google_captcha": "captcha",
		"netflix": "error", "tiktok": "unknown",
	}
	for id, outcome := range diagnostics {
		snapshot.SetCheck(fixture.absent.Hex(), id, intel.OutcomeLite{
			Outcome: intel.OutcomeCode(outcome), CheckVersion: checkVersion, EgressIP: egressIP, ObservedAt: now.UnixNano(), ValidUntil: now.Add(time.Hour).UnixNano(),
		})
	}

	view := listNodeHashesByHash(t, fixture.cp, NodeFilters{})[fixture.absent.Hex()].Intel
	if len(view.Checks) != 1 || view.Checks["chatgpt"] != "available" {
		t.Fatalf("public unlocks = %v, want only fresh available", view.Checks)
	}
	rows := listNodeHashesByHash(t, fixture.cp, NodeFilters{Checks: []NodeCheckFilter{{ID: "chatgpt", Outcome: "available"}}})
	if _, ok := rows[fixture.absent.Hex()]; !ok {
		t.Fatal("a fresh unlock must match without a purity assessment")
	}
	facets, err := fixture.cp.PlatformNodeFacets()
	if err != nil {
		t.Fatal(err)
	}
	if len(facets.Checks) != 1 || facets.Checks[0].ID != "chatgpt" || !slices.Equal(facets.Checks[0].Outcomes, []string{"available"}) {
		t.Fatalf("unlock facets = %+v, want chatgpt:available only", facets.Checks)
	}
	for id, outcome := range diagnostics {
		stored, ok := snapshot.CheckOutcome(fixture.absent.Hex(), id)
		if !ok || stored.Outcome != intel.OutcomeCode(outcome) {
			t.Fatalf("internal diagnostic %q changed: %+v", id, stored)
		}
	}
}

func TestNodeUnlockMatchRejectsDiagnosticOutcomes(t *testing.T) {
	for _, outcome := range intel.OutcomeValues() {
		got := nodeIntelChecksMatch(map[string]string{"chatgpt": outcome}, []NodeCheckFilter{{ID: "chatgpt", Outcome: outcome}})
		if got != (outcome == "available") {
			t.Errorf("outcome %q matches=%v, want %v", outcome, got, outcome == "available")
		}
	}
}

func TestNodeUnlockFilterSearchesChecksBeyondResponseLimit(t *testing.T) {
	rules := fstest.MapFS{}
	for index := 0; index <= maxNodeIntelChecks; index++ {
		id := fmt.Sprintf("check_%02d", index)
		rules["builtin/"+id+".yaml"] = &fstest.MapFile{Data: []byte(fmt.Sprintf(`id: %s
version: 1
name: Fixture %s
category: other
enabled: true
ttl: 2h
timeout: 5s
calibrated: fixture
steps:
  - id: home
    request:
      method: GET
      url: https://example.test/
outcomes:
  - when: {step: home, status_in: [200]}
    outcome: available
default: unknown
`, id, id))}
	}
	engine := checks.NewEngine(checks.Options{BuiltinFS: rules, Logf: func(string, ...any) {}})
	fixture := buildIntelNodeFixture(t, engine)
	entry, ok := fixture.cp.Pool.GetEntry(fixture.absent)
	if !ok {
		t.Fatal("fixture node entry missing")
	}
	versions := engine.CheckVersionsSnapshot()
	if len(versions) != maxNodeIntelChecks+1 {
		t.Fatalf("loaded %d rules, want %d", len(versions), maxNodeIntelChecks+1)
	}
	now := time.Now().UTC()
	for id, version := range versions {
		fixture.svc.Snapshot().SetCheck(fixture.absent.Hex(), id, intel.OutcomeLite{
			Outcome: intel.OutcomeAvailable, CheckVersion: version, EgressIP: entry.GetEgressIP().String(),
			ObservedAt: now.UnixNano(), ValidUntil: now.Add(time.Hour).UnixNano(),
		})
	}

	listed := listNodeHashesByHash(t, fixture.cp, NodeFilters{})[fixture.absent.Hex()]
	if len(listed.Intel.Checks) != maxNodeIntelChecks {
		t.Fatalf("public check map has %d items, want cap %d", len(listed.Intel.Checks), maxNodeIntelChecks)
	}
	if _, ok := listed.Intel.Checks["check_32"]; ok {
		t.Fatal("public check map unexpectedly includes the check beyond its response limit")
	}
	matched := listNodeHashesByHash(t, fixture.cp, NodeFilters{Checks: []NodeCheckFilter{{ID: "check_32", Outcome: "available"}}})
	if _, ok := matched[fixture.absent.Hex()]; !ok {
		t.Fatalf("filter for an available check beyond the response limit matched %v", matched)
	}
}
