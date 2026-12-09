package ledger

import (
	"math"
	"testing"
)

const inst = "FUT"

var key = Key{Trader: "T1", Strategy: "s", Instrument: inst}

func newLedger(t *testing.T) *Ledger {
	t.Helper()
	// ₹10 per tick per contract = 1000 paise.
	return New(map[string]Instrument{inst: {ID: inst, TickValueMinor: 1000, Currency: "INR"}})
}

func mustApply(t *testing.T, l *Ledger, side Side, qty, px, fee int64, id string) {
	t.Helper()
	if err := l.Apply(Fill{Key: key, Side: side, Qty: qty, PriceTicks: px, FeeMinor: fee, ExecutionID: id}); err != nil {
		t.Fatal(err)
	}
}

func only(t *testing.T, l *Ledger) *Position {
	t.Helper()
	ps := l.Positions()
	if len(ps) != 1 {
		t.Fatalf("want 1 position, got %d", len(ps))
	}
	return ps[0]
}

func TestHandCheckable76(t *testing.T) {
	// Buy 2 @100, sell 1 @105, mark the remaining 1 @103, ₹4 total fees.
	l := newLedger(t)
	mustApply(t, l, Buy, 2, 100, 200, "X1")
	mustApply(t, l, Sell, 1, 105, 200, "X2")
	v := only(t, l).Value(103, true)

	if !v.Complete {
		t.Fatalf("incomplete: %v", v.Issues)
	}
	check(t, "realized", v.RealizedMinor, 5000)
	check(t, "unrealized", v.UnrealizedMinor, 3000)
	check(t, "fees", v.FeesMinor, 400)
	check(t, "net", v.NetMinor, 7600)
	check(t, "open qty", v.OpenQty, 1)
}

func TestReversalSplitsAtZero(t *testing.T) {
	l := newLedger(t)
	mustApply(t, l, Buy, 1, 100, 0, "X1")
	mustApply(t, l, Sell, 3, 110, 0, "X2") // close 1 long, open 2 short @110
	p := only(t, l)
	check(t, "realized", p.RealizedMinor, 10*1*1000)
	check(t, "open qty", p.OpenQty(), -2)
	if p.Lots[0].PriceTicks != 110 {
		t.Fatalf("short lot should open at 110, got %d", p.Lots[0].PriceTicks)
	}
	v := p.Value(108, true) // short 2 from 110, mark 108 => +2 ticks each
	check(t, "unrealized", v.UnrealizedMinor, 2*2*1000)
}

func TestFIFOOrder(t *testing.T) {
	l := newLedger(t)
	mustApply(t, l, Buy, 1, 100, 0, "X1")
	mustApply(t, l, Buy, 1, 120, 0, "X2")
	mustApply(t, l, Sell, 1, 110, 0, "X3") // closes the @100 lot first
	p := only(t, l)
	check(t, "realized", p.RealizedMinor, 10*1000)
	if p.Lots[0].Source != "X2" {
		t.Fatalf("remaining lot should be X2, got %s", p.Lots[0].Source)
	}
}

func TestShortCover(t *testing.T) {
	l := newLedger(t)
	mustApply(t, l, Sell, 2, 100, 0, "X1")
	mustApply(t, l, Buy, 2, 97, 0, "X2")
	v := only(t, l).Value(0, false) // flat: no mark needed
	if !v.Complete {
		t.Fatalf("flat position should be complete: %v", v.Issues)
	}
	check(t, "realized", v.RealizedMinor, 3*2*1000)
	check(t, "net", v.NetMinor, 6000)
}

func TestOvernightUsesChangeInUnrealized(t *testing.T) {
	// Carried long 1 @100, prior close 103 (₹30 already earned yesterday).
	// Sold today @105: today's net is only the 2-tick move since prior close.
	l := newLedger(t)
	if err := l.Open(Opening{LotID: "L1", Key: key, Qty: 1, CostTicks: 100, PriorMarkTicks: 103, HasPriorMark: true}); err != nil {
		t.Fatal(err)
	}
	mustApply(t, l, Sell, 1, 105, 100, "X1")
	v := only(t, l).Value(104, true)
	check(t, "realized", v.RealizedMinor, 5000)
	check(t, "unrealized change", v.UnrealizedChangeMinor, -3000)
	check(t, "net", v.NetMinor, 2000-100)
}

