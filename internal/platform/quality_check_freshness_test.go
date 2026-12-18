package platform

import (
	"testing"
	"time"

	"prism/internal/intel"
	"prism/internal/model"
)

func TestRequiredCheckRequiresCurrentEnabledVersionAndEgress(t *testing.T) {
	cases := []struct {
		name      string
		version   int
		changedIP bool
		active    map[string]int
		wantPass  bool
	}{
		{name: "fresh available result", version: 7, active: map[string]int{"service": 7}, wantPass: true},
		{name: "stale rule version", version: 6, active: map[string]int{"service": 7}},
		{name: "removed or disabled rule", version: 7, active: map[string]int{}},
		{name: "changed egress", version: 7, changedIP: true, active: map[string]int{"service": 7}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entry := admitEntry(t)
			snapshot := newFakeSnapshot()
			currentIP := entry.GetEgressIP().String()
			snapshot.set(currentIP, lite())
			snapshot.versions = tc.active
			testedIP := currentIP
			if tc.changedIP {
				testedIP = "192.0.2.222"
			}
			snapshot.SetCheck(entry.Hash.Hex(), "service", intel.OutcomeLite{
				Outcome: intel.OutcomeAvailable, CheckVersion: tc.version, EgressIP: testedIP,
				ObservedAt: admitNow.Add(-time.Minute).UnixNano(), ValidUntil: admitNow.Add(time.Hour).UnixNano(),
			})
			policy := model.QualityPolicy{RequiredChecks: map[string]string{"service": "available"}}
			ok, reason := AdmitQuality(policy, entry, snapshot, admitNow)
			if ok != tc.wantPass {
				t.Fatalf("AdmitQuality() = (%v, %q), want admitted=%v", ok, reason, tc.wantPass)
			}
			if tc.wantPass && reason != "" {
				t.Fatalf("passing check returned reason %q", reason)
			}
			if !tc.wantPass && reason != ReasonQualityCheckPrefix+"service" {
				t.Fatalf("rejection reason = %q, want %q", reason, ReasonQualityCheckPrefix+"service")
			}
		})
	}
}

func TestRequiredCheckDoesNotInferEnabledVersionFromStoredResult(t *testing.T) {
	entry := admitEntry(t)
	snapshot := newFakeSnapshot().set(entry.GetEgressIP().String(), lite()).SetCheckVersions(map[string]int{})
	snapshot.SetCheck(entry.Hash.Hex(), "service", intel.OutcomeLite{
		Outcome: intel.OutcomeAvailable, CheckVersion: 7, EgressIP: entry.GetEgressIP().String(),
		ValidUntil: admitNow.Add(time.Hour).UnixNano(),
	})
	snapshot.SetCheckVersions(map[string]int{})
	policy := model.QualityPolicy{RequiredChecks: map[string]string{"service": "available"}}
	if ok, reason := AdmitQuality(policy, entry, snapshot, admitNow); ok || reason != ReasonQualityCheckPrefix+"service" {
		t.Fatalf("stored result without active rule version admitted: ok=%v reason=%q", ok, reason)
	}
}
