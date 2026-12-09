package report

import (
	"path/filepath"
	"testing"

	"github.com/testsabirweb/DeskTape/internal/dataset"
)

const incident = "../../testdata/fixtures/incident_three_traders/dataset.json"

func buildIncident(t *testing.T) *Close {
	t.Helper()
	ds, err := dataset.Load(filepath.FromSlash(incident))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Build(ds)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// The seeded incident: three traders on different strategies lose together
// while long the same underlying between 10:00 and 10:12. A fourth trader
// loses earlier on a flat book during the drawdown and must be ruled out.
func TestSeededIncidentDrawdown(t *testing.T) {
	c := buildIncident(t)
	if c.Desk.NetMinor != -17900 {
		t.Fatalf("desk net = %d, want -17900", c.Desk.NetMinor)
	}
	dd := c.Desk.Drawdown
	if dd == nil {
		t.Fatal("expected a drawdown")
	}
	if dd.AmountMinor != 30200 {
		t.Fatalf("drawdown = %d, want 30200", dd.AmountMinor)
	}
	if dd.PeakTime != "2026-12-09T10:00:00Z" || dd.TroughTime != "2026-12-09T10:12:00Z" {
		t.Fatalf("interval = %s → %s", dd.PeakTime, dd.TroughTime)
	}
	if !dd.Complete {
		t.Fatal("drawdown interval has full book coverage and must be complete")
	}
}

func TestSeededIncidentContributors(t *testing.T) {
	c := buildIncident(t)
	dd := c.Desk.Drawdown
	want := []struct {
		name   string
		change int64
	}{
		{"T-BRK", -15000},
		{"T-MOM", -10000},
		{"T-REV", -5200},
		{"T-CHURN", 0},
	}
	if len(dd.ByTrader) != len(want) {
		t.Fatalf("traders = %+v", dd.ByTrader)
	}
	for i, w := range want {
		if dd.ByTrader[i].Name != w.name || dd.ByTrader[i].ChangeMinor != w.change {
			t.Fatalf("contributor %d = %+v, want %s %d", i, dd.ByTrader[i], w.name, w.change)
		}
	}
	// The fourth trader lost ₹12 earlier and was flat through the drawdown.
	if dd.ByTrader[len(dd.ByTrader)-1].Name != "T-CHURN" || dd.ByTrader[len(dd.ByTrader)-1].ChangeMinor != 0 {
		t.Fatal("T-CHURN must be excluded from the drawdown contributors")
	}
	if len(dd.ByInstrument) != 1 || dd.ByInstrument[0].Name != "NIFTY-FUT" || dd.ByInstrument[0].ChangeMinor != -30200 {
		t.Fatalf("instruments = %+v", dd.ByInstrument)
	}
	// All three losing traders held the shared underlying under distinct
	// strategies. T-MOM and T-BRK were still long at the close; T-REV sold
	// at the trough.
	strategies := map[string]bool{}
	for _, name := range []string{"T-MOM", "T-REV", "T-BRK"} {
		tr := trader(t, c, name)
		pos := tr.Positions[0]
		if pos.Instrument != "NIFTY-FUT" || pos.Strategy == "" {
			t.Fatalf("%s should trade its own strategy on the shared instrument: %+v", name, pos)
		}
		if strategies[pos.Strategy] {
			t.Fatalf("strategy %s is not distinct", pos.Strategy)
		}
		strategies[pos.Strategy] = true
	}
	for _, name := range []string{"T-MOM", "T-BRK"} {
		if pos := trader(t, c, name).Positions[0]; pos.OpenQty <= 0 {
			t.Fatalf("%s should still be long at the close: %+v", name, pos)
		}
	}
}

func TestSeededIncidentFourthTraderTiming(t *testing.T) {
	c := buildIncident(t)
	tr := trader(t, c, "T-CHURN")
	if tr.NetMinor != -1200 || !tr.Complete {
		t.Fatalf("T-CHURN: %+v", tr)
	}
	if len(tr.Positions[0].Episodes) != 1 {
		t.Fatalf("T-CHURN should have one closed episode: %+v", tr.Positions[0].Episodes)
	}
	ep := tr.Positions[0].Episodes[0]
	if ep.EndTime != "2026-12-09T09:40:00Z" {
		t.Fatalf("T-CHURN closed at %s, before the drawdown began", ep.EndTime)
	}
	if tr.Positions[0].OpenQty != 0 {
		t.Fatal("T-CHURN must be flat at the close of the drawdown")
	}
}

func TestSeededIncidentEquityCurve(t *testing.T) {
	c := buildIncident(t)
	if len(c.Equity) == 0 {
		t.Fatal("expected an equity curve")
	}
	var peak, trough EquityPoint
	for _, p := range c.Equity {
		if p.NetMinor > peak.NetMinor {
			peak = p
		}
		if p.NetMinor < trough.NetMinor {
			trough = p
		}
	}
	if peak.Time != "2026-12-09T10:00:00Z" || peak.NetMinor != 7300 {
		t.Fatalf("peak = %+v", peak)
	}
	if trough.Time != "2026-12-09T10:12:00Z" || trough.NetMinor != -22900 {
		t.Fatalf("trough = %+v", trough)
	}
	for _, p := range c.Equity {
		if !p.Complete {
			t.Fatalf("equity point %s should be complete", p.Time)
		}
	}
}
