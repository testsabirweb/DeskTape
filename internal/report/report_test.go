package report

import (
	"math"
	"strings"
	"testing"

	"github.com/testsabirweb/DeskTape/internal/dataset"
)

// edgeFixture covers overnight inventory, a position flip, a duplicate
// import, a corrected fill, an unknown strategy tag and a missing close
// mark, plus an unrelated complete trader.
const edgeFixture = `{
  "version": "edge-v1",
  "seed": 7,
  "label": "synthetic",
  "currency": "INR",
  "instruments": [
    {"id":"FUT","underlying":"NIFTY","tick_value_minor":1000,"currency":"INR"},
    {"id":"FUT2","underlying":"BANKNIFTY","tick_value_minor":500,"currency":"INR"}
  ],
  "opening": [
    {"lot_id":"L1","trader":"T-A","strategy":"carry","instrument":"FUT","qty":1,"cost_ticks":100,"prior_mark_ticks":103}
  ],
  "capital": [
    {"trader":"T-A","capital_minor":10000000},
    {"trader":"T-B","capital_minor":20000000}
  ],
  "marks": [
    {"instrument":"FUT","mark_ticks":108}
  ],
  "fills": [
    {"source_event_id":"E1","execution_id":"A1","order_id":"O-A1","trader":"T-A","strategy":"carry","instrument":"FUT","side":"SELL","qty":1,"price_ticks":105,"fee_minor":100,"ts":"2026-12-09T09:10:00Z"},
    {"source_event_id":"E2","execution_id":"B1","order_id":"O-B1","trader":"T-B","strategy":"revert","instrument":"FUT","side":"BUY","qty":2,"price_ticks":100,"fee_minor":100,"ts":"2026-12-09T09:11:00Z"},
    {"source_event_id":"E2","execution_id":"B1","order_id":"O-B1","trader":"T-B","strategy":"revert","instrument":"FUT","side":"BUY","qty":2,"price_ticks":100,"fee_minor":100,"ts":"2026-12-09T09:11:00Z"},
    {"source_event_id":"E3","execution_id":"B2","order_id":"O-B2","trader":"T-B","strategy":"revert","instrument":"FUT","side":"SELL","qty":3,"price_ticks":110,"fee_minor":200,"ts":"2026-12-09T09:12:00Z"},
    {"source_event_id":"E4","execution_id":"C1","order_id":"O-C1","trader":"T-C","strategy":"","instrument":"FUT2","side":"BUY","qty":1,"price_ticks":100,"fee_minor":50,"ts":"2026-12-09T09:13:00Z"},
    {"source_event_id":"E5","execution_id":"C2","order_id":"O-C2","trader":"T-C","strategy":"","instrument":"FUT2","side":"BUY","qty":1,"price_ticks":105,"fee_minor":50,"ts":"2026-12-09T09:14:00Z"},
    {"source_event_id":"E6","execution_id":"C3","order_id":"O-C3","trader":"T-C","strategy":"","instrument":"FUT2","side":"BUY","qty":1,"price_ticks":95,"fee_minor":50,"ts":"2026-12-09T09:14:30Z","corrects":"C2"},
    {"source_event_id":"E7","execution_id":"D1","order_id":"O-D1","trader":"T-D","strategy":"late","instrument":"FUT","side":"BUY","qty":1,"price_ticks":100,"fee_minor":0,"ts":"2026-12-09T09:15:00Z"}
  ]
}`

