package report

import (
	"path/filepath"
	"testing"

	"github.com/testsabirweb/DeskTape/internal/dataset"
)

func TestSpecifiedShockAcrossCorrelatedInstruments(t *testing.T) {
	ds, err := dataset.Load(filepath.FromSlash("../../testdata/fixtures/correlated_shock/dataset.json"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Build(ds)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Shocks) != 1 {
		t.Fatalf("shocks = %+v", c.Shocks)
	}
	sh := c.Shocks[0]
	if sh.Name != "broad selloff" || sh.ChangeMinor != -25000 {
		t.Fatalf("shock = %+v", sh)
	}
	if len(sh.Moves) != 2 || sh.Moves[0].ChangeTicks != -5 || sh.Moves[0].MarkTicks != 100 {
		t.Fatalf("moves = %+v", sh.Moves)
	}
	wantTraders := []struct {
		name   string
		change int64
	}{{"T-B", -15000}, {"T-A", -10000}, {"T-C", 0}}
	if len(sh.ByTrader) != len(wantTraders) {
		t.Fatalf("by trader = %+v", sh.ByTrader)
	}
	for i, w := range wantTraders {
		if sh.ByTrader[i].Name != w.name || sh.ByTrader[i].ChangeMinor != w.change {
			t.Fatalf("trader %d = %+v, want %s %d", i, sh.ByTrader[i], w.name, w.change)
		}
	}
	// The two independent strategies lose together; the hedged trader is flat.
	// NIFTY carries 2+1 contracts, BANKNIFTY 3-1 after the hedge.
	if len(sh.ByUnderlying) != 2 || sh.ByUnderlying[0].Name != "NIFTY" || sh.ByUnderlying[0].ChangeMinor != -15000 ||
		sh.ByUnderlying[1].Name != "BANKNIFTY" || sh.ByUnderlying[1].ChangeMinor != -10000 {
		t.Fatalf("by underlying = %+v", sh.ByUnderlying)
	}
	if !c.Reconciled {
		t.Fatal("shock must not disturb reconciliation")
	}
}
