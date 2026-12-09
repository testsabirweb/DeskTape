// Package tca compares execution prices with the valid midquote at the
// fill timestamp. Slippage is reported separately from the reconciled P&L
// bridge so the two cannot double-count.
package tca

import (
	"fmt"

	"github.com/testsabirweb/DeskTape/internal/dataset"
	"github.com/testsabirweb/DeskTape/internal/ledger"
	"github.com/testsabirweb/DeskTape/internal/market"
)

// Row is one fill measured against the midquote.
type Row struct {
	ExecutionID     string `json:"execution_id"`
	Trader          string `json:"trader"`
	Strategy        string `json:"strategy"`
	Instrument      string `json:"instrument"`
	Side            string `json:"side"`
	Qty             int64  `json:"qty"`
	PriceTicks      int64  `json:"price_ticks"`
	MidTicksX2      int64  `json:"mid_ticks_x2,omitempty"`
	SlippageX2      int64  `json:"slippage_ticks_x2,omitempty"`
	TotalSlippageX2 int64  `json:"total_slippage_ticks_x2,omitempty"`
	Excluded        string `json:"excluded_reason,omitempty"`
}

// Compare measures every fill against the as-of book at its timestamp. A
// dataset without venue/session metadata, or a fill with no reliable book,
// is excluded rather than guessed. The fill timestamp is used as an arrival
// proxy because the dataset carries executions, not orders.
func Compare(ds *dataset.Dataset, parts []market.Partition) []Row {
	rows := make([]Row, 0, len(ds.Fills))
	for _, f := range ds.Fills {
		row := Row{ExecutionID: f.ExecutionID, Trader: f.Trader, Strategy: f.Strategy,
			Instrument: f.Instrument, Side: f.Side, Qty: f.Qty, PriceTicks: f.PriceTicks}
		if ds.Venue == "" || ds.ExecSession == "" {
			row.Excluded = "dataset has no venue/exec_session metadata"
			rows = append(rows, row)
			continue
		}
		key := market.Key{Venue: ds.Venue, Instrument: f.Instrument, Session: ds.ExecSession}
		var part *market.Partition
		for i := range parts {
			if parts[i].Key == key {
				part = &parts[i]
				break
			}
		}
		if part == nil {
			row.Excluded = "no book partition for the fill"
			rows = append(rows, row)
			continue
		}
		st, ok := part.AsOf(f.Time())
		if !ok || len(st.Bids) == 0 || len(st.Asks) == 0 {
			row.Excluded = "no reliable two-sided book at the fill time"
			rows = append(rows, row)
			continue
		}
		row.MidTicksX2 = st.Bids[0].PriceTicks + st.Asks[0].PriceTicks
		side, _ := ledger.ParseSide(f.Side)
		// Positive half-ticks mean the desk paid away from the mid.
		row.SlippageX2 = int64(side) * (2*f.PriceTicks - row.MidTicksX2)
		row.TotalSlippageX2 = row.Qty * row.SlippageX2
		rows = append(rows, row)
	}
	return rows
}

// Total returns the summed half-tick slippage over included fills.
func Total(rows []Row) (totalX2 int64, included, excluded int) {
	for _, r := range rows {
		if r.Excluded != "" {
			excluded++
			continue
		}
		included++
		totalX2 += r.TotalSlippageX2
	}
	return totalX2, included, excluded
}

// Check is a small helper for callers that need a formatted result.
func Check(rows []Row) error {
	if len(rows) == 0 {
		return fmt.Errorf("no fills to measure")
	}
	return nil
}
