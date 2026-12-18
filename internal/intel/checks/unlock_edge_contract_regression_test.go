package checks

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChatGPTBrandedErrorIsNotReachable(t *testing.T) {
	rule := builtinRuleForTest(t, "chatgpt")
	steps := map[string]stepResult{
		"original": response("original", http.StatusOK, `<html><title>ChatGPT - Service unavailable</title><main>Service unavailable</main></html>`),
		"probe":    response("probe", http.StatusOK, `{"type":"other"}`),
	}
	if got := classify(rule, steps); got != OutcomeUnknown {
		t.Fatalf("branded error page outcome=%q, want %q", got, OutcomeUnknown)
	}
}

func TestOpenAILoginShellOverridesMobileDiagnostic(t *testing.T) {
	rule := builtinRuleForTest(t, "chatgpt")
	steps := map[string]stepResult{
		"original": response("original", http.StatusOK, `<html><title>Log in | OpenAI</title><main><form action="https://auth.openai.com/u/login/identifier"><input name="username"></form></main></html>`),
		"probe":    response("probe", http.StatusOK, `{"type":"dc","cf_details":"Request is not allowed"}`),
	}
	if got := classify(rule, steps); got != OutcomeAvailable {
		t.Fatalf("normal OpenAI login shell outcome=%q, want %q", got, OutcomeAvailable)
	}
}

func TestClaudeGenericRemixPageIsNotReachable(t *testing.T) {
	rule := builtinRuleForTest(t, "claude")
	steps := map[string]stepResult{
		"bootstrap": response("bootstrap", http.StatusOK, `<html><title>Error</title><script>window.__remixContext={"state":{"loaderData":{}}}</script><main>Internal server error</main></html>`),
	}
	if got := classify(rule, steps); got != OutcomeUnknown {
		t.Fatalf("generic Remix page outcome=%q, want %q", got, OutcomeUnknown)
	}
}

func TestGoogleSearchReferencesDoNotBecomeChallenges(t *testing.T) {
	rule := builtinRuleForTest(t, "google_captcha")
	for _, marker := range []string{"/sorry/", "unusual traffic", "g-recaptcha"} {
		t.Run(marker, func(t *testing.T) {
			body := `<html><div id="rso"><div class="MjjYud"><a href="https://developers.google.com/recaptcha/docs/display"><h3>Documentation</h3></a><p>Search results discuss ` + marker + ` as a topic.</p></div></div></html>`
			steps := map[string]stepResult{"search": response("search", http.StatusOK, body)}
			if got := classify(rule, steps); got != OutcomeAvailable {
				t.Fatalf("normal search result mentioning %q outcome=%q, want %q", marker, got, OutcomeAvailable)
			}
		})
	}
	contentOnly := map[string]stepResult{"search": response("search", http.StatusOK, `<html>/sorry/ unusual traffic</html>`)}
	if got := classify(rule, contentOnly); got != OutcomeUnknown {
		t.Fatalf("unstructured challenge words outcome=%q, want %q", got, OutcomeUnknown)
	}
}

func TestTikTokChallengeSignalsPrecedeAnonymousHomepage(t *testing.T) {
	rule := builtinRuleForTest(t, "tiktok")
	for _, marker := range []string{"_wafchallengeid", "SlardarWAF"} {
		t.Run(marker, func(t *testing.T) {
			body := `<script id="SIGI_STATE" type="application/json">{}</script><div>` + marker + `</div>`
			if got := classify(rule, map[string]stepResult{"home": response("home", http.StatusOK, body)}); got != OutcomeCaptcha {
				t.Fatalf("homepage plus %s outcome=%q, want %q", marker, got, OutcomeCaptcha)
			}
		})
	}
	if got := classify(rule, map[string]stepResult{"home": response("home", http.StatusUnavailableForLegalReasons, `<script id="SIGI_STATE">{}</script>`)}); got != OutcomeBlocked {
		t.Fatalf("451 anonymous shell outcome=%q, want %q", got, OutcomeBlocked)
	}
}

func TestYouTubeAnonymousShellDoesNotRequireEnglishSignInCopy(t *testing.T) {
	rule := builtinRuleForTest(t, "youtube_premium")
	for _, tc := range []struct{ name, label string }{
		{name: "French", label: "Se connecter"},
		{name: "Japanese", label: "ログイン"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `<html><ytd-app><script>ytcfg.set({"GL":"JP"})</script><a href="https://accounts.google.com/ServiceLogin">` + tc.label + `</a></ytd-app></html>`
			if got := classify(rule, map[string]stepResult{"premium": response("premium", http.StatusOK, body)}); got != OutcomeAvailable {
				t.Fatalf("localized anonymous YouTube shell outcome=%q, want %q", got, OutcomeAvailable)
			}
		})
	}
}

func TestGeminiBodyLimitUsesTheActualTruncationWindow(t *testing.T) {
	rule := builtinRuleForTest(t, "gemini")
	request := *rule.Steps[0].Request
	limit := request.MaxBodyBytes
	if limit != 8192 {
		t.Fatalf("Gemini body cap = %d, want the calibrated 8192 byte window", limit)
	}
	engine := NewEngine(Options{BuiltinFS: minimalEngineFS()})
	for _, tc := range []struct {
		name        string
		markerStart int
		want        string
	}{
		{name: "marker ends at last byte in window", markerStart: limit - len("Gemini"), want: OutcomeAvailable},
		{name: "marker crosses window", markerStart: limit - 2, want: OutcomeUnknown},
		{name: "marker starts after window", markerStart: limit + 1, want: OutcomeUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := "WIZ_global_data"
			body := prefix + strings.Repeat("x", tc.markerStart-len(prefix)) + "Gemini" + strings.Repeat("y", 64)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
			defer server.Close()
			request.URL = server.URL
			step := Step{ID: "home", Request: &request}
			result := engine.executeRequest(context.Background(), step, &testOutbound{})
			if result.BodyBytes != limit || !result.Truncated || len(result.Body) != limit {
				t.Fatalf("body boundary result: bytes=%d len=%d truncated=%v, want exactly %d and truncated", result.BodyBytes, len(result.Body), result.Truncated, limit)
			}
			if got := classify(rule, map[string]stepResult{"home": result}); got != tc.want {
				t.Fatalf("classify at actual body boundary=%q, want %q", got, tc.want)
			}
		})
	}
}
