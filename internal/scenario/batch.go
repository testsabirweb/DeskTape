package scenario

import (
	"fmt"
	"time"

	"github.com/testsabirweb/DeskTape/internal/gpusim"
	"github.com/testsabirweb/DeskTape/internal/market"
)

// Meta describes one packed scenario; it is needed to rebuild the public
// Result after the GPU returns integer fills.
type Meta struct {
	DelayMs      int64
	Num, Den     int64
	RequestedQty int64
	MidX2        int64
	Excluded     string
}

// Batch is a packed set of independent scenarios.
type Batch struct {
	Scenarios []gpusim.Scenario
	Meta      []Meta
}

// Prepare resolves each delay/multiplier combination against the book at
// its simulated arrival. A missing or unreliable book excludes that
// scenario instead of guessing.
func Prepare(parts []market.Partition, req Request, delaysMs []int64, mults []Multiplier) (*Batch, error) {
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
	b := &Batch{}
	for _, delay := range delaysMs {
		at := req.Arrival.Add(time.Duration(delay) * time.Millisecond)
		state, ok := part.AsOf(at)
		for _, m := range mults {
			meta := Meta{DelayMs: delay, Num: m.Num, Den: m.Den}
			requested, scaled := scaleQty(req.Qty, m)
			if !scaled {
				meta.Excluded = "quantity multiplier overflows int64"
				b.Scenarios = append(b.Scenarios, gpusim.Scenario{})
				b.Meta = append(b.Meta, meta)
				continue
			}
			meta.RequestedQty = requested
			sc := gpusim.Scenario{Buy: req.Buy, Qty: meta.RequestedQty}
			if ok {
				if len(state.Bids) > 0 && len(state.Asks) > 0 {
					meta.MidX2 = state.Bids[0].PriceTicks + state.Asks[0].PriceTicks
				}
				for _, l := range state.Bids {
					sc.Bids = append(sc.Bids, gpusim.Level{PriceTicks: l.PriceTicks, Size: l.Size})
				}
				for _, l := range state.Asks {
					sc.Asks = append(sc.Asks, gpusim.Level{PriceTicks: l.PriceTicks, Size: l.Size})
				}
			} else {
				meta.Excluded = "no reliable book at simulated arrival"
			}
			b.Scenarios = append(b.Scenarios, sc)
			b.Meta = append(b.Meta, meta)
		}
	}
	return b, nil
}

// Finish turns packed GPU fills back into public results.
func (b *Batch) Finish(fills []gpusim.Result) ([]Result, error) {
	if len(fills) != len(b.Meta) {
		return nil, fmt.Errorf("gpusim returned %d fills for %d scenarios", len(fills), len(b.Meta))
	}
	out := make([]Result, len(b.Meta))
	for i, m := range b.Meta {
		r := Result{DelayMs: m.DelayMs, SizeNum: m.Num, SizeDen: m.Den,
			RequestedQty: m.RequestedQty, FilledQty: fills[i].FilledQty,
			FillValueTicks: fills[i].FillValueTicks, Excluded: m.Excluded,
			BenchmarkMidX2: m.MidX2}
		if r.BenchmarkMidX2 != 0 {
			r.DiffMidX2 = 2*r.FillValueTicks - r.BenchmarkMidX2*r.FilledQty
		}
		if r.FilledQty > 0 {
			r.AvgPriceTicks = float64(r.FillValueTicks) / float64(r.FilledQty)
		} else if r.Excluded == "" {
			r.Excluded = "no displayed liquidity on the opposing side"
		}
		out[i] = r
	}
	return out, nil
}

// RunGPU evaluates the request on the GPU. It returns gpusim.ErrUnavailable
// when the binary was built without CUDA.
func RunGPU(parts []market.Partition, req Request, delaysMs []int64, mults []Multiplier) ([]Result, error) {
	b, err := Prepare(parts, req, delaysMs, mults)
	if err != nil {
		return nil, err
	}
	fills, err := gpusim.Run(b.Scenarios)
	if err != nil {
		return nil, err
	}
	return b.Finish(fills)
}
