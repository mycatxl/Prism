package checks

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sagernet/sing-box/adapter"
)

func TestNetflixFullRuleRejectsBrandedErrorAtWrongFinalEntry(t *testing.T) {
	rule := builtinRuleForTest(t, "netflix")
	errorBody := `<html><title>Watch Dark | Netflix</title><div data-uia="title-info">Dark</div><main>Service unavailable</main></html>`
	result := runNetflixRedirectFixture(t, rule, netflixRedirectScenario{
		originalFinalURL: "https://www.netflix.com/login",
		licensedFinalURL: "https://www.netflix.com/jp-en/title/70143836",
		originalBody:     errorBody,
	})
	if result.Outcome == OutcomeAvailable {
		t.Fatalf("Netflix full rule accepted a branded error response at /login: %+v", result)
	}
}

func TestNetflixFullRuleRejectsBrandedServiceErrorsWithExpectedTitleContent(t *testing.T) {
	rule := builtinRuleForTest(t, "netflix")
	validOriginal := "https://www.netflix.com/jp-en/title/80100172"
	validLicensed := "https://www.netflix.com/jp-en/title/70143836"
	brandedError := `<html><title>Watch Dark | Netflix</title><div data-uia="title-info">Dark</div><main>Service unavailable</main></html>`
	brandedLicensedError := `<html><title>Watch Breaking Bad | Netflix</title><div data-uia="title-info">Breaking Bad</div><main>Service unavailable</main></html>`
	for _, tc := range []struct {
		name         string
		originalBody string
		licensedBody string
	}{
		{name: "original title", originalBody: brandedError},
		{name: "licensed title", licensedBody: brandedLicensedError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := runNetflixRedirectFixture(t, rule, netflixRedirectScenario{
				originalFinalURL: validOriginal, licensedFinalURL: validLicensed,
				originalBody: tc.originalBody, licensedBody: tc.licensedBody,
			})
			if result.Outcome == OutcomeAvailable {
				t.Fatalf("Netflix accepted a branded service error with the expected title identity: %+v", result)
			}
		})
	}
}

func TestNetflixLicensedChallengeOverridesRetainedServiceMarkup(t *testing.T) {
	rule := builtinRuleForTest(t, "netflix")
	steps := map[string]stepResult{
		"original": response("original", http.StatusOK, `<html><title>Watch Dark | Netflix</title><div data-uia="title-info">Dark</div></html>`),
		"licensed": response("licensed", http.StatusOK, `<html><title>Breaking Bad | Netflix</title><div data-uia="title-info">Breaking Bad</div><script src="/cdn-cgi/challenge-platform/chl_page"></script></html>`),
	}
	if got := classify(rule, steps); got != OutcomeCaptcha {
		t.Fatalf("licensed challenge retaining Netflix markup outcome=%q, want %q", got, OutcomeCaptcha)
	}
}

func TestNetflixFullRuleRejectsRedirectChainBeyondRequestBudget(t *testing.T) {
	rule := builtinRuleForTest(t, "netflix")
	var requests atomic.Int32
	result := runNetflixRedirectFixture(t, rule, netflixRedirectScenario{
		originalLongRedirects: true,
		originalHopRequests:   &requests,
		licensedFinalURL:      "https://www.netflix.com/jp-en/title/70143836",
	})
	if result.Outcome == OutcomeAvailable {
		t.Fatalf("Netflix full rule accepted an over-budget redirect chain: %+v", result)
	}
	if got := requests.Load(); got != maxHTTPRequestsPerStep {
		t.Fatalf("over-budget original route made %d requests, want exactly %d", got, maxHTTPRequestsPerStep)
	}
	original, ok := result.Detail["original"].(stepDetailValue)
	if !ok || original.Error == "" {
		t.Fatalf("over-budget original route did not fail at redirect handling: detail=%+v", result.Detail["original"])
	}
	licensed, ok := result.Detail["licensed"].(stepDetailValue)
	if !ok || licensed.Status != http.StatusOK {
		t.Fatalf("licensed title route did not reach its normal final response: detail=%+v", result.Detail["licensed"])
	}
}

