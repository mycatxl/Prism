package checks

import (
	"io/fs"
	"testing"
	"testing/fstest"
	"time"
)

// countingEnabledSource counts how many times the engine asks for the effective
// enabled flag of a rule.
type countingEnabledSource struct {
	calls map[string]int
}

func (c *countingEnabledSource) CheckEnabled(checkID string) (bool, bool) {
	c.calls[checkID]++
	// found=false keeps the file's own flag authoritative, which is what the
	// production source does for a rule with no persisted row.
	return false, false
}

// TestEnabledSourceIsQueriedOncePerRulePerRun confirms the enabled source is
// read once during rule publication and rule selection uses the published
// immutable enabled map.
func TestEnabledSourceIsQueriedOncePerRulePerRun(t *testing.T) {
	rules := fstest.MapFS{}
	const ruleCount = 8
	for i := 0; i < ruleCount; i++ {
		id := "rule_" + string(rune('a'+i))
		rules["builtin/"+id+".yaml"] = &fstest.MapFile{Data: []byte(
			"id: " + id + "\nversion: 1\nname: Fixture " + id + "\ncategory: other\nenabled: true\n" +
				"ttl: 2h\ntimeout: 5s\ncalibrated: fixture\nsteps:\n  - id: home\n    request:\n" +
				"      method: GET\n      url: https://example.test/\noutcomes:\n  - when: {step: home, status_in: [200]}\n" +
				"    outcome: available\ndefault: unknown\n")}
	}
	source := &countingEnabledSource{calls: map[string]int{}}
	engine := NewEngine(Options{
		BuiltinFS:     fs.FS(rules),
		EnabledSource: source,
		Now:           time.Now,
		Logf:          t.Logf,
	})
	if errs := engine.LoadErrors(); len(errs) != 0 {
		t.Fatalf("load errors: %v", errs)
	}

	// Effective enabled flags are loaded once when the snapshot is published.
	for _, n := range source.calls {
		if n != 1 {
			t.Errorf("rule enabled flag published %d times, want 1", n)
		}
	}
	// Repeated rule selection must use the published map without any source reads.
	for i := 0; i < 3; i++ {
		selected := engine.selectRules(nil)
		if len(selected) != ruleCount {
			t.Fatalf("selection %d returned %d rules, want %d", i, len(selected), ruleCount)
		}
	}
	total := 0
	for _, n := range source.calls {
		total += n
		if n != 1 {
			t.Errorf("rule source queried %d times after snapshot publication, want exactly 1", n)
		}
	}
	if total != ruleCount {
		t.Errorf("enabled source queried %d times for %d rules after reload and repeated selection", total, ruleCount)
	}
}
