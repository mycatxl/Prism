package intel

import (
	"context"
	"fmt"
	"io/fs"
	"net/netip"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"prism/internal/intel/checks"
	"prism/internal/intel/jobs"
	"prism/internal/intel/store"
)

const freshnessNodeHash = "11111111111111111111111111111111"

func TestCheckProjectionRoundTripPreservesFreshnessAndDiagnosticsTDD(t *testing.T) {
	st := openIntelStore(t)
	egressIP := netip.AddrFrom4([4]byte{192, 0, 2, 1}).String()
	const version = 3
	for _, tc := range []struct{ id, outcome string }{{"available", "available"}, {"failure", "blocked"}} {
		if err := st.UpsertNodeCheck(context.Background(), store.NodeCheck{
			NodeHash: freshnessNodeHash, CheckID: tc.id, CheckVersion: version,
			EgressIP: egressIP, Outcome: tc.outcome, Region: "jp", DetailJSON: `{"probe":"kept"}`,
			ObservedAtNs: 100, ValidUntilNs: 200,
		}); err != nil {
			t.Fatal(err)
		}
	}
	svc, err := NewService(Options{Store: st, Scope: jobs.ScopeResolverFunc(func(context.Context, jobs.Scope) ([]string, error) { return nil, nil })})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Stop)
	if err := svc.ReloadSnapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ id, outcome string }{{"available", "available"}, {"failure", "blocked"}} {
		got, ok := svc.Snapshot().CheckOutcome(freshnessNodeHash, tc.id)
		if !ok || got.Outcome != OutcomeCode(tc.outcome) || got.CheckVersion != version || got.EgressIP != egressIP {
			t.Errorf("projected %s row = %+v, found=%v; freshness metadata lost", tc.outcome, got, ok)
		}
		row, ok, err := st.GetNodeCheck(context.Background(), freshnessNodeHash, tc.id)
		if err != nil || !ok || row.Outcome != tc.outcome || row.DetailJSON != `{"probe":"kept"}` || row.CheckVersion != version {
			t.Errorf("diagnostic row %s not preserved: row=%+v found=%v err=%v", tc.outcome, row, ok, err)
		}
	}
}

func TestCurrentNodeChecksFreshnessTDD(t *testing.T) {
	const version = 7
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	egress := netip.AddrFrom4([4]byte{192, 0, 2, 1})
	valid := OutcomeLite{Outcome: OutcomeAvailable, CheckVersion: version, EgressIP: egress.String(), ObservedAt: now.UnixNano(), ValidUntil: now.Add(time.Hour).UnixNano()}
	for _, tc := range []struct {
		name     string
		check    OutcomeLite
		versions map[string]int
		egress   netip.Addr
		want     bool
	}{
		{"current enabled version and egress", valid, map[string]int{"sample": version}, egress, true},
		{"expired at ttl boundary", func() OutcomeLite { c := valid; c.ValidUntil = now.UnixNano(); return c }(), map[string]int{"sample": version}, egress, false},
		{"old rule version", valid, map[string]int{"sample": version + 1}, egress, false},
		{"removed or disabled rule", valid, map[string]int{}, egress, false},
		{"changed egress", valid, map[string]int{"sample": version}, netip.AddrFrom4([4]byte{192, 0, 2, 2}), false},
		{"ipv4 mapped egress", func() OutcomeLite { c := valid; c.EgressIP = "::ffff:192.0.2.1"; return c }(), map[string]int{"sample": version}, egress, true},
		{"failed diagnostic is never a public unlock", func() OutcomeLite { c := valid; c.Outcome = OutcomeBlocked; return c }(), map[string]int{"sample": version}, egress, false},
		{"missing egress fails closed", func() OutcomeLite { c := valid; c.EgressIP = ""; return c }(), map[string]int{"sample": version}, egress, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := NewSnapshot()
			snapshot.SetCheck(freshnessNodeHash, "sample", tc.check)
			snapshot.SetCheckVersions(tc.versions)
			got := snapshot.CurrentNodeChecks(freshnessNodeHash, tc.egress, tc.versions, now)
			if _, found := got["sample"]; found != tc.want {
				t.Fatalf("CurrentNodeChecks() contains sample = %v, want %v (got %+v)", found, tc.want, got)
			}
		})
	}
}

func TestSetCheckDoesNotInferActiveRuleVersionTDD(t *testing.T) {
	snapshot := NewSnapshot()
	snapshot.SetCheck(freshnessNodeHash, "sample", OutcomeLite{Outcome: OutcomeAvailable, CheckVersion: 7})
	if got := snapshot.CurrentCheckVersions(); len(got) != 0 {
		t.Fatalf("stored results must not declare active rule versions: got %v", got)
	}
}

func TestCheckHotReloadChangesFreshnessTDD(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	fsys := freshnessRulesFS(1)
	engine := checks.NewEngine(checks.Options{BuiltinFS: fs.FS(fsys), Now: func() time.Time { return now }, HotReload: time.Second})
	oldRule, ok := engine.Rule("sample")
	if !ok {
		t.Fatal("sample rule not loaded")
	}
	const egress = "192.0.2.1"
	st := openIntelStore(t)
	if err := st.UpsertNodeCheck(context.Background(), store.NodeCheck{
		NodeHash: freshnessNodeHash, CheckID: "sample", CheckVersion: oldRule.Version,
		EgressIP: egress, Outcome: "available", ObservedAtNs: now.UnixNano(), ValidUntilNs: now.Add(time.Hour).UnixNano(),
	}); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(Options{
		Store: st, CheckEngine: engine,
		Scope: jobs.ScopeResolverFunc(func(context.Context, jobs.Scope) ([]string, error) { return nil, nil }),
		Handlers: StepHandlers{Checks: func(context.Context, string, string) jobs.StepResult {
			engine.Run(context.Background(), checks.RunRequest{RuleIDs: []string{"sample"}}) // normal hot reload; nil outbound, no network
			return jobs.StepResult{}
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Stop)
	if err := svc.ReloadSnapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	currentEgress := netip.MustParseAddr(egress)
	if got := svc.Snapshot().CurrentNodeChecks(freshnessNodeHash, currentEgress, svc.Snapshot().CurrentCheckVersions(), now); len(got) != 1 {
		t.Fatalf("current stored result missing before reload: %+v", got)
	}
	fsys["builtin/sample.yaml"] = &fstest.MapFile{Data: []byte(strings.ReplaceAll(string(fsys["builtin/sample.yaml"].Data), "version: 1", "version: 2"))}
	now = now.Add(2 * time.Second)
	svc.handlers.Checks(context.Background(), "", freshnessNodeHash) // wrapper synchronizes enabled versions after Engine.Run reloads
	newRule, ok := engine.Rule("sample")
	if !ok || newRule.Version == oldRule.Version {
		t.Fatalf("reloaded rule version=%v old=%d", newRule, oldRule.Version)
	}
	if got := svc.Snapshot().CurrentNodeChecks(freshnessNodeHash, currentEgress, svc.Snapshot().CurrentCheckVersions(), now); len(got) != 0 {
		t.Fatalf("old available survived rule reload: %+v", got)
	}
}

func freshnessRulesFS(version int) fstest.MapFS {
	body := fmt.Sprintf("id: sample\nversion: %d\nname: Sample\ncategory: other\nenabled: true\nsteps:\n  - id: home\n    request:\n      method: GET\n      url: https://example.test/\ndefault: unknown\n", version)
	return fstest.MapFS{"builtin/sample.yaml": &fstest.MapFile{Data: []byte(body)}}
}
