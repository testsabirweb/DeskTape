// Package ledger is the single-threaded reference ledger.
//
// It matches fills against open lots in FIFO order and tracks realized P&L,
// open lots, fees, closed flat-to-flat episodes and mark-to-market value
// separately. All money is held in integer currency minor units (for INR,
// paise) and all prices in integer ticks, so results are exact and
// reproducible.
package ledger

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// Side is the direction of an order: +1 for buy, -1 for sell.
type Side int8

const (
	Buy  Side = 1
	Sell Side = -1
)

// ParseSide accepts BUY/B or SELL/S.
func ParseSide(s string) (Side, error) {
	switch s {
	case "BUY", "B":
		return Buy, nil
	case "SELL", "S":
		return Sell, nil
	}
	return 0, fmt.Errorf("unknown side %q (want BUY or SELL)", s)
}

func (s Side) String() string {
	if s == Buy {
		return "BUY"
	}
	return "SELL"
}

// Instrument holds what the ledger needs to turn ticks into money.
type Instrument struct {
	ID             string
	Underlying     string
	TickValueMinor int64 // currency minor units per tick per contract
	Currency       string
}

// Key identifies a position: one account (trader), strategy and instrument.
type Key struct {
	Trader     string `json:"trader"`
	Strategy   string `json:"strategy"`
	Instrument string `json:"instrument"`
}

func (k Key) String() string { return k.Trader + "/" + k.Strategy + "/" + k.Instrument }

// Lot is an open quantity at one entry price. Qty is signed: positive for
// long, negative for short. All lots of a position share a sign.
type Lot struct {
	Qty        int64
	PriceTicks int64
	Source     string // execution ID or opening lot ID that created the lot
}

// Fill is one execution applied to a position.
type Fill struct {
	Key         Key
	Side        Side
	Qty         int64 // positive contracts
	PriceTicks  int64
	FeeMinor    int64
	ExecutionID string
	Timestamp   time.Time
}

// Opening is inventory carried from the prior session.
type Opening struct {
	LotID          string
	Key            Key
	Qty            int64 // signed
	CostTicks      int64
	PriorMarkTicks int64
	HasPriorMark   bool
}

// Episode is one closed flat-to-flat holding period for a position. A
// reversal is split at zero, so each side of the reversal is its own episode.
type Episode struct {
	StartID       string    `json:"start_id"` // execution or opening lot that opened the episode
	StartTime     time.Time `json:"start_time"`
	EndID         string    `json:"end_id"` // execution that flattened the position
	EndTime       time.Time `json:"end_time"`
	RealizedMinor int64     `json:"realized_minor"`
	FeesMinor     int64     `json:"fees_minor"`
	MaxAbsQty     int64     `json:"max_abs_qty"`
	Fills         int       `json:"fills"`
}

// NetMinor is realized P&L less the fees charged during the episode
// (including the fee of the fill that closed it).
func (e Episode) NetMinor() int64 { return e.RealizedMinor - e.FeesMinor }

// Position is the running state for one Key.
type Position struct {
	Key            Key
	TickValueMinor int64
	Lots           []Lot
	Episodes       []Episode
	RealizedMinor  int64
	FeesMinor      int64
	// PriorUnrealizedMinor is the value of opening inventory at the prior
	// close mark. Daily net P&L subtracts it from today's unrealized value.
	PriorUnrealizedMinor int64
	PriorMarkMissing     bool
	FillCount            int
	ExecutionIDs         []string

	episode *Episode
}

// OpenQty is the signed open quantity.
func (p *Position) OpenQty() int64 {
	var q int64
	for _, l := range p.Lots {
		q += l.Qty
	}
	return q
}

// Ledger holds positions for one session.
type Ledger struct {
	instruments map[string]Instrument
	positions   map[Key]*Position
}

// New returns an empty ledger over the given instruments.
func New(instruments map[string]Instrument) *Ledger {
	return &Ledger{instruments: instruments, positions: map[Key]*Position{}}
}

func (l *Ledger) position(k Key) (*Position, error) {
	if p, ok := l.positions[k]; ok {
		return p, nil
	}
	inst, ok := l.instruments[k.Instrument]
	if !ok {
		return nil, fmt.Errorf("unknown instrument %q", k.Instrument)
	}
	if inst.TickValueMinor <= 0 {
		return nil, fmt.Errorf("instrument %q has non-positive tick value", k.Instrument)
	}
	p := &Position{Key: k, TickValueMinor: inst.TickValueMinor}
	l.positions[k] = p
	return p, nil
}

