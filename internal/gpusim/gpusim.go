// Package gpusim evaluates independent execution scenarios in parallel on
// a CUDA GPU. Each scenario carries the book levels seen at its simulated
// arrival; the kernel consumes the opposing side up to available size. The
// CPU implementation is the reference used for parity tests and as the
// fallback when the binary is built without CUDA.
package gpusim

import "errors"

// ErrUnavailable is returned when the binary has no CUDA support.
var ErrUnavailable = errors.New("gpusim: built without CUDA support")

// Level is one displayed price level.
type Level struct {
	PriceTicks int64
	Size       int64
}

// Scenario is one independent order/size/delay replay. Bids are ordered
// best first (highest price), asks best first (lowest price).
type Scenario struct {
	Buy  bool
	Qty  int64
	Bids []Level
	Asks []Level
}

// Result is the filled quantity and integer fill value in ticks.
type Result struct {
	FilledQty      int64
	FillValueTicks int64
}

// RunCPU is the reference implementation.
func RunCPU(scenarios []Scenario) []Result {
	out := make([]Result, len(scenarios))
	for i, s := range scenarios {
		var r Result
		remaining := s.Qty
		levels := s.Bids
		if s.Buy {
			levels = s.Asks
		}
		for _, l := range levels {
			if remaining <= 0 {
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
		out[i] = r
	}
	return out
}
