package scenario

import (
	"fmt"

	"github.com/testsabirweb/DeskTape/internal/gpusim"
	"github.com/testsabirweb/DeskTape/internal/ledger"
	"github.com/testsabirweb/DeskTape/internal/market"
)

// LevelFill is one consumed price level.
type LevelFill struct {
	PriceTicks int64
	Qty        int64
}

// LevelFills reconstructs the per-level fills behind an aggregate result.
// It verifies that the levels reproduce the reported quantity and value.
func LevelFills(sc gpusim.Scenario, r Result) ([]LevelFill, error) {
	levels := sc.Bids
	if sc.Buy {
		levels = sc.Asks
	}
	remaining := r.FilledQty
	var out []LevelFill
	var value int64
	for _, l := range levels {
		if remaining <= 0 {
			break
		}
		take := l.Size
		if take > remaining {
			take = remaining
		}
		out = append(out, LevelFill{PriceTicks: l.PriceTicks, Qty: take})
		value += take * l.PriceTicks
		remaining -= take
	}
	if remaining != 0 {
		return nil, fmt.Errorf("levels only explain %d of %d filled contracts", r.FilledQty-remaining, r.FilledQty)
	}
	if value != r.FillValueTicks {
		return nil, fmt.Errorf("levels value %d differs from fill value %d", value, r.FillValueTicks)
	}
	return out, nil
}

// SimulatedPnL applies simulated fills to a fresh ledger and marks the
// resulting position at the close. Fees are charged on the first fill.
func SimulatedPnL(fills []LevelFill, key ledger.Key, buy bool, tickValueMinor, closeTicks, feeMinor int64) (ledger.Valuation, error) {
	return SimulatedPnLWithOpening(fills, key, buy, tickValueMinor, closeTicks, feeMinor, nil)
}

// SimulatedPnLWithOpening also preserves inventory carried into the
// session, so the simulated P&L uses the same opening cost basis and prior
// close mark as the reconciled ledger.
func SimulatedPnLWithOpening(fills []LevelFill, key ledger.Key, buy bool, tickValueMinor, closeTicks, feeMinor int64, opening *ledger.Opening) (ledger.Valuation, error) {
	l := ledger.New(map[string]ledger.Instrument{
		key.Instrument: {ID: key.Instrument, TickValueMinor: tickValueMinor},
	})
	if opening != nil && opening.Qty != 0 {
		if err := l.Open(*opening); err != nil {
			return ledger.Valuation{}, err
		}
	}
	side := ledger.Sell
	if buy {
		side = ledger.Buy
	}
	for i, f := range fills {
		fee := int64(0)
		if i == 0 {
			fee = feeMinor
		}
		if err := l.Apply(ledger.Fill{
			Key: key, Side: side, Qty: f.Qty, PriceTicks: f.PriceTicks,
			FeeMinor: fee, ExecutionID: fmt.Sprintf("SIM-%d", i),
		}); err != nil {
			return ledger.Valuation{}, err
		}
	}
	ps := l.Positions()
	if len(ps) != 1 {
		return ledger.Valuation{}, fmt.Errorf("expected one simulated position, got %d", len(ps))
	}
	return ps[0].Value(closeTicks, true), nil
}

// ScenarioPnL pairs every replay result with the P&L of running its fills
// through a separate ledger. No fees are allocated to excluded scenarios.
func ScenarioPnL(parts []market.Partition, req Request, delaysMs []int64, mults []Multiplier,
	key ledger.Key, tickValueMinor, closeTicks, feeMinor int64, opening *ledger.Opening) ([]Result, []*ledger.Valuation, error) {
	b, err := Prepare(parts, req, delaysMs, mults)
	if err != nil {
		return nil, nil, err
	}
	cpuResults, err := Run(parts, req, delaysMs, mults)
	if err != nil {
		return nil, nil, err
	}
	pnls := make([]*ledger.Valuation, len(cpuResults))
	for i, r := range cpuResults {
		if r.FilledQty == 0 {
			continue
		}
		fills, err := LevelFills(b.Scenarios[i], r)
		if err != nil {
			return nil, nil, err
		}
		fee := feeMinor
		if feeMinor != 0 && r.FilledQty < r.RequestedQty {
			fee = feeMinor * r.FilledQty / r.RequestedQty
		}
		v, err := SimulatedPnLWithOpening(fills, key, req.Buy, tickValueMinor, closeTicks, fee, opening)
		if err != nil {
			return nil, nil, err
		}
		pnls[i] = &v
	}
	return cpuResults, pnls, nil
}
