package checks

import (
	"net/http"
	"strings"
	"testing"
)

// TestExtractRegionFromRedirectLocation covers the 2026-09-25 Netflix capture:
// the title page answers 301 with an empty body and only the Location header
// carries the region ("/jp-en/"), which is what header_regex reads.
func TestExtractRegionFromRedirectLocation(t *testing.T) {
	rule, err := ParseRule(regionFixtureYAML("region:\n  step: home\n  header_regex: {Location: \"/([a-z]{2})-en/\"}\n"), "user", "fixture.yaml")
	if err != nil {
		t.Fatalf("ParseRule = %v, want success", err)
	}
	redirect := map[string]stepResult{"home": {
		ID: "home", Status: http.StatusMovedPermanently, Connected: true,
		Header: http.Header{"Location": []string{"https://www.netflix.com/jp-en/title/80100172"}},
	}}
	if region := extractRegion(rule.Region, redirect); region != "JP" {
		t.Fatalf("region = %q, want %q", region, "JP")
	}

	// A Location without a region prefix must not be turned into a region code.
	plain := map[string]stepResult{"home": {
		ID: "home", Status: http.StatusOK, Connected: true,
		Header: http.Header{"Location": []string{"https://www.netflix.com/title/80100172"}},
	}}
	if region := extractRegion(rule.Region, plain); region != "" {
		t.Fatalf("region = %q, want empty", region)
	}
}

// TestExtractRegionPrefersBodyOverHeader pins the documented order: the body
// matcher runs first, header_regex only covers the cases where the body is empty.
func TestExtractRegionPrefersBodyOverHeader(t *testing.T) {
	rule, err := ParseRule(regionFixtureYAML(
		"region:\n  step: home\n  body_regex: '\"countryCode\":\"([A-Z]{2})\"'\n  header_regex: {Location: \"/([a-z]{2})-en/\"}\n"),
		"user", "fixture.yaml")
	if err != nil {
		t.Fatalf("ParseRule = %v, want success", err)
	}
	both := map[string]stepResult{"home": {
		ID: "home", Status: http.StatusOK, Connected: true, Body: `{"countryCode":"US"}`,
		Header: http.Header{"Location": []string{"https://www.netflix.com/jp-en/title/80100172"}},
	}}
	if region := extractRegion(rule.Region, both); region != "US" {
		t.Fatalf("region = %q, want %q (body matcher wins)", region, "US")
	}

	headerOnly := map[string]stepResult{"home": {
		ID: "home", Status: http.StatusMovedPermanently, Connected: true,
		Header: http.Header{"Location": []string{"https://www.netflix.com/jp-en/title/80100172"}},
	}}
	if region := extractRegion(rule.Region, headerOnly); region != "JP" {
		t.Fatalf("region = %q, want %q (header fallback)", region, "JP")
	}
}

