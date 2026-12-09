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
	last := c.Equity[len(c.Equity)-1]
	if last.Time != "2026-12-09T10:15:30Z" || !last.Complete || last.NetMinor != c.Desk.NetMinor {
		t.Fatalf("equity must end at the session close and match the desk: %+v vs %d", last, c.Desk.NetMinor)
	}
	for _, p := range c.Equity {
		if !p.Complete {
			t.Fatalf("equity point %s should be complete", p.Time)
		}
	}
}

func TestSeededIncidentIntervalDetail(t *testing.T) {
	c := buildIncident(t)
	dd := c.Desk.Drawdown

	if len(dd.MarketMoves) != 1 {
		t.Fatalf("market moves = %+v", dd.MarketMoves)
	}
	mv := dd.MarketMoves[0]
	if mv.Instrument != "NIFTY-FUT" || mv.PeakTicks != 102 || mv.TroughTicks != 97 || mv.ChangeTicks != -5 {
		t.Fatalf("market move = %+v", mv)
	}

	// At the peak: T-MOM long 2 and T-BRK long 3, both on 102 ticks.
	if len(dd.Exposure) != 2 {
		t.Fatalf("exposure rows = %+v", dd.Exposure)
	}
	if dd.Exposure[0].Trader != "T-BRK" || dd.Exposure[0].NotionalMinor != 3*102*1000 {
		t.Fatalf("T-BRK exposure = %+v", dd.Exposure[0])
	}
	if dd.Exposure[1].Trader != "T-MOM" || dd.Exposure[1].NotionalMinor != 2*102*1000 {
		t.Fatalf("T-MOM exposure = %+v", dd.Exposure[1])
	}
	if len(dd.ExposureByUnderlying) != 1 {
		t.Fatalf("underlying exposure = %+v", dd.ExposureByUnderlying)
	}
	u := dd.ExposureByUnderlying[0]
	if u.Underlying != "NIFTY" || u.NetNotionalMinor != 5*102*1000 || u.GrossNotionalMinor != u.NetNotionalMinor {
		t.Fatalf("NIFTY exposure = %+v", u)
	}

	// T-REV is flat again at the trough; the remaining long 5 is repriced
	// from 102 to 97, so signed exposure falls by 5×5 ticks.
	if len(dd.ExposureChange) != 1 || dd.ExposureChange[0].Underlying != "NIFTY" || dd.ExposureChange[0].NetNotionalMinor != -25000 ||
		dd.ExposureChange[0].GrossNotionalMinor != -25000 {
		t.Fatalf("exposure change = %+v", dd.ExposureChange)
	}

	// T-REV enters and exits inside the interval; nobody else trades.
	if len(dd.IntervalFills) != 2 {
		t.Fatalf("interval fills = %+v", dd.IntervalFills)
	}
	if f := dd.IntervalFills[0]; f.Trader != "T-REV" || f.Side != "BUY" || f.PriceTicks != 102 {
		t.Fatalf("first interval fill = %+v", f)
	}
	if f := dd.IntervalFills[1]; f.Trader != "T-REV" || f.Side != "SELL" || f.PriceTicks != 97 {
		t.Fatalf("second interval fill = %+v", f)
	}
	// meanrev entered after the peak; the participant list must still show it.
	var meanrev *Participant
	for i := range dd.StrategyParticipants {
		if dd.StrategyParticipants[i].Name == "meanrev" {
			meanrev = &dd.StrategyParticipants[i]
		}
	}
	if meanrev == nil || meanrev.HeldAtPeak || meanrev.Fills != 2 || meanrev.ChangeMinor != -5200 {
		t.Fatalf("meanrev participant = %+v", meanrev)
	}
	if dd.IntervalFeesMinor != 200 {
		t.Fatalf("interval fees = %d", dd.IntervalFeesMinor)
	}
}
