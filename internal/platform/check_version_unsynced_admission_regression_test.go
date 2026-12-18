package platform

import (
	"fmt"
	"io/fs"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"prism/internal/intel"
	"prism/internal/intel/checks"
	"prism/internal/model"
)

func TestAdmissionRejectsCheckWhenEngineVersionOutrunsSnapshot(t *testing.T) {
	now := time.Now().UTC()
	rules := regressionRuleFS(1)
	engine := checks.NewEngine(checks.Options{
		BuiltinFS: fs.FS(rules),
		Now:       func() time.Time { return now },
		Logf:      func(string, ...any) {},
	})
	snapshot := intel.NewSnapshot()
	snapshot.SetCheckEngine(engine)

	entry := admitEntry(t)
	egress := entry.GetEgressIP()
	assessment := lite()
	assessment.ComputedAt = now.Add(-time.Minute).UnixNano()
	assessment.ValidUntil = now.Add(time.Hour).UnixNano()
	snapshot.SetAssessment(egress, assessment)
	snapshot.SetCheck(entry.Hash.Hex(), "service", intel.OutcomeLite{
		Outcome: intel.OutcomeAvailable, CheckVersion: 1, EgressIP: egress.String(),
		ObservedAt: now.Add(-time.Minute).UnixNano(), ValidUntil: now.Add(time.Hour).UnixNano(),
	})
	if got := snapshot.CurrentCheckVersions()["service"]; got != 1 {
		t.Fatalf("initial snapshot version = %d, want 1", got)
	}

	rules["builtin/service.yaml"] = &fstest.MapFile{Data: []byte(regressionRuleYAML(2))}
	if err := engine.Reload(); err != nil {
		t.Fatalf("reload engine rules: %v", err)
	}
	// Deliberately leave the projection untouched. Its previously available row
	// must stop satisfying admission as soon as the loaded rule changes.
	policy := model.QualityPolicy{RequiredChecks: map[string]string{"service": "available"}}
	if ok, reason := AdmitQuality(policy, entry, snapshot, now); ok || reason != ReasonQualityCheckPrefix+"service" {
		t.Fatalf("AdmitQuality() = (%v, %q), want rejection for stale rule version", ok, reason)
	}
}

func TestAdmissionRechecksVersionAfterReadingStoredOutcome(t *testing.T) {
	now := time.Now().UTC()
	entry := admitEntry(t)
	egress := entry.GetEgressIP()
	source := &mutableCheckVersionSource{}
	source.version.Store(1)
	snapshot := intel.NewSnapshot()
	snapshot.SetCheckEngine(source)
	assessment := lite()
	assessment.ComputedAt = now.Add(-time.Minute).UnixNano()
	assessment.ValidUntil = now.Add(time.Hour).UnixNano()
	snapshot.SetAssessment(egress, assessment)
	snapshot.SetCheck(entry.Hash.Hex(), "service", intel.OutcomeLite{
		Outcome: intel.OutcomeAvailable, CheckVersion: 1, EgressIP: egress.String(),
		ObservedAt: now.Add(-time.Minute).UnixNano(), ValidUntil: now.Add(time.Hour).UnixNano(),
	})
	reader := versionFlipAfterOutcome{Snapshot: snapshot, source: source}
	policy := model.QualityPolicy{RequiredChecks: map[string]string{"service": "available"}}
	if ok, reason := AdmitQuality(policy, entry, reader, now); ok || reason != ReasonQualityCheckPrefix+"service" {
		t.Fatalf("AdmitQuality() = (%v, %q), want rejection after concurrent version change", ok, reason)
	}
}

func TestAdmissionRejectsRuleVersionABAWithinOneCalculation(t *testing.T) {
	now := time.Now().UTC()
	rules := regressionRuleFS(1)
	engine := checks.NewEngine(checks.Options{
		BuiltinFS: fs.FS(rules),
		Now:       func() time.Time { return now },
		Logf:      func(string, ...any) {},
	})
	snapshot := intel.NewSnapshot()
	snapshot.SetCheckEngine(engine)
	entry := admitEntry(t)
	egress := entry.GetEgressIP()
	assessment := lite()
	assessment.ComputedAt = now.Add(-time.Minute).UnixNano()
	assessment.ValidUntil = now.Add(time.Hour).UnixNano()
	snapshot.SetAssessment(egress, assessment)
	snapshot.SetCheck(entry.Hash.Hex(), "service", intel.OutcomeLite{
		Outcome: intel.OutcomeAvailable, CheckVersion: 1, EgressIP: egress.String(),
		ObservedAt: now.Add(-time.Minute).UnixNano(), ValidUntil: now.Add(time.Hour).UnixNano(),
	})

	reader := reloadAbaAfterOutcome{Snapshot: snapshot, engine: engine, rules: rules, t: t}
	policy := model.QualityPolicy{RequiredChecks: map[string]string{"service": "available"}}
	if ok, reason := AdmitQuality(policy, entry, reader, now); ok || reason != ReasonQualityCheckPrefix+"service" {
		t.Fatalf("AdmitQuality() = (%v, %q), want rejection after a same-version ABA reload", ok, reason)
	}
	if versions := engine.CheckVersionsSnapshot(); versions["service"] != 1 {
		t.Fatalf("fixture ended at versions %v, want the original version 1", versions)
	}
}

type reloadAbaAfterOutcome struct {
	*intel.Snapshot
	engine *checks.Engine
	rules  fstest.MapFS
	t      *testing.T
}

func (s reloadAbaAfterOutcome) CheckOutcome(nodeHash, checkID string) (intel.OutcomeLite, bool) {
	outcome, found := s.Snapshot.CheckOutcome(nodeHash, checkID)
	s.rules["builtin/service.yaml"] = &fstest.MapFile{Data: []byte(regressionRuleYAML(2))}
	if err := s.engine.Reload(); err != nil {
		s.t.Errorf("reload version 2: %v", err)
		return outcome, found
	}
	s.rules["builtin/service.yaml"] = &fstest.MapFile{Data: []byte(regressionRuleYAML(1))}
	if err := s.engine.Reload(); err != nil {
		s.t.Errorf("reload version 1: %v", err)
	}
	return outcome, found
}

type mutableCheckVersionSource struct{ version atomic.Int64 }

func (s *mutableCheckVersionSource) CheckVersionsSnapshot() map[string]int {
	return map[string]int{"service": int(s.version.Load())}
}

type versionFlipAfterOutcome struct {
	*intel.Snapshot
	source *mutableCheckVersionSource
}

func (s versionFlipAfterOutcome) CheckOutcome(nodeHash, checkID string) (intel.OutcomeLite, bool) {
	outcome, found := s.Snapshot.CheckOutcome(nodeHash, checkID)
	s.source.version.Store(2)
	return outcome, found
}

func regressionRuleFS(version int) fstest.MapFS {
	return fstest.MapFS{"builtin/service.yaml": &fstest.MapFile{Data: []byte(regressionRuleYAML(version))}}
}

func regressionRuleYAML(version int) string {
	return fmt.Sprintf("id: service\nversion: %d\nname: Service\ncategory: other\nenabled: true\nsteps:\n  - id: home\n    request:\n      method: GET\n      url: https://example.test/\ndefault: unknown\n", version)
}