// TestRegionValidationNeedsBodyOrHeaderRegex checks the region shape rules: at
// least one matcher is required, and each matcher needs at least one capture
// group — the engine reads group 1 as the region code and ignores any others, so
// extra groups stay loadable for backwards compatibility with rules written
// before this validation existed.
func TestRegionValidationNeedsBodyOrHeaderRegex(t *testing.T) {
	cases := []struct {
		name    string
		region  string
		wantErr string
	}{
		{
			name:   "header only",
			region: "region:\n  step: home\n  header_regex: {Location: \"/([a-z]{2})-en/\"}\n",
		},
		{
			name:   "body only",
			region: "region:\n  step: home\n  body_regex: '\"countryCode\":\"([A-Z]{2})\"'\n",
		},
		{
			name:    "neither matcher",
			region:  "region:\n  step: home\n",
			wantErr: "region needs a body_regex or a header_regex",
		},
		{
			name:    "header without capture group",
			region:  "region:\n  step: home\n  header_regex: {Location: \"/[a-z]{2}-en/\"}\n",
			wantErr: "needs a capture group",
		},
		{
			name:   "header with two capture groups stays loadable",
			region: "region:\n  step: home\n  header_regex: {Location: \"/(([a-z]{2})-en)/\"}\n",
		},
		{
			name:   "body with two capture groups stays loadable",
			region: "region:\n  step: home\n  body_regex: '\"(([A-Z]{2}))\"'\n",
		},
		{
			name:    "header regex does not compile",
			region:  "region:\n  step: home\n  header_regex: {Location: \"/([a-z\"}\n",
			wantErr: "region header_regex Location",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseRule(regionFixtureYAML(tc.region), "user", "fixture.yaml")
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("ParseRule = %v, want success", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ParseRule succeeded, want an error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

// TestBuiltinRulesLoadAndValidate keeps the shipped set honest: every built-in
// must validate (region specs included) and Netflix must read its region from
// the Location header after the 2026-09-25 calibration.
func TestBuiltinRulesLoadAndValidate(t *testing.T) {
	rules, errs := LoadFS(builtinFiles, builtinDir, "builtin")
	if len(errs) != 0 {
		t.Fatalf("builtin rule load errors: %v", errs)
	}
	if len(rules) != 8 {
		t.Fatalf("builtin rules = %d, want 8", len(rules))
	}
	netflix := builtinRuleForTest(t, "netflix")
	if netflix.Region == nil {
		t.Fatal("netflix has no region spec")
	}
	if netflix.Region.BodyRegex != "" {
		t.Fatalf("netflix region body_regex = %q, want empty: a 301 response has no body", netflix.Region.BodyRegex)
	}
	if len(netflix.Region.headerRegex) != 1 || netflix.Region.headerRegex[0].name != "Location" {
		t.Fatalf("netflix region header patterns = %+v, want one Location matcher", netflix.Region.headerRegex)
	}
}

func TestNetflixAnonymousSuccessfulTitleRoutesAreAvailable(t *testing.T) {
	rule := builtinRuleForTest(t, "netflix")
	original := response("original", 301, "")
	original.Header = http.Header{"Location": []string{"https://www.netflix.com/jp-en/title/80100172"}}
	available := map[string]stepResult{"original": original, "licensed": netflixRedirect("70143836")}
	if outcome := classify(rule, available); outcome != OutcomeUnknown {
		t.Fatalf("redirect-only original title outcome = %q, want %q until final title route is checked", outcome, OutcomeUnknown)
	}
	if region := extractRegion(rule.Region, available); region != "JP" {
		t.Fatalf("region = %q, want %q", region, "JP")
	}

	original = response("original", 200, `<html><title>Watch Dark | Netflix</title><div data-uia="title-info">Watch Dark</div></html>`)
	licensed := response("licensed", 200, `<html><title>Breaking Bad | Netflix</title><div data-uia="title-info">Watch Breaking Bad</div></html>`)
	available = map[string]stepResult{"original": original, "licensed": licensed}
	if outcome := classify(rule, available); outcome != OutcomeAvailable {
		t.Fatalf("anonymous successful title pages outcome = %q, want available", outcome)
	}

	regionLimited := map[string]stepResult{"original": original, "licensed": {ID: "licensed", Status: http.StatusForbidden, Connected: true}}
	if outcome := classify(rule, regionLimited); outcome != OutcomeRegionLimited {
		t.Fatalf("outcome = %q, want %q", outcome, OutcomeRegionLimited)
	}
}

// TestBuiltinOutcomeFixtures checks representative positive and negative
// matcher inputs against the shipped rules; these fixtures are not live captures.
func TestBuiltinOutcomeFixtures(t *testing.T) {
	cases := []struct {
		check      string
		step       string
		result     stepResult
		want       string
		wantRegion string
	}{
		{
			check: "tiktok", step: "home", want: OutcomeCaptcha,
			result: stepResult{ID: "home", Status: http.StatusOK, Connected: true,
				Body: `<p id="wci" class="_wafchallengeid">Please wait...</p><script>{"slardarClient": "SlardarWAF"}</script>`},
		},
		{
			check: "claude", step: "bootstrap", want: OutcomeCaptcha,
			result: stepResult{ID: "bootstrap", Status: http.StatusForbidden, Connected: true,
				Body: `<script src="/cdn-cgi/challenge-platform/h/b/orchestrate/chl_page/v1?ray=abc"></script>`},
		},
		{
			check: "claude", step: "bootstrap", want: OutcomeAvailable,
			result: stepResult{ID: "bootstrap", Status: http.StatusOK, Connected: true, Body: `<html><title>Claude</title><main><script>window.__remixContext={"state":{"loaderData":{}}}</script><h1>Sign in</h1></main></html>`},
		},
		{
			check: "gemini", step: "home", want: OutcomeAvailable,
			result: stepResult{ID: "home", Status: http.StatusOK, Connected: true, Body: `<main>Gemini WIZ_global_data</main>`},
		},
		{
			check: "chatgpt", step: "original", want: OutcomeAvailable,
			result: stepResult{ID: "original", Status: http.StatusOK, Connected: true, Body: `<html><title>ChatGPT</title><main><a href="https://auth.openai.com">Sign in</a></main></html>`},
		},
		{
			check: "chatgpt", step: "probe", want: OutcomeBlocked,
			result: stepResult{ID: "probe", Status: http.StatusOK, Connected: true, Body: `{"cf_details":"Request is not allowed. Please try again later.", "type":"dc"}`},
		},
		{
			check: "youtube_premium", step: "premium", want: OutcomeAvailable, wantRegion: "JP",
			result: stepResult{ID: "premium", Status: http.StatusOK, Connected: true, Body: `<ytd-app>ytcfg.set({"GL":"JP"}) Sign in</ytd-app>`},
		},
	}
	for _, tc := range cases {
		t.Run(tc.check, func(t *testing.T) {
			rule := builtinRuleForTest(t, tc.check)
			steps := map[string]stepResult{tc.step: tc.result}
			if outcome := classify(rule, steps); outcome != tc.want {
				t.Fatalf("outcome = %q, want %q", outcome, tc.want)
			}
			if tc.wantRegion != "" {
				if region := extractRegion(rule.Region, steps); region != tc.wantRegion {
					t.Fatalf("region = %q, want %q", region, tc.wantRegion)
				}
			}
		})
	}
}

// TestYoutubeRegionMarkerIsInsideTheBodyCap pins the 2026-10-02 fix. Measured
// against a real response, "countryCode":"XX" first appears at byte offset
// ~866312 of an ~888 KB body, while youtube_premium reads at most 262144 bytes —
// so a body_regex anchored on countryCode can never match and the region stayed
// empty. The early ytcfg "GL" field carries the same value at ~56 KiB, inside the
// cap. This test builds a body with exactly that layout: GL early, countryCode
// far past the cap. It fails if the matcher regresses to countryCode only.
func TestYoutubeRegionMarkerIsInsideTheBodyCap(t *testing.T) {
	rule := builtinRuleForTest(t, "youtube_premium")
	step, ok := rule.Steps[0].Request, rule.Steps[0].Request != nil
	if !ok {
		t.Fatal("youtube_premium has no request step")
	}
	cap := step.MaxBodyBytes
	if cap <= 0 {
		t.Fatalf("youtube_premium max_body_bytes = %d, want a positive cap", cap)
	}

	const glOffset = 56000
	if cap <= glOffset {
		t.Fatalf("max_body_bytes = %d leaves no room for the measured GL offset %d", cap, glOffset)
	}
	const serviceShell = `<html><ytd-app><script>ytcfg.set({"INNERTUBE_CONTEXT_CLIENT_NAME":"WEB"})</script></ytd-app>`
	if glOffset < len(serviceShell) {
		t.Fatalf("measured region marker offset %d overlaps the service shell (%d bytes)", glOffset, len(serviceShell))
	}
	body := serviceShell + strings.Repeat("x", glOffset-len(serviceShell)) + `"GL":"JP"` + strings.Repeat("y", cap) + `"countryCode":"US"`
	truncated := body
	if len(truncated) > cap {
		truncated = truncated[:cap]
	}
	if !strings.Contains(truncated, `"GL":"JP"`) || strings.Contains(truncated, `"countryCode":"US"`) {
		t.Fatalf("fixture markers are not on opposite sides of the actual %d byte cap", cap)
	}
	steps := map[string]stepResult{"premium": {ID: "premium", Status: http.StatusOK, Connected: true, Body: truncated}}
	if outcome := classify(rule, steps); outcome != OutcomeAvailable {
		t.Fatalf("near-cap endpoint boot marker outcome=%q, want available", outcome)
	}
	if region := extractRegion(rule.Region, steps); region != "JP" {
		t.Fatalf("near-cap endpoint region=%q, want JP from the in-window GL marker", region)
	}
}

// TestTiktokRegionMarkerIsInsideTheBodyCap pins the recalibrated cap against the
// worst offset measured on real nodes, so an edit that lowers the cap below it
// fails here instead of silently emptying the region field.
//
// Measured through the pool on 2026-09-28, across two independent runs:
//   - 480 requests (the first run): 388 full pages of 366-411 KB, region at
//     53856-134607 (387 samples);
//   - 45 requests (the verification run): 40 full pages of 368-402 KB, region at
//     92867-126325 (40 samples, p50 101133).
//
// The earlier 2026-10-02 note claimed the worst offset was 105215, but that came
// from only 15 samples and was too low. Both runs agree the marker sits between
// ~19% and ~33% into the page, and 134607 is the worst case seen so far.
//
// The cap stays 163840, which leaves 29233 bytes (18%) over that worst case. The
// page itself is 366-411 KB, so anything larger would only read bytes no matcher
// looks at - and this is a bounded read: markers past the cap never match.
func TestTiktokRegionMarkerIsInsideTheBodyCap(t *testing.T) {
	rule := builtinRuleForTest(t, "tiktok")
	if rule.Steps[0].Request == nil {
		t.Fatal("tiktok has no request step")
	}
	cap := rule.Steps[0].Request.MaxBodyBytes
	if cap <= 0 {
		t.Fatalf("tiktok max_body_bytes = %d, want a positive cap", cap)
	}

	// Worst region offset measured across 427 full pages in two runs.
	const regionOffset = 134607
	if cap <= regionOffset {
		t.Fatalf("max_body_bytes = %d does not cover the measured region offset %d", cap, regionOffset)
	}
	if headroom := cap - regionOffset; headroom < 16384 {
		t.Fatalf("max_body_bytes = %d leaves only %d bytes over the worst measured offset %d, want at least 16384",
			cap, headroom, regionOffset)
	}

	// A page shaped like the measured ones: the marker sits at the measured
	// offset and ~270 KB of page follows, so the page is longer than the cap
	// while the marker stays inside it.
	body := strings.Repeat("x", regionOffset) + `,"region":"NL","SIGI_STATE":{}}` + strings.Repeat("y", 270000)
	truncated := body
	if len(truncated) > cap {
		truncated = truncated[:cap]
	}
	if !strings.Contains(truncated, `"region"`) {
		t.Fatal("fixture is wrong: the region marker must fall inside the cap")
	}

	steps := map[string]stepResult{"home": {
		ID: "home", Status: http.StatusOK, Connected: true, Body: truncated,
	}}
	if region := extractRegion(rule.Region, steps); region != "NL" {
		t.Fatalf("region = %q, want %q: the matcher must read the marker inside the cap", region, "NL")
	}
	if outcome := classify(rule, steps); outcome != OutcomeAvailable {
		t.Fatalf("outcome = %q, want %q for an anonymous successful homepage", outcome, OutcomeAvailable)
	}

	// The other measured shape: the 1462-byte challenge page carries no region,
	// so the outcome is captcha and the region stays empty.
	challenge := map[string]stepResult{"home": {
		ID: "home", Status: http.StatusOK, Connected: true,
		Body: `<p id="wci" class="_wafchallengeid"></p><script>{"slardarClient": "SlardarWAF"}</script>`,
	}}
	if outcome := classify(rule, challenge); outcome != OutcomeCaptcha {
		t.Fatalf("outcome = %q, want %q", outcome, OutcomeCaptcha)
	}
	if region := extractRegion(rule.Region, challenge); region != "" {
		t.Fatalf("region = %q, want empty on a challenge page", region)
	}
}

// TestTiktokChallengePrecedesAnonymousSuccess distinguishes the known WAF
// challenge from an ordinary anonymous HTTP 200 homepage.
func TestTiktokChallengePrecedesAnonymousSuccess(t *testing.T) {
	rule := builtinRuleForTest(t, "tiktok")
	// A known WAF challenge stays distinct; ordinary anonymous success does not
	// need a region field to establish reachability.
	challenge := map[string]stepResult{"home": {ID: "home", Status: http.StatusOK, Connected: true, Body: `<p id="wci" class="_wafchallengeid">Please wait...</p><script>{"slardarClient":"SlardarWAF"}</script>`}}
	if got := classify(rule, challenge); got != OutcomeCaptcha {
		t.Fatalf("challenge=%q, want captcha", got)
	}
	generic := map[string]stepResult{"home": {ID: "home", Status: http.StatusOK, Connected: true, Body: `<html><script id="__UNIVERSAL_DATA_FOR_REHYDRATION__">{"SIGI_STATE":{}}</script><main>For You</main></html>`}}
	if got := classify(rule, generic); got != OutcomeAvailable {
		t.Fatalf("generic homepage=%q, want available", got)
	}
}

// TestNetflixBodyReadRemainsBounded keeps the response cap modest while
// ensuring the known short challenge marker remains matchable.
func TestNetflixBodyReadRemainsBounded(t *testing.T) {
	rule := builtinRuleForTest(t, "netflix")
	const maxUseful = 8192
	for _, step := range rule.Steps {
		if step.Request == nil {
			continue
		}
		if step.Request.MaxBodyBytes > maxUseful {
			t.Fatalf("step %s max_body_bytes = %d, want <= %d",
				step.ID, step.Request.MaxBodyBytes, maxUseful)
		}
	}

	// Only title-specific response content proves reachability; a generic HTTP 200 does not.
	full := map[string]stepResult{
		"original": {ID: "original", Status: http.StatusOK, FinalURL: "https://www.netflix.com/jp-en/title/80100172", Connected: true, Body: `<html><title>Watch Dark | Netflix</title><div data-uia="title-info">Watch Dark</div></html>`},
		"licensed": {ID: "licensed", Status: http.StatusOK, FinalURL: "https://www.netflix.com/jp-en/title/70143836", Connected: true, Body: `<html><title>Breaking Bad | Netflix</title><div data-uia="title-info">Watch Breaking Bad</div></html>`},
	}
	if outcome := classify(rule, full); outcome != OutcomeAvailable {
		t.Fatalf("outcome = %q, want available for anonymous title-page responses", outcome)
	}
	generic := map[string]stepResult{
		"original": {ID: "original", Status: http.StatusOK, Connected: true, Body: `<html><title>Generic error page</title></html>`},
		"licensed": full["licensed"],
	}
	if outcome := classify(rule, generic); outcome != OutcomeUnknown {
		t.Fatalf("outcome = %q, want unknown for generic HTTP 200 error page", outcome)
	}
	challenge := map[string]stepResult{
		"original": {ID: "original", Status: http.StatusOK, Connected: true, Body: `<script>challenge-platform</script>`},
		"licensed": full["licensed"],
	}
	if outcome := classify(rule, challenge); outcome != OutcomeCaptcha {
		t.Fatalf("outcome = %q, want captcha for a challenge response", outcome)
	}
	if region := extractRegion(rule.Region, full); region != "" {
		t.Fatalf("region = %q, want empty without a region-prefixed Location", region)
	}

	// The measured 301 shape still yields its region from the header alone.
	withLocation := map[string]stepResult{"original": netflixRedirect("80100172")}
	if region := extractRegion(rule.Region, withLocation); region != "JP" {
		t.Fatalf("region = %q, want %q", region, "JP")
	}
}

// netflixRedirect builds the measured 301 answer of one Netflix title page: no
// body, the region only in the Location header.
func netflixRedirect(titleID string) stepResult {
	return stepResult{
		ID: "original", Status: http.StatusMovedPermanently, Connected: true,
		Header: http.Header{"Location": []string{"https://www.netflix.com/jp-en/title/" + titleID}},
	}
}

// builtinRuleForTest loads one shipped rule through the embedded rule set.
func builtinRuleForTest(t *testing.T, id string) *Rule {
	t.Helper()
	rules, errs := LoadFS(builtinFiles, builtinDir, "builtin")
	if len(errs) != 0 {
		t.Fatalf("builtin rule load errors: %v", errs)
	}
	for _, rule := range rules {
		if rule.ID == id {
			return rule
		}
	}
	t.Fatalf("builtin rule %s not found", id)
	return nil
}

// classify mirrors the outcome loop of Engine.runRule without a node/network.
func classify(rule *Rule, steps map[string]stepResult) string {
	outcome := rule.Default
	for _, candidate := range rule.Outcomes {
		if matches(candidate, steps) {
			outcome = candidate.Outcome
			break
		}
	}
	return outcome
}

func response(id string, status int, body string) stepResult {
	result := stepResult{ID: id, Status: status, Connected: true, Body: body}
	switch id {
	case "original":
		result.FinalURL = "https://www.netflix.com/title/80100172"
	case "licensed":
		result.FinalURL = "https://www.netflix.com/title/70143836"
	}
	return result
}

func TestGeminiAnonymousSuccessDoesNotRequireRegionMetadata(t *testing.T) {
	rule := builtinRuleForTest(t, "gemini")
	steps := map[string]stepResult{"home": {ID: "home", Status: http.StatusOK, Connected: true, Body: `<html><script>window.WIZ_global_data={}</script><main>Gemini</main></html>`}}
	if got := classify(rule, steps); got != OutcomeAvailable {
		t.Fatalf("anonymous 200 outcome=%q, want available", got)
	}
}

func TestGoogleSearchAnonymousSuccessIsAvailable(t *testing.T) {
	rule := builtinRuleForTest(t, "google_captcha")
	result := stepResult{ID: "search", Status: http.StatusOK, Connected: true, Body: `<html><div id="search"><h3 data-ved="0">Search results</h3></div></html>`}
	if got := classify(rule, map[string]stepResult{"search": result}); got != OutcomeAvailable {
		t.Fatalf("structured search response=%q, want available", got)
	}
	result.Header = http.Header{"Location": []string{"/sorry/index?continue=/search"}}

	if got := classify(rule, map[string]stepResult{"search": result}); got != OutcomeCaptcha {
		t.Fatalf("search challenge redirect=%q, want captcha", got)
	}
}

func TestClaudeLoginShellWithGenericLoaderDataIsAvailable(t *testing.T) {
	rule := builtinRuleForTest(t, "claude")
	for _, body := range []string{
		`<html><title>Claude</title><script>window.__remixContext={"state":{"loaderData":{"root":{"user":null}}}}</script><h1>Sign in</h1></html>`,
	} {
		result := stepResult{ID: "bootstrap", Status: http.StatusOK, Connected: true, Body: body}
		if got := classify(rule, map[string]stepResult{"bootstrap": result}); got != OutcomeAvailable {
			t.Fatalf("login shell=%q, want available (body %s)", got, body)
		}
	}
}

func TestYoutubePremiumLoginShellDoesNotRequireAdFreeEntitlement(t *testing.T) {
	rule := builtinRuleForTest(t, "youtube_premium")
	result := stepResult{ID: "premium", Status: http.StatusOK, Connected: true, Body: `<html><ytd-app><script>ytcfg.set({"GL":"JP"})</script><main><h1>Sign in</h1></main></ytd-app></html>`}
	if got := classify(rule, map[string]stepResult{"premium": result}); got != OutcomeAvailable {
		t.Fatalf("anonymous login shell=%q, want available", got)
	}
}

// TestBuiltinUnlockReachabilityContract treats a successful anonymous response
// from each target service as reachability. These are rule fixtures, not live
// captures or calibration evidence.
func TestBuiltinUnlockReachabilityContract(t *testing.T) {
	cases := []struct {
		name  string
		rule  string
		steps map[string]stepResult
	}{
		{"chatgpt homepage", "chatgpt", map[string]stepResult{"original": response("original", 200, `<html><title>ChatGPT</title><main><a href="https://auth.openai.com">Sign in</a></main></html>`)}},
		{"claude anonymous login", "claude", map[string]stepResult{"bootstrap": response("bootstrap", 200, `<html><title>Claude</title><script>window.__remixContext={"state":{"loaderData":{"root":{"user":null}}}}</script><h1>Sign in</h1></html>`)}},
		{"gemini", "gemini", map[string]stepResult{"home": response("home", 200, `<html><script>window.WIZ_global_data={}</script><main>Gemini</main></html>`)}},
		{"google search", "google_captcha", map[string]stepResult{"search": response("search", 200, `<html><div id="rso"><div class="MjjYud">Search results</div></div><div id="search"><h3 data-ved="0">result</h3></div></html>`)}},
		{"netflix both title routes", "netflix", map[string]stepResult{"original": response("original", 200, `<html><title>Watch Dark | Netflix</title><div data-uia="title-info">Watch Dark</div></html>`), "licensed": response("licensed", 200, `<html><title>Breaking Bad | Netflix</title><div data-uia="title-info">Watch Breaking Bad</div></html>`)}},
		{"tiktok without region metadata", "tiktok", map[string]stepResult{"home": response("home", 200, `<html><script id="__UNIVERSAL_DATA_FOR_REHYDRATION__">{"SIGI_STATE":{}}</script><main>For You</main></html>`)}},
		{"youtube", "youtube_premium", map[string]stepResult{"premium": response("premium", 200, `<html><ytd-app><script>ytcfg.set({"GL":"JP"})</script><h1>Sign in</h1></ytd-app></html>`)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classify(builtinRuleForTest(t, tc.rule), tc.steps); got != OutcomeAvailable {
				t.Fatalf("outcome = %q, want %q for an anonymous successful response", got, OutcomeAvailable)
			}
		})
	}
}

func TestBuiltinUnlockNonSuccessContract(t *testing.T) {
	cases := []struct {
		name  string
		rule  string
		steps map[string]stepResult
		want  string
	}{
		{"chatgpt challenge 200", "chatgpt", map[string]stepResult{"probe": response("probe", 200, `{"cf_details":"Request is not allowed", "type": "dc"}`)}, OutcomeBlocked},
		{"chatgpt challenge JSON tolerates whitespace without web shell", "chatgpt", map[string]stepResult{"probe": response("probe", 200, `{"cf_details":"Request is not allowed", "type":  "dc"}`), "original": response("original", 200, `<html><title>Error</title></html>`)}, OutcomeBlocked},
		{"chatgpt unsupported country without web shell", "chatgpt", map[string]stepResult{"probe": response("probe", 200, `unsupported_country`), "original": response("original", 200, `<html><title>Error</title></html>`)}, OutcomeBlocked},
		{"chatgpt legacy VPN marker without web shell", "chatgpt", map[string]stepResult{"probe": response("probe", 200, `VPN`), "original": response("original", 200, `<html><title>Error</title></html>`)}, OutcomeCaptcha},
		{"chatgpt challenge-platform without web shell", "chatgpt", map[string]stepResult{"probe": response("probe", 200, `<script src="/cdn-cgi/challenge-platform/chl_page"></script>`), "original": response("original", 200, `<html><title>Error</title></html>`)}, OutcomeCaptcha},
		{"chatgpt probe transport failure", "chatgpt", map[string]stepResult{"probe": {ID: "probe", ErrKind: "timeout"}, "original": {ID: "original", ErrKind: "timeout"}}, OutcomeError},
		{"claude challenge 200", "claude", map[string]stepResult{"bootstrap": response("bootstrap", 200, `<script src="/cdn-cgi/challenge-platform/chl_page"></script>`)}, OutcomeCaptcha},
		{"claude denial", "claude", map[string]stepResult{"bootstrap": response("bootstrap", 403, `denied`)}, OutcomeCaptcha},
		{"claude transport failure", "claude", map[string]stepResult{"bootstrap": {ID: "bootstrap", ErrKind: "timeout"}}, OutcomeError},
		{"gemini challenge 200", "gemini", map[string]stepResult{"home": response("home", 200, `<script src="/cdn-cgi/challenge-platform/chl_page"></script>`)}, OutcomeCaptcha},
		{"gemini denial", "gemini", map[string]stepResult{"home": response("home", 403, `denied`)}, OutcomeBlocked},
		{"gemini region denial 200", "gemini", map[string]stepResult{"home": response("home", 200, `not available in your region`)}, OutcomeRegionLimited},
		{"gemini rate limit", "gemini", map[string]stepResult{"home": response("home", 429, `slow down`)}, OutcomeCaptcha},
		{"gemini transport failure", "gemini", map[string]stepResult{"home": {ID: "home", ErrKind: "timeout"}}, OutcomeError},
		{"google challenge terms without rejection context", "google_captcha", map[string]stepResult{"search": response("search", 200, `<html>/sorry/ unusual traffic g-recaptcha</html>`)}, OutcomeUnknown},
		{"google rate limit", "google_captcha", map[string]stepResult{"search": response("search", 429, `slow down`)}, OutcomeCaptcha},
		{"google sorry redirect", "google_captcha", map[string]stepResult{"search": {ID: "search", Status: 302, Connected: true, Header: http.Header{"Location": []string{"/sorry/index"}}}}, OutcomeCaptcha},
		{"google transport failure", "google_captcha", map[string]stepResult{"search": {ID: "search", ErrKind: "timeout"}}, OutcomeError},
		{"netflix challenge 200", "netflix", map[string]stepResult{
			"original": response("original", 200, `<script src="/cdn-cgi/challenge-platform/chl_page"></script>`),
			"licensed": response("licensed", 200, `<main>Title details</main>`),
		}, OutcomeCaptcha},
		{"netflix challenge token 200", "netflix", map[string]stepResult{
			"original": response("original", 200, `<script>g-recaptcha</script>`),
			"licensed": response("licensed", 200, `<main>Title details</main>`),
		}, OutcomeCaptcha},
		{"netflix original failure despite licensed success", "netflix", map[string]stepResult{
			"original": {ID: "original", ErrKind: "timeout"},
			"licensed": response("licensed", 200, `<main>Title details</main>`),
		}, OutcomeError},
		{"netflix original denial", "netflix", map[string]stepResult{
			"original": response("original", 403, `denied`),
			"licensed": response("licensed", 200, `<main>Title details</main>`),
		}, OutcomeBlocked},
		{"netflix licensed denial", "netflix", map[string]stepResult{
			"original": response("original", 200, `<main>Title details</main>`),
			"licensed": response("licensed", 403, `denied`),
		}, OutcomeRegionLimited},
		{"netflix licensed transport failure", "netflix", map[string]stepResult{
			"original": response("original", 200, `<main>Title details</main>`),
			"licensed": {ID: "licensed", ErrKind: "timeout"},
		}, OutcomeError},
		{"tiktok challenge 200", "tiktok", map[string]stepResult{"home": response("home", 200, `<p id="wci" class="_wafchallengeid"></p><script>SlardarWAF</script>`)}, OutcomeCaptcha},
		{"tiktok denial", "tiktok", map[string]stepResult{"home": response("home", 403, `denied`)}, OutcomeBlocked},
		{"tiktok rate limit", "tiktok", map[string]stepResult{"home": response("home", 429, `slow down`)}, OutcomeCaptcha},
		{"tiktok transport failure", "tiktok", map[string]stepResult{"home": {ID: "home", ErrKind: "timeout"}}, OutcomeError},
		{"youtube challenge 200", "youtube_premium", map[string]stepResult{"premium": response("premium", 200, `<script src="/cdn-cgi/challenge-platform/chl_page"></script>`)}, OutcomeCaptcha},
		{"youtube country denial 200", "youtube_premium", map[string]stepResult{"premium": response("premium", 200, `Premium is not available in your country`)}, OutcomeRegionLimited},
		{"youtube denial", "youtube_premium", map[string]stepResult{"premium": response("premium", 403, `denied`)}, OutcomeBlocked},
		{"youtube rate limit", "youtube_premium", map[string]stepResult{"premium": response("premium", 429, `slow down`)}, OutcomeBlocked},
		{"youtube transport failure", "youtube_premium", map[string]stepResult{"premium": {ID: "premium", ErrKind: "timeout"}}, OutcomeError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classify(builtinRuleForTest(t, tc.rule), tc.steps); got != tc.want {
				t.Fatalf("outcome = %q, want %q for response %+v", got, tc.want, tc.steps)
			}
		})
	}
}

func TestBuiltinUnlockReachabilityRejectsEmptyAndErrorPages(t *testing.T) {
	cases := []struct {
		name  string
		rule  string
		steps map[string]stepResult
	}{
		{"chatgpt empty response", "chatgpt", map[string]stepResult{"original": response("original", 200, ""), "probe": response("probe", 200, "application/json model")}},
		{"chatgpt generic page despite mobile success", "chatgpt", map[string]stepResult{"original": response("original", 200, `<html><title>Error</title></html>`), "probe": response("probe", 200, "application/json model")}},
		{"claude empty response", "claude", map[string]stepResult{"bootstrap": response("bootstrap", 200, "")}},
		{"claude generic access-denied page", "claude", map[string]stepResult{"bootstrap": response("bootstrap", 200, `<html><title>Access denied</title><body>Access denied</body></html>`)}},
		{"gemini empty response", "gemini", map[string]stepResult{"home": response("home", 200, "")}},
		{"gemini generic error page", "gemini", map[string]stepResult{"home": response("home", 200, `<html><title>Error</title><body>Internal server error</body></html>`)}},
		{"gemini branded unavailable page", "gemini", map[string]stepResult{"home": response("home", 200, `<html><title>Gemini</title><main>Service is unavailable</main></html>`)}},
		{"google empty response", "google_captcha", map[string]stepResult{"search": response("search", 200, "")}},
		{"google generic error page", "google_captcha", map[string]stepResult{"search": response("search", 200, `<html><title>Not found</title><body>Search unavailable</body></html>`)}},
		{"netflix empty final title response", "netflix", map[string]stepResult{
			"original": response("original", 200, ""), "licensed": response("licensed", 200, ""),
		}},
		{"netflix redirected error page", "netflix", map[string]stepResult{
			"original": {ID: "original", Status: 302, Connected: true, Header: http.Header{"Location": []string{"/error"}}},
			"licensed": {ID: "licensed", Status: 302, Connected: true, Header: http.Header{"Location": []string{"/error"}}},
		}},
		{"netflix redirect and licensed 200 error", "netflix", map[string]stepResult{
			"original": {ID: "original", Status: 302, Connected: true, Header: http.Header{"Location": []string{"https://www.netflix.com/jp-en/title/80100172"}}},
			"licensed": response("licensed", 200, `<html><title>Error</title></html>`),
		}},
		{"netflix generic title strings", "netflix", map[string]stepResult{
			"original": response("original", 200, `<html><h1>Watch now</h1><p>Netflix error</p></html>`),
			"licensed": response("licensed", 200, `<html><h1>Watch now</h1><p>Netflix error</p></html>`),
		}},
		{"netflix followed redirect error page", "netflix", map[string]stepResult{
			"original": response("original", 200, `<html><title>Error</title><body>Something went wrong</body></html>`),
			"licensed": response("licensed", 200, `<html><title>Error</title><body>Something went wrong</body></html>`),
		}},
		{"tiktok empty response", "tiktok", map[string]stepResult{"home": response("home", 200, "")}},
		{"tiktok generic access-denied page", "tiktok", map[string]stepResult{"home": response("home", 200, `<html><title>Access denied</title></html>`)}},
		{"youtube empty and feature-page response", "youtube_premium", map[string]stepResult{"premium": response("premium", 200, "")}},
		{"youtube generic error page", "youtube_premium", map[string]stepResult{"premium": response("premium", 200, `<html><title>Error</title><body>Service unavailable</body></html>`)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classify(builtinRuleForTest(t, tc.rule), tc.steps); got != OutcomeUnknown {
				t.Fatalf("generic, empty, or failed response was classified available: %+v", tc.steps)
			}
		})
	}
}

// regionFixtureYAML is a minimal valid rule with the region block under test.
func regionFixtureYAML(regionBlock string) []byte {
	return []byte(`id: region_fixture
version: 1
name: Region fixture
category: other
enabled: true
ttl: 1h
timeout: 5s
calibrated: fixture
steps:
  - id: home
    request:
      method: GET
      url: https://example.test/
      follow_redirects: false
outcomes:
  - when: {step: home, status_in: [200]}
    outcome: available
default: unknown
` + regionBlock)
}
