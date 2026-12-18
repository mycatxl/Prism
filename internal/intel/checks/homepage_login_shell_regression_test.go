package checks

import (
	"net/http"
	"testing"
)

func TestAnonymousHomepageAndLoginShellsCountAsReachable(t *testing.T) {
	goodChatGPT := `<html><title>ChatGPT</title><main><a href="https://auth.openai.com">Sign in</a></main></html>`
	for _, tc := range []struct {
		name  string
		rule  string
		steps map[string]stepResult
	}{
		{
			name: "ChatGPT homepage despite mobile diagnostic denial",
			rule: "chatgpt",
			steps: map[string]stepResult{
				"original": response("original", http.StatusOK, goodChatGPT),
				"probe":    response("probe", http.StatusOK, `{"type":"dc","cf_details":"Request is not allowed"}`),
			},
		},
		{
			name: "Claude anonymous login shell",
			rule: "claude",
			steps: map[string]stepResult{
				"bootstrap": response("bootstrap", http.StatusOK, `<html><title>Claude</title><script>window.__remixContext={"state":{"loaderData":{"root":{"user":null}}}}</script><h1>Sign in</h1></html>`),
			},
		},
		{
			name: "YouTube Premium sign-in shell without entitlement",
			rule: "youtube_premium",
			steps: map[string]stepResult{
				"premium": response("premium", http.StatusOK, `<html><ytd-app><script>ytcfg.set({"GL":"JP"})</script><main><h1>Sign in</h1></main></ytd-app></html>`),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := classify(builtinRuleForTest(t, tc.rule), tc.steps); got != OutcomeAvailable {
				t.Fatalf("classify() = %q, want %q", got, OutcomeAvailable)
			}
		})
	}

	// Empty or generic 200 responses are still unknown. Availability must come
	// from a recognizable service shell, never from treating unknown as success.
	for _, tc := range []struct {
		name  string
		rule  string
		steps map[string]stepResult
	}{
		{name: "empty ChatGPT homepage", rule: "chatgpt", steps: map[string]stepResult{"original": response("original", http.StatusOK, ""), "probe": response("probe", http.StatusOK, goodChatGPT)}},
		{name: "generic Claude page", rule: "claude", steps: map[string]stepResult{"bootstrap": response("bootstrap", http.StatusOK, `<html><title>Error</title><body>Sign in failed</body></html>`)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := classify(builtinRuleForTest(t, tc.rule), tc.steps); got != OutcomeUnknown {
				t.Fatalf("classify() = %q, want %q", got, OutcomeUnknown)
			}
		})
	}
}
