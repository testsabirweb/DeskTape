// Package scenario is the CPU reference for execution sensitivity. Order
// decisions are fixed; each order is replayed against the book at a
// simulated arrival time (arrival plus a delay) with an optional size
// multiplier. It consumes displayed opposing levels up to available size.
package scenario

import (
	"fmt"
	"time"

	"github.com/testsabirweb/DeskTape/internal/market"
)

// Multiplier scales an order quantity as Num/Den, rounded half away from
// zero to whole contracts with a floor of one contract.
type Multiplier struct {
	Num int64
	Den int64
}

// Request is one order decision to replay.
type Request struct {
	Key     market.Key
	Buy     bool
	Qty     int64
	Arrival time.Time
}

// Result is one replay of a request at a delay and size multiplier.
type Result struct {
	DelayMs        int64   `json:"delay_ms"`
	SizeNum        int64   `json:"size_num"`
	SizeDen        int64   `json:"size_den"`
	RequestedQty   int64   `json:"requested_qty"`
	FilledQty      int64   `json:"filled_qty"`
	FillValueTicks int64   `json:"fill_value_ticks"`
	AvgPriceTicks  float64 `json:"avg_price_ticks"`
	Excluded       string  `json:"excluded_reason,omitempty"`
}

// Run replays one request for every delay/multiplier combination against
// the matching partition. A missing book, or a book left unreliable by a
// sequence gap, excludes that replay rather than guessing.
func Run(parts []market.Partition, req Request, delaysMs []int64, mults []Multiplier) ([]Result, error) {
	if req.Qty <= 0 {
		return nil, fmt.Errorf("request qty must be positive")
	}
	var part *market.Partition
	for i := range parts {
		if parts[i].Key == req.Key {
			part = &parts[i]
			break
		}
	}
	if part == nil {
		return nil, fmt.Errorf("no book partition %s", req.Key)
	}

	out := make([]Result, 0, len(delaysMs)*len(mults))
	for _, delay := range delaysMs {
		at := req.Arrival.Add(time.Duration(delay) * time.Millisecond)
		state, ok := part.AsOf(at)
		for _, m := range mults {
			r := Result{DelayMs: delay, SizeNum: m.Num, SizeDen: m.Den}
			r.RequestedQty = scaleQty(req.Qty, m)
			if !ok {
				r.Excluded = "no reliable book at simulated arrival"
				out = append(out, r)
				continue
			}
			levels := state.Bids
			if req.Buy {
				levels = state.Asks
			}
			remaining := r.RequestedQty
			for _, l := range levels {
				if remaining == 0 {
					break
				}
				take := l.Size
				if take > remaining {
					take = remaining
				}
				r.FilledQty += take
				r.FillValueTicks += take * l.PriceTicks
				remaining -= take
			}
			if r.FilledQty > 0 {
				r.AvgPriceTicks = float64(r.FillValueTicks) / float64(r.FilledQty)
			} else {
				r.Excluded = "no displayed liquidity on the opposing side"
			}
			out = append(out, r)
		}
	}
	return out, nil
}

// scaleQty applies Num/Den with half-away-from-zero rounding and a floor of
// one contract so a fractional order never vanishes.
func scaleQty(qty int64, m Multiplier) int64 {
	if m.Den <= 0 || m.Num < 0 {
		return qty
	}
	num, den := qty*m.Num, m.Den
	q := num / den
	if (num%den)*2 >= den {
		q++
	}
	if q < 1 {
		q = 1
	}
	return q
}