func TestRedirectBudgetAllowsNineFollowupsAndRejectsTheTenth(t *testing.T) {
	for _, tc := range []struct {
		name         string
		redirects    int
		wantStatus   int
		wantErr      bool
		wantRequests int32
	}{
		{name: "nine followups succeed", redirects: 9, wantStatus: http.StatusOK, wantRequests: 10},
		{name: "tenth followup is refused", redirects: 10, wantErr: true, wantRequests: 10},
		{name: "non-cyclic long chain is bounded", redirects: 14, wantErr: true, wantRequests: 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				index, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/hop/"))
				if err != nil {
					http.Error(w, "bad hop", http.StatusBadRequest)
					return
				}
				if index < tc.redirects {
					http.Redirect(w, r, fmt.Sprintf("/hop/%d", index+1), http.StatusFound)
					return
				}
				_, _ = w.Write([]byte("ready"))
			}))
			defer server.Close()
			engine := NewEngine(Options{BuiltinFS: minimalEngineFS()})
			result := engine.executeRequest(context.Background(), Step{ID: "home", Request: &Request{URL: server.URL + "/hop/0", FollowRedirects: true}}, &testOutbound{})
			if gotErr := result.ErrKind != "" || result.Unavailable != ""; gotErr != tc.wantErr {
				t.Fatalf("redirect chain error=%v result=%+v, want error=%v", gotErr, result, tc.wantErr)
			}
			if !tc.wantErr && result.Status != tc.wantStatus {
				t.Fatalf("final status=%d, want %d", result.Status, tc.wantStatus)
			}
			if got := hits.Load(); got != tc.wantRequests {
				t.Fatalf("redirect chain requests=%d, want %d", got, tc.wantRequests)
			}
		})
	}
}

func TestNetflixTwoTitleRedirectChainRequiresExpectedFinalServicePages(t *testing.T) {
	validOriginal := "https://www.netflix.com/jp-en/title/80100172"
	validLicensed := "https://www.netflix.com/jp-en/title/70143836"
	for _, tc := range []struct {
		name         string
		originalURL  string
		licensedURL  string
		originalBody string
		licensedBody string
		want         string
		wantRegion   string
	}{
		{name: "both normal anonymous title routes", originalURL: validOriginal, licensedURL: validLicensed, want: OutcomeAvailable, wantRegion: "JP"},
		{name: "original redirects off service", originalURL: "https://elsewhere.example/jp-en/title/80100172", licensedURL: validLicensed, want: OutcomeUnknown},
		{name: "original downgrades to http", originalURL: "http://www.netflix.com/jp-en/title/80100172", licensedURL: validLicensed, want: OutcomeUnknown},
		{name: "original redirects to login entry", originalURL: "https://www.netflix.com/login", licensedURL: validLicensed, want: OutcomeUnknown},
		{name: "original redirects to error entry", originalURL: "https://www.netflix.com/error", licensedURL: validLicensed, want: OutcomeUnknown},
		{name: "original redirects to wrong title id", originalURL: "https://www.netflix.com/jp-en/title/70143836", licensedURL: validLicensed, want: OutcomeUnknown},
		{name: "original branded service error shell", originalURL: validOriginal, licensedURL: validLicensed, originalBody: `<html><title>Watch Dark | Netflix</title><div data-uia="title-info">Unavailable</div><main>Service unavailable</main></html>`, want: OutcomeUnknown},
		{name: "licensed branded service error shell", originalURL: validOriginal, licensedURL: validLicensed, licensedBody: `<html><title>Watch Breaking Bad | Netflix</title><div data-uia="title-info">Unavailable</div><main>Service unavailable</main></html>`, want: OutcomeUnknown},
		{name: "original challenge with branded content", originalURL: validOriginal, licensedURL: validLicensed, originalBody: `<html><title>Watch Dark | Netflix</title><div data-uia="title-info">Dark</div><script>challenge-platform</script></html>`, want: OutcomeCaptcha},
		{name: "licensed challenge with branded content", originalURL: validOriginal, licensedURL: validLicensed, licensedBody: `<html><title>Watch Breaking Bad | Netflix</title><div data-uia="title-info">Breaking Bad</div><script>g-recaptcha</script></html>`, want: OutcomeCaptcha},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule := builtinRuleForTest(t, "netflix")
			result := runNetflixRedirectFixture(t, rule, netflixRedirectScenario{
				originalFinalURL: tc.originalURL, licensedFinalURL: tc.licensedURL,
				originalBody: tc.originalBody, licensedBody: tc.licensedBody,
			})
			if result.Outcome != tc.want {
				t.Fatalf("full Netflix two-title outcome=%q want %q; detail=%+v", result.Outcome, tc.want, result.Detail)
			}
			if tc.wantRegion != "" && result.Region != tc.wantRegion {
				t.Fatalf("full Netflix title region=%q, want %q", result.Region, tc.wantRegion)
			}
		})
	}
}

