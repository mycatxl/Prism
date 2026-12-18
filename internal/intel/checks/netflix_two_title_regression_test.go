package checks

import "testing"

func TestNetflixAvailabilityRequiresBothSuccessfulTitlePages(t *testing.T) {
	rule := builtinRuleForTest(t, "netflix")
	dark := response("original", 200, `<html><title>Watch Dark | Netflix</title><div data-uia="title-info">Watch Dark</div></html>`)
	breakingBad := response("licensed", 200, `<html><title>Breaking Bad | Netflix</title><div data-uia="title-info">Watch Breaking Bad</div></html>`)
	generic200 := response("licensed", 200, `<html><title>Error</title><body>Request could not be completed</body></html>`)

	for _, tc := range []struct {
		name     string
		original stepResult
		licensed stepResult
		want     string
	}{
		{name: "both title pages", original: dark, licensed: breakingBad, want: OutcomeAvailable},
		{name: "licensed title missing", original: dark, licensed: generic200, want: OutcomeUnknown},
		{name: "original title missing", original: response("original", 200, `<html><title>Error</title></html>`), licensed: breakingBad, want: OutcomeUnknown},
		{name: "both responses generic", original: response("original", 200, ""), licensed: generic200, want: OutcomeUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := classify(rule, map[string]stepResult{"original": tc.original, "licensed": tc.licensed})
			if got != tc.want {
				t.Fatalf("classify() = %q, want %q", got, tc.want)
			}
		})
	}
}
