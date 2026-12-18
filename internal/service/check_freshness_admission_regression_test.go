package service

import (
	"errors"
	"fmt"
	"io/fs"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"prism/internal/intel/checks"
	"prism/internal/model"
	"prism/internal/platform"
	"prism/internal/routing"
	"prism/internal/state"
)

func TestCheckAdmissionReadsPublishedVersionsAcrossRealBoundaries(t *testing.T) {
	stateEngine, closeState := newStateEngineForTest(t)
	defer closeState()
	enabled := &countingStateCheckEnabled{engine: stateEngine}
	rules := fstest.MapFS{"builtin/chatgpt.yaml": &fstest.MapFile{Data: []byte(admissionRuleYAML(1))}}
	checkEngine := checks.NewEngine(checks.Options{
		BuiltinFS:     fs.FS(rules),
		EnabledSource: enabled,
		Logf:          func(string, ...any) {},
	})
	fixture := buildPreviewFilterFixture(t)
	fixture.cp.Engine = stateEngine
	fixture.cp.Intel = newIntelProjectionForTest(t, checkEngine)
	makeFixtureNodesRoutable(t, fixture.cp)

	policy := model.QualityPolicy{RequiredChecks: map[string]string{"chatgpt": "available"}}
	plat := platform.NewPlatform("freshness-admission", "Freshness admission", nil, nil)
	plat.QualityPolicy = policy
	fixture.cp.Pool.RegisterPlatform(plat)
	fixture.cp.Pool.RebuildPlatform(plat)
	if got := plat.View().Size(); got != 3 {
		t.Fatalf("initial platform view size=%d, want all 3 nodes with current available checks", got)
	}
	router := routing.NewRouter(routing.RouterConfig{
		Pool:        fixture.cp.Pool,
		Authorities: func() []string { return []string{"example.test"} },
		P2CWindow:   func() time.Duration { return time.Minute },
	})
	fixture.cp.Router = router
	previewRequest := PreviewFilterRequest{
		PlatformSpec:  &PlatformSpecFilter{RegexFilters: []string{".*"}},
		QualityPolicy: &policy,
	}
	preview, err := fixture.cp.PreviewPlatformScope(previewRequest)
	if err != nil || preview.Matched != 3 {
		t.Fatalf("initial preview matched=%d err=%v, want 3 admitted nodes", preview.Matched, err)
	}
	route, err := router.RouteRequestForPlatform(plat.ID, "owner", "", "example.test", nil)
	if err != nil {
		t.Fatalf("initial route: %v", err)
	}
	if !router.RouteStillValid(route, nil) {
		t.Fatal("initial route failed its live freshness handoff")
	}

	readsBeforeAdmission := enabled.reads.Load()
	for i := 0; i < 64; i++ {
		preview, err = fixture.cp.PreviewPlatformScope(previewRequest)
		if err != nil || preview.Matched != 3 {
			t.Fatalf("preview %d matched=%d err=%v", i, preview.Matched, err)
		}
		fixture.cp.Pool.RebuildPlatform(plat)
		if !router.RouteStillValid(route, nil) {
			t.Fatalf("route handoff %d rejected unchanged evidence", i)
		}
	}
	if got := enabled.reads.Load(); got != readsBeforeAdmission {
		t.Fatalf("EnabledSource reads grew during preview, Pool rebuild and routing: before=%d after=%d", readsBeforeAdmission, got)
	}

	updated, err := fixture.cp.IntelUpdateCheck("chatgpt", IntelUpdateCheckRequest{Enabled: intelTestBoolPtr(false)})
	if err != nil || updated.Enabled {
		t.Fatalf("disable check status=%+v err=%v, want disabled", updated, err)
	}
	readsAfterToggle := enabled.reads.Load()
	if router.RouteStillValid(route, nil) {
		t.Fatal("route handoff accepted an available result after the check was disabled")
	}
	preview, err = fixture.cp.PreviewPlatformScope(previewRequest)
	if err != nil || preview.Matched != 0 {
		t.Fatalf("preview after disabling check matched=%d err=%v, want 0", preview.Matched, err)
	}
	fixture.cp.Pool.RebuildPlatform(plat)
	if got := plat.View().Size(); got != 0 {
		t.Fatalf("Pool retained old available checks after disabling: view size=%d", got)
	}
	if _, err := router.RouteRequestForPlatform(plat.ID, "owner", "", "example.test", nil); !errors.Is(err, routing.ErrNoAvailableNodes) {
		t.Fatalf("routing after disabling = %v, want no available nodes", err)
	}

	rules["builtin/chatgpt.yaml"] = &fstest.MapFile{Data: []byte(admissionRuleYAML(2))}
	if err := checkEngine.Reload(); err != nil {
		t.Fatalf("reload rule version: %v", err)
	}
	updated, err = fixture.cp.IntelUpdateCheck("chatgpt", IntelUpdateCheckRequest{Enabled: intelTestBoolPtr(true)})
	if err != nil || !updated.Enabled {
		t.Fatalf("re-enable version 2 check status=%+v err=%v", updated, err)
	}
	preview, err = fixture.cp.PreviewPlatformScope(previewRequest)
	if err != nil || preview.Matched != 0 {
		t.Fatalf("preview after hot reload matched=%d err=%v, want old version 1 outcomes rejected", preview.Matched, err)
	}
	fixture.cp.Pool.RebuildPlatform(plat)
	if got := plat.View().Size(); got != 0 {
		t.Fatalf("Pool admitted old version 1 outcomes after hot reload: view size=%d", got)
	}
	if _, err := router.RouteRequestForPlatform(plat.ID, "owner", "", "example.test", nil); !errors.Is(err, routing.ErrNoAvailableNodes) {
		t.Fatalf("routing after hot reload = %v, want no available nodes", err)
	}
	if got := enabled.reads.Load(); got <= readsAfterToggle {
		t.Fatalf("test source did not observe hot-reload/toggle publication reads: before=%d after=%d", readsAfterToggle, got)
	}
}

type countingStateCheckEnabled struct {
	engine *state.StateEngine
	reads  atomic.Int64
}

func (s *countingStateCheckEnabled) CheckEnabled(checkID string) (bool, bool) {
	s.reads.Add(1)
	rows, err := s.engine.ListIntelProviderSettings()
	if err != nil {
		return false, false
	}
	wanted := checks.CheckSettingID(checkID)
	for _, row := range rows {
		if row.ProviderID == wanted {
			return row.Enabled, true
		}
	}
	return false, false
}

func admissionRuleYAML(version int) string {
	return fmt.Sprintf("id: chatgpt\nversion: %d\nname: ChatGPT\ncategory: ai\nenabled: true\nsteps:\n  - id: home\n    request:\n      method: GET\n      url: https://example.test/\ndefault: unknown\n", version)
}

var _ checks.EnabledSource = (*countingStateCheckEnabled)(nil)