func TestMissingCloseMarkIsIncomplete(t *testing.T) {
	l := newLedger(t)
	mustApply(t, l, Buy, 1, 100, 50, "X1")
	v := only(t, l).Value(0, false)
	if v.Complete || len(v.Issues) == 0 {
		t.Fatal("open position without mark must be incomplete with an issue")
	}
	check(t, "fees still reported", v.FeesMinor, 50)
}

func TestMissingPriorMarkIsIncomplete(t *testing.T) {
	l := newLedger(t)
	if err := l.Open(Opening{LotID: "L1", Key: key, Qty: 1, CostTicks: 100}); err != nil {
		t.Fatal(err)
	}
	mustApply(t, l, Sell, 1, 105, 0, "X1")
	if v := only(t, l).Value(0, false); v.Complete {
		t.Fatal("opening inventory without prior mark must be incomplete")
	}
}

func TestOpeningAfterFillRejected(t *testing.T) {
	l := newLedger(t)
	mustApply(t, l, Buy, 1, 100, 0, "X1")
	if err := l.Open(Opening{LotID: "L1", Key: key, Qty: 1, CostTicks: 100, HasPriorMark: true}); err == nil {
		t.Fatal("want error")
	}
}

func TestOverflowRejected(t *testing.T) {
	l := newLedger(t)
	mustApply(t, l, Buy, 1, 0, 0, "X1")
	if err := l.Apply(Fill{Key: key, Side: Sell, Qty: 1, PriceTicks: math.MaxInt64 / 10, ExecutionID: "X2"}); err == nil {
		t.Fatal("want overflow error")
	}
}

func TestUnknownInstrumentRejected(t *testing.T) {
	l := newLedger(t)
	k := key
	k.Instrument = "NOPE"
	if err := l.Apply(Fill{Key: k, Side: Buy, Qty: 1, ExecutionID: "X1"}); err == nil {
		t.Fatal("want error")
	}
}

func check(t *testing.T, what string, got, want int64) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %d, want %d", what, got, want)
	}
}

func TestEpisodesSplitAtReversal(t *testing.T) {
	l := newLedger(t)
	mustApply(t, l, Buy, 1, 100, 150, "X1")
	mustApply(t, l, Sell, 3, 110, 350, "X2")
	mustApply(t, l, Buy, 2, 108, 50, "X3")
	p := only(t, l)
	if len(p.Episodes) != 2 {
		t.Fatalf("want 2 closed episodes, got %d", len(p.Episodes))
	}
	// Episode 1: long 1 @100 closed @110, fee of the closing fill charged here.
	if p.Episodes[0].StartID != "X1" || p.Episodes[0].EndID != "X2" {
		t.Fatalf("episode 1 bounds = %s..%s", p.Episodes[0].StartID, p.Episodes[0].EndID)
	}
	check(t, "episode 1 realized", p.Episodes[0].RealizedMinor, 10000)
	check(t, "episode 1 net", p.Episodes[0].NetMinor(), 10000-350-150)
	// Episode 2: short 2 @110 reopened by the reversal, closed @108.
	check(t, "episode 2 realized", p.Episodes[1].RealizedMinor, 2*2*1000)
	check(t, "episode 2 fees", p.Episodes[1].FeesMinor, 50)
	if p.OpenQty() != 0 {
		t.Fatalf("want flat, got %d", p.OpenQty())
	}
}

func TestOpeningInventoryIsAnEpisode(t *testing.T) {
	l := newLedger(t)
	if err := l.Open(Opening{LotID: "L1", Key: key, Qty: -2, CostTicks: 100, PriorMarkTicks: 101, HasPriorMark: true}); err != nil {
		t.Fatal(err)
	}
	mustApply(t, l, Buy, 2, 95, 0, "X1")
	p := only(t, l)
	if len(p.Episodes) != 1 || p.Episodes[0].StartID != "L1" || p.Episodes[0].EndID != "X1" {
		t.Fatalf("unexpected episodes: %+v", p.Episodes)
	}
	check(t, "episode realized", p.Episodes[0].RealizedMinor, 5*2*1000)
}

func TestSubtractionOverflowRejected(t *testing.T) {
	l := newLedger(t)
	err := l.Open(Opening{LotID: "L1", Key: key, Qty: 1, CostTicks: math.MinInt64, PriorMarkTicks: math.MaxInt64, HasPriorMark: true})
	if err == nil {
		t.Fatal("subtracting extreme marks must fail, not wrap")
	}
}