// Open loads carried inventory. It must be called before any fill for the
// same position.
func (l *Ledger) Open(o Opening) error {
	if o.Qty == 0 {
		return fmt.Errorf("opening lot %s has zero quantity", o.LotID)
	}
	p, err := l.position(o.Key)
	if err != nil {
		return err
	}
	if p.FillCount > 0 {
		return fmt.Errorf("opening lot %s loaded after fills for %s", o.LotID, o.Key)
	}
	if len(p.Lots) > 0 && sign(p.Lots[0].Qty) != sign(o.Qty) {
		return fmt.Errorf("opening lots for %s mix long and short", o.Key)
	}
	p.Lots = append(p.Lots, Lot{Qty: o.Qty, PriceTicks: o.CostTicks, Source: o.LotID})
	if p.episode == nil {
		p.episode = &Episode{StartID: o.LotID}
	}
	if a := abs(p.OpenQty()); a > p.episode.MaxAbsQty {
		p.episode.MaxAbsQty = a
	}
	if !o.HasPriorMark {
		p.PriorMarkMissing = true
		return nil
	}
	diff, ok := sub(o.PriorMarkTicks, o.CostTicks)
	var u int64
	if ok {
		u, ok = mul3(o.Qty, diff, p.TickValueMinor)
	}
	if ok {
		p.PriorUnrealizedMinor, ok = add(p.PriorUnrealizedMinor, u)
	}
	if !ok {
		return fmt.Errorf("opening lot %s: prior unrealized value overflows int64", o.LotID)
	}
	return nil
}

// Apply matches a fill against open lots FIFO. A fill larger than the
// opposing inventory closes it and opens the remainder on the other side,
// so a reversal is split at zero.
func (l *Ledger) Apply(f Fill) error {
	if f.Qty <= 0 {
		return fmt.Errorf("execution %s: quantity must be positive, got %d", f.ExecutionID, f.Qty)
	}
	if f.Side != Buy && f.Side != Sell {
		return fmt.Errorf("execution %s: invalid side", f.ExecutionID)
	}
	p, err := l.position(f.Key)
	if err != nil {
		return fmt.Errorf("execution %s: %w", f.ExecutionID, err)
	}

	// The episode current at fill time receives the fill's fee. On a
	// reversal, that is the episode being closed.
	if p.episode == nil {
		p.episode = &Episode{StartID: f.ExecutionID, StartTime: f.Timestamp}
	}
	ep := p.episode
	ep.Fills++
	if ep.FeesMinor, err = safeAddFees(ep.FeesMinor, f.FeeMinor, f.ExecutionID); err != nil {
		return err
	}

	closedAny := false
	remaining := int64(f.Side) * f.Qty
	for remaining != 0 && len(p.Lots) > 0 && sign(p.Lots[0].Qty) != sign(remaining) {
		closedAny = true
		lot := &p.Lots[0]
		dir := sign(lot.Qty) // +1 closing a long, -1 closing a short
		matched := min(abs(remaining), abs(lot.Qty))
		diff, ok := sub(f.PriceTicks, lot.PriceTicks)
		var pnl int64
		if ok {
			pnl, ok = mul3(dir*diff, matched, p.TickValueMinor)
		}
		if ok {
			p.RealizedMinor, ok = add(p.RealizedMinor, pnl)
		}
		if ok {
			ep.RealizedMinor, ok = add(ep.RealizedMinor, pnl)
		}
		if !ok {
			return fmt.Errorf("execution %s: realized P&L overflows int64", f.ExecutionID)
		}
		lot.Qty -= dir * matched
		remaining += dir * matched
		if lot.Qty == 0 {
			p.Lots = p.Lots[1:]
		}
	}

	switch {
	case remaining != 0 && len(p.Lots) == 0 && closedAny:
		// Reversal: close the current episode and open a new one.
		p.closeEpisode(f)
		p.episode = &Episode{StartID: f.ExecutionID, StartTime: f.Timestamp, Fills: 1}
		p.Lots = append(p.Lots, Lot{Qty: remaining, PriceTicks: f.PriceTicks, Source: f.ExecutionID})
	case remaining != 0:
		p.Lots = append(p.Lots, Lot{Qty: remaining, PriceTicks: f.PriceTicks, Source: f.ExecutionID})
	default:
		// Fill fully matched against existing inventory.
		if closedAny && p.OpenQty() == 0 {
			p.closeEpisode(f)
		}
	}
	if p.episode != nil {
		if a := abs(p.OpenQty()); a > p.episode.MaxAbsQty {
			p.episode.MaxAbsQty = a
		}
	}

	var ok bool
	if p.FeesMinor, ok = add(p.FeesMinor, f.FeeMinor); !ok {
		return fmt.Errorf("execution %s: fees overflow int64", f.ExecutionID)
	}
	p.FillCount++
	p.ExecutionIDs = append(p.ExecutionIDs, f.ExecutionID)
	return nil
}

