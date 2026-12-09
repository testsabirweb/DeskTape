package tca

import (
	"path/filepath"
	"testing"

	"github.com/testsabirweb/DeskTape/internal/dataset"
	"github.com/testsabirweb/DeskTape/internal/market"
)

func TestCompareAgainstMidquote(t *testing.T) {
	ds, err := dataset.Load(filepath.FromSlash("../../testdata/fixtures/tca/dataset.json"))
	if err != nil {
		t.Fatal(err)
	}
	book, err := market.Load(filepath.FromSlash("../../testdata/fixtures/tca/book.json"))
	if err != nil {
		t.Fatal(err)
	}
	parts, err := market.Replay(book.Events, 1)
	if err != nil {
		t.Fatal(err)
	}
	rows := Compare(ds, parts)
	if len(rows) != 2 {
		t.Fatalf("rows = %d", len(rows))
	}
	// Mid is 100.5 (x2 = 201). Buying at 101 and selling at 100 both pay
	// half a tick, so slippage is +1 half-tick per contract.
	for _, r := range rows {
		if r.Excluded != "" || r.MidTicksX2 != 201 || r.SlippageX2 != 1 {
			t.Fatalf("row = %+v", r)
		}
	}
	if rows[0].TotalSlippageX2 != 3 || rows[1].TotalSlippageX2 != 2 {
		t.Fatalf("totals = %+v %+v", rows[0], rows[1])
	}
	total, inc, exc := Total(rows)
	if total != 5 || inc != 2 || exc != 0 {
		t.Fatalf("summary = %d %d %d", total, inc, exc)
	}
}

func TestCompareWithoutVenueIsExcluded(t *testing.T) {
	ds, err := dataset.Load(filepath.FromSlash("../../testdata/fixtures/two_contract/dataset.json"))
	if err != nil {
		t.Fatal(err)
	}
	rows := Compare(ds, nil)
	if len(rows) != len(ds.Fills) || rows[0].Excluded == "" {
		t.Fatalf("rows = %+v", rows)
	}
}
