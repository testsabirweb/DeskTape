// Package dataset loads a versioned desk dataset (instruments, opening
// inventory, fills, marks and allocated capital) from JSON, validates it and
// turns it into a reference ledger.
//
// Load is idempotent: importing the same file twice yields the same events.
// A fill listed twice with identical content is dropped and counted; the
// same execution ID with different content is an error. A fill may name an
// earlier execution in "corrects", which removes the corrected execution.
package dataset

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/testsabirweb/DeskTape/internal/ledger"
)

// Labels distinguish synthetic inputs from observed ones. Every report must
// carry one.
const (
	LabelSynthetic = "synthetic"
	LabelObserved  = "observed"
)

// UnknownStrategy is the strategy tag used when an order carries none.
const UnknownStrategy = "UNKNOWN"

// Dataset is the on-disk JSON document.
type Dataset struct {
	Version        string       `json:"version"`
	Seed           *int64       `json:"seed,omitempty"`
	Label          string       `json:"label"`
	Source         string       `json:"source,omitempty"`
	Firm           string       `json:"firm,omitempty"`
	Desk           string       `json:"desk,omitempty"`
	Venue          string       `json:"venue,omitempty"`
	ExecSession    string       `json:"exec_session,omitempty"`
	Currency       string       `json:"currency"`
	Instruments    []Instrument `json:"instruments"`
	Opening        []Opening    `json:"opening,omitempty"`
	Marks          []Mark       `json:"marks,omitempty"`
	Capital        []Capital    `json:"capital,omitempty"`
	Shocks         []Shock      `json:"shocks,omitempty"`
	Fills          []Fill       `json:"fills"`
	SessionCloseTs string       `json:"session_close,omitempty"`

	sessionClose time.Time

	// Derived counts, not part of the file.
	DuplicatesDropped    int `json:"-"`
	CorrectionsApplied   int `json:"-"`
	UnknownStrategyFills int `json:"-"`
}

// Instrument mirrors the instrument data contract.
type Instrument struct {
	ID             string `json:"id"`
	Underlying     string `json:"underlying"`
	Expiry         string `json:"expiry,omitempty"`
	TickSize       string `json:"tick_size,omitempty"`
	TickValueMinor int64  `json:"tick_value_minor"`
	Currency       string `json:"currency"`
}

// Opening is inventory carried from the prior session.
type Opening struct {
	LotID          string `json:"lot_id"`
	Trader         string `json:"trader"`
	Strategy       string `json:"strategy"`
	Instrument     string `json:"instrument"`
	Qty            int64  `json:"qty"`
	CostTicks      int64  `json:"cost_ticks"`
	PriorMarkTicks *int64 `json:"prior_mark_ticks,omitempty"`
}

// Mark is one mark for an instrument. A mark with a timestamp joins the
// session timeline; an untimestamped mark is a closing mark. The last mark
// listed for an instrument (by file order) is used for the close.
type Mark struct {
	Instrument string `json:"instrument"`
	MarkTicks  int64  `json:"mark_ticks"`
	Ts         string `json:"ts,omitempty"`

	ts time.Time
}

// MarkPoint is a timestamped mark in session order.
type MarkPoint struct {
	Instrument string
	Ticks      int64
	Time       time.Time
}

// Shock is a specified price move applied to closing positions.
type Shock struct {
	Name  string      `json:"name,omitempty"`
	Moves []ShockMove `json:"moves"`
}

// ShockMove is one instrument's specified tick move.
type ShockMove struct {
	Instrument  string `json:"instrument"`
	ChangeTicks int64  `json:"change_ticks"`
}

// Capital is the capital allocated to a trader for the session.
type Capital struct {
	Trader       string `json:"trader"`
	CapitalMinor int64  `json:"capital_minor"`
}

// Fill is one execution. Corrects names an earlier execution it replaces.
type Fill struct {
	SourceEventID string `json:"source_event_id"`
	ExecutionID   string `json:"execution_id"`
	OrderID       string `json:"order_id"`
	Trader        string `json:"trader"`
	Strategy      string `json:"strategy"`
	Instrument    string `json:"instrument"`
	Side          string `json:"side"`
	Qty           int64  `json:"qty"`
	PriceTicks    int64  `json:"price_ticks"`
	FeeMinor      int64  `json:"fee_minor"`
	Ts            string `json:"ts"`
	Corrects      string `json:"corrects,omitempty"`

	ts time.Time
}

