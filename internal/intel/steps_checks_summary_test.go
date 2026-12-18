package intel

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"

	"prism/internal/intel/checks"
)

// summaryChecksOutbound replays HTTP responses over an in-memory connection:
// the real engine runs without a listener or any network access.
type summaryChecksOutbound struct {
	adapter.Outbound
	statuses map[string]int
}

func (o summaryChecksOutbound) DialContext(_ context.Context, _ string, _ M.Socksaddr) (net.Conn, error) {
	client, server := net.Pipe()
	go func() {
		defer server.Close()
		req, err := http.ReadRequest(bufio.NewReader(server))
		if err != nil {
			return
		}
		defer req.Body.Close()
		status := o.statuses[strings.TrimPrefix(req.URL.Path, "/")]
		resp := http.Response{
			StatusCode: status,
			ProtoMajor: 1, ProtoMinor: 1,
			Header:        make(http.Header),
			Body:          io.NopCloser(strings.NewReader("fixture diagnostic")),
			ContentLength: int64(len("fixture diagnostic")),
			Close:         true,
		}
		_ = resp.Write(server)
	}()
	return client, nil
}

func TestChecksStepSummaryOnlyIncludesAvailableServices(t *testing.T) {
	for _, includeAvailable := range []bool{true, false} {
		name := "mixed"
		if !includeAvailable {
			name = "none_available"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			st := openIntelStore(t)
			const nodeHash = "summary-checks-node"
			const jobID = "summary-checks-job"
			seedNodeEgress(t, st, nodeHash, e2eEgressIP)
			// Empty selection is the production contract for every enabled rule.
			checksRequest(t, st, jobID, nodeHash, "")
			if _, err := st.DB().ExecContext(ctx, `UPDATE jobs SET request_json = ? WHERE id = ?`,
				`{"kind":"checks","checks":[]}`, jobID); err != nil {
				t.Fatalf("select all rules: %v", err)
			}

			statuses := map[string]int{
				"available": 200, "blocked": 403, "region_limited": 451,
				"captcha": 429, "error": 500, "unknown": 204,
			}
			if !includeAvailable {
				delete(statuses, checks.OutcomeAvailable)
			}
			fsys := fstest.MapFS{}
			for outcome := range statuses {
				id := "access_" + outcome
				rule := fmt.Sprintf(`id: %s
version: 1
name: Summary fixture
category: other
enabled: true
ttl: 2h
timeout: 2s
steps:
  - id: home
    request:
      method: GET
      url: http://fixture.invalid/%s
outcomes:
  - when: {step: home, status_in: [200]}
    outcome: available
  - when: {step: home, status_in: [403]}
    outcome: blocked
  - when: {step: home, status_in: [451]}
    outcome: region_limited
  - when: {step: home, status_in: [429]}
    outcome: captcha
  - when: {step: home, status_in: [500]}
    outcome: error
default: unknown
`, id, outcome)
				fsys["builtin/"+id+".yaml"] = &fstest.MapFile{Data: []byte(rule)}
			}
			engine := checks.NewEngine(checks.Options{BuiltinFS: fsys, Logf: t.Logf})
			if errs := engine.LoadErrors(); len(errs) != 0 {
				t.Fatalf("load fixture rules: %v", errs)
			}
			handlers := NewStepHandlers(StepOptions{
				Store: st, Checks: engine, Logf: t.Logf,
				Outbound: func(string) (adapter.Outbound, bool) {
					return summaryChecksOutbound{statuses: statuses}, true
				},
			})
			result := handlers.Checks(ctx, jobID, nodeHash)
			if result.ErrorCode != "" || result.DeferUntilNs != 0 || result.Skip {
				t.Fatalf("executed checks must finish normally: %+v", result)
			}

			// Filtering the job summary must not discard or rewrite diagnostics.
			rows, err := st.ListNodeChecks(ctx, nodeHash)
			if err != nil || len(rows) != len(statuses) {
				t.Fatalf("stored diagnostics = %d, want %d; err=%v", len(rows), len(statuses), err)
			}
			for _, row := range rows {
				want := strings.TrimPrefix(row.CheckID, "access_")
				if row.Outcome != want || row.EgressIP != e2eEgressIP || row.CheckVersion != 1 ||
					row.DetailJSON == "{}" || row.ValidUntilNs <= row.ObservedAtNs {
					t.Errorf("diagnostic changed for %s: %+v", row.CheckID, row)
				}
			}
			if got := result.Summary["checks_stored"]; got != len(statuses) {
				t.Errorf("checks_stored = %v, want %d diagnostics", got, len(statuses))
			}
			want := map[string]any{}
			if includeAvailable {
				want["access_available"] = checks.OutcomeAvailable
			}
			if got := result.Summary["checks"]; !reflect.DeepEqual(got, want) {
				t.Errorf("job checks summary = %v, want accessible services only: %v", got, want)
			}
		})
	}
}
