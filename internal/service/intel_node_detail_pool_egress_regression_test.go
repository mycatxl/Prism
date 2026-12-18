package service

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"prism/internal/intel/store"
)

func TestIntelNodeDetailUsesPoolEgressWhenPersistedObservationLags(t *testing.T) {
	fixture := buildIntelNodeFixture(t)
	before, err := fixture.cp.IntelNodeReport(context.Background(), fixture.clean.Hex())
	if err != nil {
		t.Fatalf("IntelNodeReport() before egress change: %v", err)
	}
	if !hasCurrentAvailableCheck(before.Checks, "chatgpt") {
		t.Fatalf("current available ChatGPT check missing before egress change: %+v", before.Checks)
	}
	entry, ok := fixture.cp.Pool.GetEntry(fixture.clean)
	if !ok {
		t.Fatal("node entry missing from Pool")
	}
	const liveEgress = "203.0.113.77"
	entry.SetEgressIP(netip.MustParseAddr(liveEgress))

	detail, err := fixture.cp.IntelNodeReport(context.Background(), fixture.clean.Hex())
	if err != nil {
		t.Fatalf("IntelNodeReport() error = %v", err)
	}
	if detail.Egress.IPv4 != liveEgress {
		t.Fatalf("detail Egress.IPv4 = %q, want current Pool exit %q", detail.Egress.IPv4, liveEgress)
	}
	if hasCurrentAvailableCheck(detail.Checks, "chatgpt") {
		t.Fatalf("old available check survived a current egress change: %+v", detail.Checks)
	}
	if detail.IPv4 != nil && detail.IPv4.IP != liveEgress {
		t.Fatalf("detail IPv4 assessment is for stale IP %q, want %q", detail.IPv4.IP, liveEgress)
	}
}

func hasCurrentAvailableCheck(checks []store.NodeCheck, checkID string) bool {
	for _, check := range checks {
		if check.CheckID == checkID && check.Outcome == "available" {
			return true
		}
	}
	return false
}

func TestIntelNodeDetailRejectsPersistedRowsWithMismatchedIdentity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*store.NodeCheck)
	}{
		{name: "rule version", mutate: func(row *store.NodeCheck) { row.CheckVersion++ }},
		{name: "egress address", mutate: func(row *store.NodeCheck) { row.EgressIP = "203.0.113.99" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := buildIntelNodeFixture(t)
			ctx := context.Background()
			before, err := fixture.cp.IntelNodeReport(ctx, fixture.clean.Hex())
			if err != nil {
				t.Fatalf("IntelNodeReport() before row change: %v", err)
			}
			if !hasCurrentAvailableCheck(before.Checks, "chatgpt") {
				t.Fatalf("available ChatGPT check missing before identity change: %+v", before.Checks)
			}
			row, ok, err := fixture.svc.Store().GetNodeCheck(ctx, fixture.clean.Hex(), "chatgpt")
			if err != nil || !ok {
				t.Fatalf("load persisted check: found=%v err=%v", ok, err)
			}
			tc.mutate(&row)
			if err := fixture.svc.Store().UpsertNodeCheck(ctx, row); err != nil {
				t.Fatalf("persist mismatched check: %v", err)
			}
			after, err := fixture.cp.IntelNodeReport(ctx, fixture.clean.Hex())
			if err != nil {
				t.Fatalf("IntelNodeReport() after row change: %v", err)
			}
			if hasCurrentAvailableCheck(after.Checks, "chatgpt") {
				t.Fatalf("stale row identity was projected as current: %+v", after.Checks)
			}
		})
	}
}

func TestIntelNodeDetailKeepsHistoricalAvailableOutOfCurrentViewWithoutPool(t *testing.T) {
	fixture := buildIntelNodeFixture(t)
	ctx := context.Background()
	before, err := fixture.cp.IntelNodeReport(ctx, fixture.clean.Hex())
	if err != nil {
		t.Fatalf("IntelNodeReport() with a live Pool entry: %v", err)
	}
	if !hasCurrentAvailableCheck(before.Checks, "chatgpt") {
		t.Fatalf("current available check missing before removing Pool entry: %+v", before.Checks)
	}
	fixture.cp.Pool = nil
	after, err := fixture.cp.IntelNodeReport(ctx, fixture.clean.Hex())
	if err != nil {
		t.Fatalf("IntelNodeReport() without a Pool entry: %v", err)
	}
	if after.Egress.IPv4 != "" || after.Egress.IPv6 != "" || len(after.Checks) != 0 {
		t.Fatalf("historical exit or unlock surfaced as current without a Pool entry: egress=%+v checks=%+v", after.Egress, after.Checks)
	}
}