func buildEdge(t *testing.T) *Close {
	t.Helper()
	ds, err := dataset.Decode(strings.NewReader(edgeFixture))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Build(ds)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func trader(t *testing.T, c *Close, name string) Trader {
	t.Helper()
	for _, tr := range c.Traders {
		if tr.Trader == name {
			return tr
		}
	}
	t.Fatalf("trader %s not found", name)
	return Trader{}
}

func TestEdgeDeskTotals(t *testing.T) {
	c := buildEdge(t)
	if c.Desk.Complete {
		t.Fatal("desk must be incomplete because T-C has no mark")
	}
	if !contains(c.Warnings, "cannot be fully valued") {
		t.Fatalf("missing incomplete warning: %v", c.Warnings)
	}
	if c.DuplicateExecutions != 1 || c.Corrections != 1 {
		t.Fatalf("duplicates %d corrections %d", c.DuplicateExecutions, c.Corrections)
	}
	if !contains(c.Warnings, "duplicate execution") || !contains(c.Warnings, "correction") {
		t.Fatalf("missing import warnings: %v", c.Warnings)
	}
	if !contains(c.Warnings, "no strategy tag") {
		t.Fatalf("missing unknown-strategy warning: %v", c.Warnings)
	}
}

func TestOvernightTrader(t *testing.T) {
	tr := trader(t, buildEdge(t), "T-A")
	if !tr.Complete {
		t.Fatal("T-A should be complete")
	}
	// 1 tick already earned yesterday (100→103) is excluded from today's net.
	if tr.RealizedMinor != 5000 || tr.UnrealizedChangeMinor != -3000 || tr.FeesMinor != 100 || tr.NetMinor != 1900 {
		t.Fatalf("T-A totals: %+v", tr)
	}
}

func TestFlipTrader(t *testing.T) {
	tr := trader(t, buildEdge(t), "T-B")
	if tr.RealizedMinor != 20000 || tr.UnrealizedChangeMinor != 2000 || tr.FeesMinor != 300 || tr.NetMinor != 21700 {
		t.Fatalf("T-B totals: %+v", tr)
	}
	pos := tr.Positions[0]
	if len(pos.Episodes) != 1 {
		t.Fatalf("want 1 closed episode (flip splits at zero), got %d", len(pos.Episodes))
	}
	ep := pos.Episodes[0]
	if ep.StartID != "B1" || ep.EndID != "B2" || ep.RealizedMinor != 20000 || ep.NetMinor != 19700 || ep.MaxAbsQty != 2 {
		t.Fatalf("episode: %+v", ep)
	}
	if pos.OpenQty != -1 {
		t.Fatalf("open qty = %d, want -1", pos.OpenQty)
	}
	if tr.BiggestWin == nil || tr.BiggestWin.NetMinor != 19700 {
		t.Fatalf("biggest win: %+v", tr.BiggestWin)
	}
}

func TestCorrectedIncompleteTrader(t *testing.T) {
	tr := trader(t, buildEdge(t), "T-C")
	if tr.Complete || tr.NetMinor != 0 {
		t.Fatalf("T-C must be incomplete with no net: %+v", tr)
	}
	if tr.Positions[0].FeesMinor != 100 || tr.Positions[0].FillCount != 2 {
		t.Fatalf("T-C should apply C1 and the correction C3: %+v", tr.Positions[0])
	}
	if tr.Positions[0].Strategy != dataset.UnknownStrategy {
		t.Fatalf("strategy = %q", tr.Positions[0].Strategy)
	}
	if !contains(tr.Positions[0].Issues, "no close mark") {
		t.Fatalf("issues: %v", tr.Positions[0].Issues)
	}
}

func TestUnrelatedTraderRanks(t *testing.T) {
	c := buildEdge(t)
	order := []string{"T-B", "T-D", "T-A", "T-C"}
	for i, name := range order {
		if c.Traders[i].Trader != name || c.Traders[i].Rank != i+1 {
			t.Fatalf("rank %d = %s (%d), want %s", i+1, c.Traders[i].Trader, c.Traders[i].Rank, name)
		}
	}
	d := trader(t, c, "T-D")
	if d.NetMinor != 8000 || !d.Complete {
		t.Fatalf("T-D: %+v", d)
	}
	// Only T-A and T-B have capital, so only they receive a return rank.
	if tr := trader(t, c, "T-B"); tr.ReturnRank == nil || *tr.ReturnRank != 1 {
		t.Fatalf("T-B return rank: %v", tr.ReturnRank)
	}
	if tr := trader(t, c, "T-A"); tr.ReturnRank == nil || *tr.ReturnRank != 2 {
		t.Fatalf("T-A return rank: %v", tr.ReturnRank)
	}
	if tr := trader(t, c, "T-D"); tr.ReturnRank != nil {
		t.Fatalf("T-D should have no return rank")
	}
}

func TestProfitConcentration(t *testing.T) {
	c := buildEdge(t)
	// Positive episodes: T-A's overnight 4900 and T-B's flip 19700.
	if c.Desk.GrossProfitMinor != 24600 {
		t.Fatalf("gross = %d", c.Desk.GrossProfitMinor)
	}
	if c.Desk.ProfitConcentrationBps == nil || *c.Desk.ProfitConcentrationBps != 8008 {
		t.Fatalf("concentration = %v", c.Desk.ProfitConcentrationBps)
	}
	if c.Desk.LargestEpisode == nil || c.Desk.LargestEpisode.StartID != "B1" {
		t.Fatalf("largest episode: %+v", c.Desk.LargestEpisode)
	}
}

func TestReconciliationInvariant(t *testing.T) {
	c := buildEdge(t)
	if !c.Reconciled {
		t.Fatal("report should reconcile")
	}
	var net int64
	for _, tr := range c.Traders {
		net += tr.NetMinor
	}
	if net != c.Desk.NetMinor {
		t.Fatalf("desk net %d differs from trader sum %d", c.Desk.NetMinor, net)
	}
}

func TestFormatMoney(t *testing.T) {
	cases := []struct {
		minor int64
		cur   string
		want  string
	}{
		{7600, "INR", "₹76.00"},
		{-450, "INR", "-₹4.50"},
		{100000000, "INR", "₹1,000,000.00"},
		{123456789, "USD", "$1,234,567.89"},
		{500, "CHF", "CHF 5.00"},
		{0, "INR", "₹0.00"},
		{7, "INR", "₹0.07"},
	}
	for _, c := range cases {
		if got := FormatMoney(c.minor, c.cur); got != c.want {
			t.Errorf("FormatMoney(%d, %s) = %q, want %q", c.minor, c.cur, got, c.want)
		}
	}
}

func TestRatioBpsRounding(t *testing.T) {
	cases := []struct{ num, den, want int64 }{
		{7600, 100000000, 1},  // 0.76 bps → 1
		{1900, 10000000, 2},   // 1.9 bps → 2
		{-1900, 10000000, -2}, // rounds away from zero
		{0, 5, 0},
	}
	for _, c := range cases {
		got, ok := ratioBps(c.num, c.den)
		if !ok || got != c.want {
			t.Errorf("ratioBps(%d,%d) = %d,%v want %d", c.num, c.den, got, ok, c.want)
		}
	}
	if _, ok := ratioBps(1, 0); ok {
		t.Error("zero denominator should fail")
	}
	if _, ok := ratioBps(math.MaxInt64/2, 1); ok {
		t.Error("overflowing basis-point product should fail")
	}
}

func contains(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func TestCloseCarriesSource(t *testing.T) {
	d, err := dataset.Decode(strings.NewReader(`{"version":"v1","source":"NSE F&O bhavcopy","label":"observed","currency":"INR",
  "instruments":[{"id":"F","tick_value_minor":1000,"currency":"INR"}],"fills":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Build(d)
	if err != nil {
		t.Fatal(err)
	}
	if c.Source != "NSE F&O bhavcopy" {
		t.Fatalf("source = %q", c.Source)
	}
}