// Load reads and validates a dataset, normalising strategy tags, dropping
// identical duplicate executions and applying corrections.
func Load(path string) (*Dataset, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Decode(f)
}

// Decode parses a dataset from r.
func Decode(r io.Reader) (*Dataset, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var d Dataset
	if err := dec.Decode(&d); err != nil {
		return nil, fmt.Errorf("parse dataset: %w", err)
	}
	if dec.More() {
		return nil, fmt.Errorf("parse dataset: trailing content after JSON document")
	}
	if err := d.prepare(); err != nil {
		return nil, err
	}
	return &d, nil
}

func (d *Dataset) prepare() error {
	if d.Version == "" {
		return fmt.Errorf("version is required")
	}
	if d.Label != LabelSynthetic && d.Label != LabelObserved {
		return fmt.Errorf("label %q must be %q or %q", d.Label, LabelSynthetic, LabelObserved)
	}
	if d.Label == LabelObserved && d.Source == "" {
		return fmt.Errorf("an observed dataset must name its source")
	}
	if d.Currency == "" {
		return fmt.Errorf("currency is required")
	}
	if len(d.Instruments) == 0 {
		return fmt.Errorf("at least one instrument is required")
	}
	instruments := make(map[string]Instrument, len(d.Instruments))
	for i, in := range d.Instruments {
		if in.ID == "" {
			return fmt.Errorf("instruments[%d]: id is required", i)
		}
		if _, dup := instruments[in.ID]; dup {
			return fmt.Errorf("instruments[%d]: duplicate id %q", i, in.ID)
		}
		if in.TickValueMinor <= 0 {
			return fmt.Errorf("instrument %q: tick_value_minor must be positive", in.ID)
		}
		if in.Currency != d.Currency {
			return fmt.Errorf("instrument %q: currency %q differs from dataset currency %q", in.ID, in.Currency, d.Currency)
		}
		instruments[in.ID] = in
	}
	lastMarkTs := map[string]time.Time{}
	shockNames := map[string]bool{}
	for i := range d.Shocks {
		sh := &d.Shocks[i]
		if sh.Name == "" {
			sh.Name = fmt.Sprintf("shock %d", i+1)
		}
		if shockNames[sh.Name] {
			return fmt.Errorf("shocks[%d]: duplicate name %q", i, sh.Name)
		}
		shockNames[sh.Name] = true
		if len(sh.Moves) == 0 {
			return fmt.Errorf("shock %q: at least one move is required", sh.Name)
		}
		seen := map[string]bool{}
		for j, m := range sh.Moves {
			if _, ok := instruments[m.Instrument]; !ok {
				return fmt.Errorf("shock %q move %d: unknown instrument %q", sh.Name, j, m.Instrument)
			}
			if seen[m.Instrument] {
				return fmt.Errorf("shock %q: duplicate move for %q", sh.Name, m.Instrument)
			}
			seen[m.Instrument] = true
		}
	}
	for i := range d.Marks {
		m := &d.Marks[i]
		if _, ok := instruments[m.Instrument]; !ok {
			return fmt.Errorf("marks[%d]: unknown instrument %q", i, m.Instrument)
		}
		if m.Ts == "" {
			continue
		}
		ts, err := time.Parse(time.RFC3339, m.Ts)
		if err != nil {
			return fmt.Errorf("marks[%d] (%s): ts must be RFC3339: %w", i, m.Instrument, err)
		}
		m.ts = ts.UTC()
		if prev, ok := lastMarkTs[m.Instrument]; ok && m.ts.Before(prev) {
			return fmt.Errorf("mark for %s at %s is before the previous mark at %s; marks must be in time order",
				m.Instrument, m.ts.Format(time.RFC3339), prev.Format(time.RFC3339))
		}
		lastMarkTs[m.Instrument] = m.ts
	}
	seenCapital := map[string]bool{}
	for i, c := range d.Capital {
		if c.Trader == "" {
			return fmt.Errorf("capital[%d]: trader is required", i)
		}
		if c.CapitalMinor < 0 {
			return fmt.Errorf("capital[%d]: capital_minor must be non-negative", i)
		}
		if seenCapital[c.Trader] {
			return fmt.Errorf("capital[%d]: duplicate trader %q", i, c.Trader)
		}
		seenCapital[c.Trader] = true
	}
	if d.SessionCloseTs != "" {
		ts, err := time.Parse(time.RFC3339, d.SessionCloseTs)
		if err != nil {
			return fmt.Errorf("session_close must be RFC3339: %w", err)
		}
		d.sessionClose = ts.UTC()
	}
	seenLot := map[string]bool{}
	for i, o := range d.Opening {
		if o.LotID == "" || o.Trader == "" || o.Instrument == "" {
			return fmt.Errorf("opening[%d]: lot_id, trader and instrument are required", i)
		}
		if o.Qty == 0 {
			return fmt.Errorf("opening[%d] (%s): qty must be non-zero", i, o.LotID)
		}
		if _, ok := instruments[o.Instrument]; !ok {
			return fmt.Errorf("opening[%d] (%s): unknown instrument %q", i, o.LotID, o.Instrument)
		}
		if seenLot[o.LotID] {
			return fmt.Errorf("opening[%d]: duplicate lot_id %q", i, o.LotID)
		}
		seenLot[o.LotID] = true
	}

	for i := range d.Opening {
		if strings.TrimSpace(d.Opening[i].Strategy) == "" {
			d.Opening[i].Strategy = UnknownStrategy
		} else {
			d.Opening[i].Strategy = strings.TrimSpace(d.Opening[i].Strategy)
		}
	}

	for i := range d.Fills {
		f := &d.Fills[i]
		where := fmt.Sprintf("fills[%d]", i)
		if f.ExecutionID == "" {
			return fmt.Errorf("%s: execution_id is required", where)
		}
		where = fmt.Sprintf("fill %s", f.ExecutionID)
		if f.SourceEventID == "" || f.OrderID == "" || f.Trader == "" {
			return fmt.Errorf("%s: source_event_id, order_id and trader are required", where)
		}
		if _, ok := instruments[f.Instrument]; !ok {
			return fmt.Errorf("%s: unknown instrument %q", where, f.Instrument)
		}
		if _, err := ledger.ParseSide(f.Side); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		if f.Qty <= 0 {
			return fmt.Errorf("%s: qty must be positive", where)
		}
		if f.FeeMinor < 0 {
			return fmt.Errorf("%s: fee_minor must be non-negative", where)
		}
		f.Strategy = strings.TrimSpace(f.Strategy)
		if f.Strategy == "" {
			f.Strategy = UnknownStrategy
		}
		ts, err := time.Parse(time.RFC3339, f.Ts)
		if err != nil {
			return fmt.Errorf("%s: ts must be RFC3339: %w", where, err)
		}
		f.ts = ts.UTC()
	}

	if err := d.dedupeAndCorrect(); err != nil {
		return err
	}

	d.UnknownStrategyFills = 0
	for _, f := range d.Fills {
		if f.Strategy == UnknownStrategy {
			d.UnknownStrategyFills++
		}
	}

	for i := 1; i < len(d.Fills); i++ {
		if d.Fills[i].ts.Before(d.Fills[i-1].ts) {
			return fmt.Errorf("fill %s is timestamped %s, before previous fill %s at %s; fills must be in time order",
				d.Fills[i].ExecutionID, d.Fills[i].ts.Format(time.RFC3339),
				d.Fills[i-1].ExecutionID, d.Fills[i-1].ts.Format(time.RFC3339))
		}
	}
	return nil
}

