package analyst

import (
	"encoding/json"
	"strings"
	"testing"
)

func runJSON(t *testing.T, name, args string) string {
	t.Helper()
	res, err := Run(name, json.RawMessage(args))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestGetDeskClose(t *testing.T) {
	out := runJSON(t, "get_desk_close", `{"file":"../../testdata/fixtures/two_contract/dataset.json"}`)
	if !strings.Contains(out, `"net_minor":7600`) || !strings.Contains(out, `"reconciled":true`) || !strings.Contains(out, "76.00") {
		t.Fatalf("close tool: %s", out)
	}
}

func TestObservedCloseCarriesSource(t *testing.T) {
	out := runJSON(t, "get_desk_close", `{"file":"../../testdata/fixtures/observed_nse/session.json"}`)
	if !strings.Contains(out, `"source":"Yahoo Finance`) || !strings.Contains(out, `"label":"observed"`) {
		t.Fatalf("observed close tool missing provenance: %s", out)
	}
}

func TestObservedScenarioCarriesSource(t *testing.T) {
	out := runJSON(t, "run_execution_scenario", `{"book":"../../testdata/fixtures/observed_nse/book.json","venue":"NSE","instrument":"NIFTY50","session":"2026-12-09","side":"BUY","qty":75,"at":"2026-12-09T06:00:00Z","delays_ms":[0],"sizes":[[1,1]]}`)
	if !strings.Contains(out, `"source":"Yahoo Finance`) || !strings.Contains(out, "modelled") {
		t.Fatalf("scenario tool missing provenance: %s", out)
	}
}

func TestExplainDrawdown(t *testing.T) {
	out := runJSON(t, "explain_drawdown", `{"file":"../../testdata/fixtures/incident_three_traders/dataset.json"}`)
	for _, want := range []string{"2026-12-09T10:00:00Z", "T-CHURN", `"amount_minor":30200`} {
		if !strings.Contains(out, want) {
			t.Fatalf("drawdown tool missing %q: %s", want, out)
		}
	}
}

func TestRunExecutionScenario(t *testing.T) {
	out := runJSON(t, "run_execution_scenario", `{"book":"../../testdata/fixtures/book_incident/book.json","venue":"NSE","instrument":"NIFTY-FUT","session":"2026-12-09","side":"BUY","qty":5,"at":"2026-12-09T10:10:00Z","delays_ms":[0],"sizes":[[1,1]]}`)
	if !strings.Contains(out, `"fill_value_ticks":506`) {
		t.Fatalf("scenario tool: %s", out)
	}
}

func TestPolicyDeniesCrossDesk(t *testing.T) {
	args := `{"file":"../../testdata/fixtures/two_contract/dataset.json"}`
	if _, err := RunWithPolicy("get_desk_close", json.RawMessage(args), Policy{Firm: "OTHER"}); err == nil || !strings.Contains(err.Error(), "access denied") {
		t.Fatalf("cross-firm query should be denied: %v", err)
	}
	if _, err := RunWithPolicy("get_desk_close", json.RawMessage(args), Policy{Firm: "ACME", Desk: "EQ"}); err != nil {
		t.Fatalf("matching scope should be allowed: %v", err)
	}
}