type netflixRedirectScenario struct {
	originalFinalURL      string
	licensedFinalURL      string
	originalBody          string
	licensedBody          string
	originalLongRedirects bool
	originalHopRequests   *atomic.Int32
}

func runNetflixRedirectFixture(t *testing.T, rule *Rule, scenario netflixRedirectScenario) Result {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/hop/") {
			if scenario.originalHopRequests != nil {
				scenario.originalHopRequests.Add(1)
			}
			index, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/hop/"))
			if index < 9 {
				http.Redirect(w, r, fmt.Sprintf("/hop/%d", index+1), http.StatusFound)
				return
			}
			http.Redirect(w, r, "/jp-en/title/80100172", http.StatusFound)
			return
		}
		switch r.URL.Path {
		case "/title/80100172":
			if scenario.originalLongRedirects {
				if scenario.originalHopRequests != nil {
					scenario.originalHopRequests.Add(1)
				}
				http.Redirect(w, r, "/hop/0", http.StatusFound)
			} else {
				http.Redirect(w, r, scenario.originalFinalURL, http.StatusFound)
			}
		case "/title/70143836":
			http.Redirect(w, r, scenario.licensedFinalURL, http.StatusFound)
		case "/jp-en/title/80100172":
			writeNetflixFixtureBody(w, scenario.originalBody, `<html><title>Watch Dark | Netflix</title><div data-uia="title-info">Dark</div></html>`)
		case "/jp-en/title/70143836":
			writeNetflixFixtureBody(w, scenario.licensedBody, `<html><title>Watch Breaking Bad | Netflix</title><div data-uia="title-info">Breaking Bad</div></html>`)
		default:
			_, _ = w.Write([]byte(`<html><title>Watch Dark | Netflix</title><div data-uia="title-info">Error entry</div></html>`))
		}
	}))
	defer server.Close()
	base, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	engine := NewEngine(Options{BuiltinFS: minimalEngineFS()})
	engine.clientCreate = func(_ adapter.Outbound) *http.Client {
		return &http.Client{Transport: netflixLocalTransport{base: base}}
	}
	result := engine.runRule(context.Background(), rule, RunRequest{Outbound: &testOutbound{}})
	return result
}

func writeNetflixFixtureBody(w http.ResponseWriter, override, normal string) {
	if override == "" {
		override = normal
	}
	_, _ = w.Write([]byte(override))
}

type netflixLocalTransport struct{ base *url.URL }

func (transport netflixLocalTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	copyRequest := request.Clone(request.Context())
	logicalURL := *request.URL
	targetURL := *transport.base
	targetURL.Path = logicalURL.Path
	targetURL.RawPath = logicalURL.RawPath
	targetURL.RawQuery = logicalURL.RawQuery
	targetURL.Fragment = ""
	copyRequest.URL = &targetURL
	copyRequest.Host = logicalURL.Host
	response, err := http.DefaultTransport.RoundTrip(copyRequest)
	if response != nil {
		response.Request = request
	}
	return response, err
}