func (d *Dataset) dedupeAndCorrect() error {
	type entry struct {
		fill  Fill
		index int
	}
	byID := make(map[string]entry, len(d.Fills))
	order := make([]entry, 0, len(d.Fills))
	for _, f := range d.Fills {
		if prev, ok := byID[f.ExecutionID]; ok {
			if !sameFill(prev.fill, f) {
				return fmt.Errorf("execution %s appears twice with different content", f.ExecutionID)
			}
			d.DuplicatesDropped++
			continue
		}
		e := entry{fill: f, index: len(order)}
		byID[f.ExecutionID] = e
		order = append(order, e)
	}

	corrected := map[string]bool{}
	drop := map[string]bool{}
	for _, e := range order {
		if e.fill.Corrects == "" {
			continue
		}
		target, ok := byID[e.fill.Corrects]
		if !ok {
			return fmt.Errorf("execution %s corrects unknown execution %s", e.fill.ExecutionID, e.fill.Corrects)
		}
		if target.fill.Corrects != "" {
			return fmt.Errorf("execution %s corrects %s, which is itself a correction; correction chains are not supported",
				e.fill.ExecutionID, e.fill.Corrects)
		}
		if corrected[target.fill.ExecutionID] {
			return fmt.Errorf("execution %s is corrected more than once", target.fill.ExecutionID)
		}
		corrected[target.fill.ExecutionID] = true
		drop[target.fill.ExecutionID] = true
		d.CorrectionsApplied++
	}
	if d.CorrectionsApplied == 0 {
		d.Fills = d.Fills[:0]
		for _, e := range order {
			d.Fills = append(d.Fills, e.fill)
		}
		return nil
	}
	d.Fills = d.Fills[:0]
	for _, e := range order {
		if !drop[e.fill.ExecutionID] {
			d.Fills = append(d.Fills, e.fill)
		}
	}
	return nil
}

