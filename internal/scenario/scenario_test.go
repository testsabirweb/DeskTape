package scenario

import (
	"math"
	"testing"
	"time"

	"github.com/testsabirweb/DeskTape/internal/gpusim"
	"github.com/testsabirweb/DeskTape/internal/ledger"
	"github.com/testsabirweb/DeskTape/internal/market"
)

var (
	key  = market.Key{Venue: "NSE", Instrument: "NIFTY-FUT", Session: "S"}
	base = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
)

func book(t *testing.T) []market.Partition {
	t.Helper()
	evs := []market.Event{
		{Key: key, Seq: 1, Time: base, Kind: market.Snapshot, Side: market.Bid, PriceTicks: 100, Size: 10},
		{Key: key, Seq: 1, Time: base, Kind: market.Snapshot, Side: market.Ask, PriceTicks: 101, Size: 5},
		{Key: key, Seq: 1, Time: base, Kind: market.Snapshot, Side: market.Ask, PriceTicks: 102, Size: 7},
		// Book moves away ten minutes later.
		{Key: key, Seq: 2, Time: base.Add(10 * time.Minute), Kind: market.Delta, Side: market.Ask, PriceTicks: 101, Size: 0},
		{Key: key, Seq: 2, Time: base.Add(10 * time.Minute), Kind: market.Delta, Side: market.Ask, PriceTicks: 103, Size: 6},
	}
	parts, err := market.Replay(evs, 1)
	if err != nil {
		t.Fatal(err)
	}
	return parts
}

func TestMarketBuyConsumesLevels(t *testing.T) {
	req := Request{Key: key, Buy: true, Qty: 8, Arrival: base.Add(1 * time.Minute)}
	res, err := Run(book(t), req, []int64{0}, []Multiplier{{1, 1}})
	if err != nil {
		t.Fatal(err)
	}
	r := res[0]
	if r.FilledQty != 8 || r.FillValueTicks != 5*101+3*102 || r.AvgPriceTicks != float64(5*101+3*102)/8 {
		t.Fatalf("result = %+v", r)
	}
	// Best bid 100, best ask 101: mid x2 = 201, paid 811 vs 804 at mid.
	if r.BenchmarkMidX2 != 201 || r.DiffMidX2 != 14 {
		t.Fatalf("benchmark = %+v", r)
	}
}

func TestSellUsesBids(t *testing.T) {
	req := Request{Key: key, Buy: false, Qty: 4, Arrival: base.Add(time.Minute)}
	res, _ := Run(book(t), req, []int64{0}, []Multiplier{{1, 1}})
	if res[0].FilledQty != 4 || res[0].FillValueTicks != 400 {
		t.Fatalf("result = %+v", res[0])
	}
}

func TestDelayChangesBook(t *testing.T) {
	req := Request{Key: key, Buy: true, Qty: 8, Arrival: base.Add(5 * time.Minute)}
	res, _ := Run(book(t), req, []int64{0, 10 * 60 * 1000}, []Multiplier{{1, 1}})
	if res[0].FillValueTicks != 5*101+3*102 {
		t.Fatalf("delay 0 = %+v", res[0])
	}
	// Ten minutes later the 101 level is gone.
	if res[1].FillValueTicks != 7*102+1*103 {
		t.Fatalf("delay 10m = %+v", res[1])
	}
}

func TestSizeMultiplierRoundsUp(t *testing.T) {
	req := Request{Key: key, Buy: true, Qty: 5, Arrival: base.Add(time.Minute)}
	res, _ := Run(book(t), req, []int64{0}, []Multiplier{{1, 2}, {2, 1}})
	if res[0].RequestedQty != 3 { // 2.5 rounds away from zero
		t.Fatalf("half size = %+v", res[0])
	}
	if res[1].RequestedQty != 10 || res[1].FilledQty != 10 {
		t.Fatalf("double size = %+v", res[1])
	}
}

func TestPartialFillLeavesRestUnfilled(t *testing.T) {
	req := Request{Key: key, Buy: true, Qty: 20, Arrival: base.Add(time.Minute)}
	res, _ := Run(book(t), req, []int64{0}, []Multiplier{{1, 1}})
	if res[0].FilledQty != 12 {
		t.Fatalf("filled = %d, want 12 displayed", res[0].FilledQty)
	}
}

func TestBookGapExcludesScenario(t *testing.T) {
	evs := []market.Event{
		{Key: key, Seq: 1, Time: base, Kind: market.Snapshot, Side: market.Ask, PriceTicks: 101, Size: 5},
		{Key: key, Seq: 3, Time: base.Add(time.Minute), Kind: market.Delta, Side: market.Ask, PriceTicks: 101, Size: 6},
	}
	parts, err := market.Replay(evs, 1)
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Key: key, Buy: true, Qty: 1, Arrival: base.Add(2 * time.Minute)}
	res, err := Run(parts, req, []int64{0}, []Multiplier{{1, 1}})
	if err != nil {
		t.Fatal(err)
	}
	if res[0].Excluded == "" || res[0].FilledQty != 0 {
		t.Fatalf("gap should exclude: %+v", res[0])
	}
}

