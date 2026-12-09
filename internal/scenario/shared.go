package scenario

import (
	"fmt"
	"time"

	"github.com/testsabirweb/DeskTape/internal/market"
)

// RunSequential replays several desk orders per delay/size combination
// against one shared book: each order consumes displayed liquidity, so a
// later order sees what earlier ones took. Requests are processed in the
// order given. The book for a partition is resolved at the first order's
// simulated arrival; this is the shared-book alternative to the
// independent-order assumption in Run.
func RunSequential(parts []market.Partition, reqs []Request, delaysMs []int64, mults []Multiplier) ([][]Result, error) {
	if len(reqs) == 0 {
		return nil, fmt.Errorf("at least one request is required")
	}
	for _, r := range reqs {
		if r.Qty <= 0 {
			return nil, fmt.Errorf("request qty must be positive")
		}
	}
	out := make([][]Result, 0, len(delaysMs)*len(mults))
	for _, delay := range delaysMs {
		for _, m := range mults {
			row := make([]Result, len(reqs))
			states := map[market.Key]*market.BookState{}
			for i, req := range reqs {
				requested, scaled := scaleQty(req.Qty, m)
				if !scaled {
					row[i] = Result{DelayMs: delay, SizeNum: m.Num, SizeDen: m.Den, Excluded: "quantity multiplier overflows int64"}
					continue
				}
				r := Result{DelayMs: delay, SizeNum: m.Num, SizeDen: m.Den, RequestedQty: requested}
				st := states[req.Key]
				if st == nil {
					part := findPartition(parts, req.Key)
					if part == nil {
						return nil, fmt.Errorf("no book partition %s", req.Key)
					}
					book, ok := part.AsOf(req.Arrival.Add(time.Duration(delay) * time.Millisecond))
					if !ok {
						r.Excluded = "no reliable book at simulated arrival"
						row[i] = r
						continue
					}
					st = &book
					states[req.Key] = st
				}
				levels := &st.Bids
				if req.Buy {
					levels = &st.Asks
				}
				remaining := r.RequestedQty
				for k := range *levels {
					if remaining == 0 {
						break
					}
					l := &(*levels)[k]
					take := l.Size
					if take > remaining {
						take = remaining
					}
					r.FilledQty += take
					r.FillValueTicks += take * l.PriceTicks
					l.Size -= take
					remaining -= take
				}
				if r.FilledQty > 0 {
					r.AvgPriceTicks = float64(r.FillValueTicks) / float64(r.FilledQty)
				} else {
					r.Excluded = "no displayed liquidity on the opposing side"
				}
				row[i] = r
			}
			out = append(out, row)
		}
	}
	return out, nil
}

func findPartition(parts []market.Partition, key market.Key) *market.Partition {
	for i := range parts {
		if parts[i].Key == key {
			return &parts[i]
		}
	}
	return nil
}