func sameFill(a, b Fill) bool {
	a.ts, b.ts = time.Time{}, time.Time{}
	return a == b
}

// NewLedger returns a ledger over the dataset instruments with opening
// inventory loaded and no fills applied.
func (d *Dataset) NewLedger() (*ledger.Ledger, error) {
	instruments := make(map[string]ledger.Instrument, len(d.Instruments))
	for _, in := range d.Instruments {
		instruments[in.ID] = ledger.Instrument{
			ID:             in.ID,
			Underlying:     in.Underlying,
			TickValueMinor: in.TickValueMinor,
			Currency:       in.Currency,
		}
	}
	l := ledger.New(instruments)
	for _, o := range d.Opening {
		op := ledger.Opening{
			LotID:        o.LotID,
			Key:          ledger.Key{Trader: o.Trader, Strategy: o.Strategy, Instrument: o.Instrument},
			Qty:          o.Qty,
			CostTicks:    o.CostTicks,
			HasPriorMark: o.PriorMarkTicks != nil,
		}
		if op.Key.Strategy == "" {
			op.Key.Strategy = UnknownStrategy
		}
		if o.PriorMarkTicks != nil {
			op.PriorMarkTicks = *o.PriorMarkTicks
		}
		if err := l.Open(op); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// ApplyFill applies one validated fill to l.
func (d *Dataset) ApplyFill(l *ledger.Ledger, f Fill) error {
	side, _ := ledger.ParseSide(f.Side) // validated in prepare
	return l.Apply(ledger.Fill{
		Key:         ledger.Key{Trader: f.Trader, Strategy: f.Strategy, Instrument: f.Instrument},
		Side:        side,
		Qty:         f.Qty,
		PriceTicks:  f.PriceTicks,
		FeeMinor:    f.FeeMinor,
		ExecutionID: f.ExecutionID,
		Timestamp:   f.ts,
	})
}

// CloseMarks returns the closing mark per instrument: the last mark listed
// for that instrument.
func (d *Dataset) CloseMarks() map[string]int64 {
	marks := make(map[string]int64, len(d.Marks))
	for _, m := range d.Marks {
		marks[m.Instrument] = m.MarkTicks
	}
	return marks
}

// MarkPoints returns the timestamped marks sorted by time. Untimestamped
// closing marks are not included: they must not leak backwards into the
// timeline.
func (d *Dataset) MarkPoints() []MarkPoint {
	var pts []MarkPoint
	for _, m := range d.Marks {
		if m.Ts == "" {
			continue
		}
		pts = append(pts, MarkPoint{Instrument: m.Instrument, Ticks: m.MarkTicks, Time: m.ts})
	}
	sort.SliceStable(pts, func(i, j int) bool { return pts[i].Time.Before(pts[j].Time) })
	return pts
}

// SessionClose returns the session close time, when supplied.
func (d *Dataset) SessionClose() (time.Time, bool) {
	return d.sessionClose, !d.sessionClose.IsZero()
}

// Time is the execution timestamp in UTC.
func (f Fill) Time() time.Time { return f.ts }

// Ledger builds the reference ledger, applying opening inventory then fills
// in time order. It also returns the closing mark per instrument.
func (d *Dataset) Ledger() (*ledger.Ledger, map[string]int64, error) {
	l, err := d.NewLedger()
	if err != nil {
		return nil, nil, err
	}
	for _, f := range d.Fills {
		if err := d.ApplyFill(l, f); err != nil {
			return nil, nil, err
		}
	}
	return l, d.CloseMarks(), nil
}