func (p *Position) closeEpisode(f Fill) {
	if p.episode == nil {
		return
	}
	p.episode.EndID = f.ExecutionID
	p.episode.EndTime = f.Timestamp
	p.Episodes = append(p.Episodes, *p.episode)
	p.episode = nil
}

func safeAddFees(cur, fee int64, id string) (int64, error) {
	v, ok := add(cur, fee)
	if !ok {
		return 0, fmt.Errorf("execution %s: fees overflow int64", id)
	}
	return v, nil
}

// Positions returns all positions sorted by trader, strategy, instrument.
func (l *Ledger) Positions() []*Position {
	out := make([]*Position, 0, len(l.positions))
	for _, p := range l.positions {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Key, out[j].Key
		if a.Trader != b.Trader {
			return a.Trader < b.Trader
		}
		if a.Strategy != b.Strategy {
			return a.Strategy < b.Strategy
		}
		return a.Instrument < b.Instrument
	})
	return out
}

// Valuation is a position valued at the session close.
type Valuation struct {
	Key                   Key       `json:"key"`
	OpenQty               int64     `json:"open_qty"`
	RealizedMinor         int64     `json:"realized_minor"`
	FeesMinor             int64     `json:"fees_minor"`
	UnrealizedMinor       int64     `json:"unrealized_minor"` // at the close mark; meaningful only if Complete
	PriorUnrealizedMinor  int64     `json:"prior_unrealized_minor"`
	UnrealizedChangeMinor int64     `json:"unrealized_change_minor"` // UnrealizedMinor - PriorUnrealizedMinor
	NetMinor              int64     `json:"net_minor"`               // Realized + UnrealizedChange - Fees
	Complete              bool      `json:"complete"`
	Issues                []string  `json:"issues,omitempty"`
	ExecutionIDs          []string  `json:"execution_ids"`
	Episodes              []Episode `json:"episodes,omitempty"`
	FillCount             int       `json:"fill_count"`
}

// Value marks the position. A position with open lots and no close mark, or
// opening inventory without a prior close mark, is incomplete: realized P&L
// and fees are still reported but unrealized and net are not.
func (p *Position) Value(markTicks int64, hasMark bool) Valuation {
	v := Valuation{
		Key:                  p.Key,
		OpenQty:              p.OpenQty(),
		RealizedMinor:        p.RealizedMinor,
		FeesMinor:            p.FeesMinor,
		PriorUnrealizedMinor: p.PriorUnrealizedMinor,
		Complete:             true,
		ExecutionIDs:         append([]string(nil), p.ExecutionIDs...),
		Episodes:             append([]Episode(nil), p.Episodes...),
		FillCount:            p.FillCount,
	}
	if p.PriorMarkMissing {
		v.Complete = false
		v.Issues = append(v.Issues, "opening inventory has no prior close mark")
	}
	switch {
	case v.OpenQty != 0 && !hasMark:
		v.Complete = false
		v.Issues = append(v.Issues, fmt.Sprintf("open position of %d contract(s) has no close mark", v.OpenQty))
	case hasMark:
		for _, lot := range p.Lots {
			diff, ok := sub(markTicks, lot.PriceTicks)
			var u int64
			if ok {
				u, ok = mul3(lot.Qty, diff, p.TickValueMinor)
			}
			if ok {
				v.UnrealizedMinor, ok = add(v.UnrealizedMinor, u)
			}
			if !ok {
				v.Complete = false
				v.Issues = append(v.Issues, "unrealized value overflows int64")
				break
			}
		}
	}
	if v.Complete {
		v.UnrealizedChangeMinor = v.UnrealizedMinor - v.PriorUnrealizedMinor
		v.NetMinor = v.RealizedMinor + v.UnrealizedChangeMinor - v.FeesMinor
	} else {
		v.UnrealizedMinor = 0
	}
	return v
}

func sign(x int64) int64 {
	switch {
	case x > 0:
		return 1
	case x < 0:
		return -1
	}
	return 0
}

func abs(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

func mul(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, true
	}
	if (a == -1 && b == math.MinInt64) || (b == -1 && a == math.MinInt64) {
		return 0, false
	}
	c := a * b
	if c/b != a {
		return 0, false
	}
	return c, true
}

func mul3(a, b, c int64) (int64, bool) {
	ab, ok := mul(a, b)
	if !ok {
		return 0, false
	}
	return mul(ab, c)
}

func sub(a, b int64) (int64, bool) {
	c := a - b
	if (b < 0 && c < a) || (b > 0 && c > a) {
		return 0, false
	}
	return c, true
}

func add(a, b int64) (int64, bool) {
	c := a + b
	if (b > 0 && c < a) || (b < 0 && c > a) {
		return 0, false
	}
	return c, true
}