func TestIntelNodeDetailHidesDiagnosticsAndPreservesStoreRow(t *testing.T) {
	fixture := buildIntelNodeFixture(t)
	ctx := context.Background()
	rule, ok := fixture.svc.CheckEngine().Rule("chatgpt")
	if !ok {
		t.Fatal("ChatGPT rule is missing")
	}
	entry, ok := fixture.cp.Pool.GetEntry(fixture.poor)
	if !ok {
		t.Fatal("poor fixture node missing from Pool")
	}
	const diagnostic = `{"reason":"challenge page"}`
	row := store.NodeCheck{
		NodeHash: fixture.poor.Hex(), CheckID: "chatgpt", CheckVersion: rule.Version,
		EgressIP: entry.GetEgressIP().String(), Outcome: "blocked", DetailJSON: diagnostic,
		ObservedAtNs: fixture.now.UnixNano(), ValidUntilNs: fixture.now.Add(time.Hour).UnixNano(),
	}
	if err := fixture.svc.RecordCheck(ctx, row); err != nil {
		t.Fatalf("record blocked diagnostic: %v", err)
	}
	detail, err := fixture.cp.IntelNodeReport(ctx, fixture.poor.Hex())
	if err != nil {
		t.Fatalf("IntelNodeReport(): %v", err)
	}
	if hasCurrentCheck(detail.Checks, "chatgpt") {
		t.Fatalf("blocked diagnostic appeared in the current checks projection: %+v", detail.Checks)
	}
	stored, found, err := fixture.svc.Store().GetNodeCheck(ctx, fixture.poor.Hex(), "chatgpt")
	if err != nil || !found || stored.Outcome != "blocked" || stored.DetailJSON != diagnostic {
		t.Fatalf("diagnostic row changed or disappeared from Store: row=%+v found=%v err=%v", stored, found, err)
	}
}

func hasCurrentCheck(checks []store.NodeCheck, checkID string) bool {
	for _, check := range checks {
		if check.CheckID == checkID {
			return true
		}
	}
	return false
}

func TestNodeListIntelDoesNotShowPersistedExitWhenPoolHasNone(t *testing.T) {
	fixture := buildIntelNodeFixture(t)
	entry, ok := fixture.cp.Pool.GetEntry(fixture.clean)
	if !ok {
		t.Fatal("node entry missing from Pool")
	}
	entry.SetEgressIP(netip.Addr{})

	rows := []NodeSummary{{
		NodeHash: fixture.clean.Hex(),
		Intel:    fixture.cp.nodeIntel(entry, fixture.now),
	}}
	fixture.cp.FillNodeIntelEgress(context.Background(), rows)
	if rows[0].Intel.EgressIPv4 != "" || rows[0].Intel.EgressIPv6 != "" || rows[0].Intel.Colo != "" {
		t.Fatalf("node Intel exposed persisted egress without a Pool exit: %+v", rows[0].Intel)
	}
}

func TestIntelNodeDetailDoesNotCallPersistedExitCurrentWithoutPoolEntry(t *testing.T) {
	fixture := buildIntelNodeFixture(t)
	const absentHash = "0123456789abcdef0123456789abcdef"
	const oldEgress = "203.0.113.88"
	now := time.Now().UTC()
	if err := fixture.svc.Store().UpsertNodeEgress(context.Background(), store.NodeEgress{
		NodeHash: absentHash,
		IPv4:     oldEgress,
	}); err != nil {
		t.Fatalf("persist old egress: %v", err)
	}
	rule, ok := fixture.svc.CheckEngine().Rule("chatgpt")
	if !ok {
		t.Fatal("chatgpt check rule is missing")
	}
	if err := fixture.svc.Store().UpsertNodeCheck(context.Background(), store.NodeCheck{
		NodeHash: absentHash, CheckID: "chatgpt", CheckVersion: rule.Version,
		EgressIP: oldEgress, Outcome: "available", ObservedAtNs: now.UnixNano(), ValidUntilNs: now.Add(time.Hour).UnixNano(),
	}); err != nil {
		t.Fatalf("persist old available check: %v", err)
	}

	detail, err := fixture.cp.IntelNodeReport(context.Background(), absentHash)
	if err != nil {
		t.Fatalf("IntelNodeReport() error = %v", err)
	}
	if detail.Egress.IPv4 != "" || len(detail.Checks) != 0 {
		t.Fatalf("non-live Intel detail exposed historical egress or checks: egress=%+v checks=%+v", detail.Egress, detail.Checks)
	}
}