func TestUnknownPartition(t *testing.T) {
	req := Request{Key: market.Key{Venue: "X"}, Buy: true, Qty: 1, Arrival: base}
	if _, err := Run(book(t), req, []int64{0}, []Multiplier{{1, 1}}); err == nil {
		t.Fatal("want error")
	}
}

func TestSummarizeCoverage(t *testing.T) {
	a := Result{DelayMs: 0, SizeNum: 1, SizeDen: 1, RequestedQty: 8, FilledQty: 6, FillValueTicks: 610}
	b := Result{DelayMs: 0, SizeNum: 1, SizeDen: 1, RequestedQty: 2, Excluded: "no book"}
	sum := Summarize([]Result{a, b})
	if len(sum) != 1 || sum[0].RequestedQty != 10 || sum[0].FilledQty != 6 ||
		sum[0].CoverageBps != 6000 || sum[0].Excluded != 1 {
		t.Fatalf("summary = %+v", sum)
	}
}

func TestSimulatedPnLMatchesFills(t *testing.T) {
	req := Request{Key: key, Buy: true, Qty: 8, Arrival: base.Add(time.Minute)}
	res, pnls, err := ScenarioPnL(book(t), req, []int64{0}, []Multiplier{{1, 1}},
		ledger.Key{Trader: "T-SIM", Strategy: "s", Instrument: "FUT"}, 1000, 100, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	if pnls[0] == nil {
		t.Fatal("expected a simulated valuation")
	}
	// Bought 5@101 + 3@102 = 811 ticks, marked at 100: -11 ticks x ₹10.
	v := pnls[0]
	if v.OpenQty != 8 || v.UnrealizedMinor != -11*1000 || v.FeesMinor != 50 || v.NetMinor != -11050 {
		t.Fatalf("valuation = %+v", v)
	}
	if res[0].FilledQty != 8 {
		t.Fatalf("result = %+v", res[0])
	}
}

func TestLevelFillsRejectsMismatch(t *testing.T) {
	sc := gpusim.Scenario{Buy: true, Qty: 8, Asks: []gpusim.Level{{PriceTicks: 101, Size: 5}, {PriceTicks: 102, Size: 7}}}
	if _, err := LevelFills(sc, Result{FilledQty: 20, FillValueTicks: 0}); err == nil {
		t.Fatal("want mismatch error")
	}
}

func TestSequentialSharedBook(t *testing.T) {
	reqs := []Request{
		{Key: key, Buy: true, Qty: 8, Arrival: base.Add(time.Minute)},
		{Key: key, Buy: true, Qty: 4, Arrival: base.Add(time.Minute)},
	}
	out, err := RunSequential(book(t), reqs, []int64{0}, []Multiplier{{1, 1}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || len(out[0]) != 2 {
		t.Fatalf("shape = %d rows", len(out))
	}
	// First order takes 5@101+3@102; the second sees only 4@102 left.
	if out[0][0].FillValueTicks != 5*101+3*102 {
		t.Fatalf("first = %+v", out[0][0])
	}
	if out[0][1].FilledQty != 4 || out[0][1].FillValueTicks != 4*102 {
		t.Fatalf("second = %+v", out[0][1])
	}
}

func TestQuantityScalingOverflowIsExcluded(t *testing.T) {
	req := Request{Key: key, Buy: true, Qty: math.MaxInt64/2 + 1, Arrival: base.Add(time.Minute)}
	res, err := Run(book(t), req, []int64{0}, []Multiplier{{2, 1}})
	if err != nil {
		t.Fatal(err)
	}
	if res[0].Excluded == "" || res[0].RequestedQty != 0 {
		t.Fatalf("overflow must exclude the scenario: %+v", res[0])
	}
}

func TestSimulatedPnLPreservesOpeningInventory(t *testing.T) {
	open := &ledger.Opening{LotID: "L1", Key: ledger.Key{Trader: "T-SIM", Strategy: "s", Instrument: "FUT"},
		Qty: 1, CostTicks: 95, PriorMarkTicks: 100, HasPriorMark: true}
	fills := []LevelFill{{PriceTicks: 101, Qty: 1}}
	v, err := SimulatedPnLWithOpening(fills, open.Key, true, 1000, 100, 0, open)
	if err != nil {
		t.Fatal(err)
	}
	// Prior unreal +5000; at close lots 1@95,1@101 -> +5000-1000; change -1000.
	if v.PriorUnrealizedMinor != 5000 || v.UnrealizedChangeMinor != -1000 || v.NetMinor != -1000 {
		t.Fatalf("valuation = %+v", v)
	}
}
