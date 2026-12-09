package report

import (
	"sort"
	"time"

	"github.com/testsabirweb/DeskTape/internal/dataset"
	"github.com/testsabirweb/DeskTape/internal/ledger"
)

// EquityPoint is the desk's daily net P&L marked at one event time.
type EquityPoint struct {
	Time     string `json:"time"`
	NetMinor int64  `json:"net_minor"`
	Complete bool   `json:"complete"`
}

// Contribution is one trader, strategy or instrument's change in net P&L
// across a drawdown interval.
type Contribution struct {
	Name        string `json:"name"`
	ChangeMinor int64  `json:"change_minor"`
}

// Drawdown is the largest peak-to-trough move of the marked desk equity.
type Drawdown struct {
	PeakTime     string         `json:"peak_time"`
	TroughTime   string         `json:"trough_time"`
	PeakMinor    int64          `json:"peak_minor"`
	TroughMinor  int64          `json:"trough_minor"`
	AmountMinor  int64          `json:"amount_minor"`
	Complete     bool           `json:"complete"`
	ByTrader     []Contribution `json:"by_trader"`
	ByStrategy   []Contribution `json:"by_strategy"`
	ByInstrument []Contribution `json:"by_instrument"`

	MarketMoves          []MarketMove      `json:"market_moves,omitempty"`
	Exposure             []ExposureRow     `json:"exposure_at_peak,omitempty"`
	ExposureByUnderlying []ExposureSummary `json:"exposure_by_underlying,omitempty"`
	ExposureChange       []ExposureSummary `json:"exposure_change_by_underlying,omitempty"`
	IntervalFills        []IntervalFill    `json:"fills_in_interval,omitempty"`
	IntervalFeesMinor    int64             `json:"interval_fees_minor"`
	TraderParticipants   []Participant     `json:"trader_participants,omitempty"`
	StrategyParticipants []Participant     `json:"strategy_participants,omitempty"`
}

// Participant says whether a trader or strategy held at the peak, traded
// inside the interval, and what its net P&L change was. A strategy that
// entered after the peak still appears here.
type Participant struct {
	Name        string `json:"name"`
	HeldAtPeak  bool   `json:"held_at_peak"`
	Fills       int    `json:"fills_in_interval"`
	Qty         int64  `json:"quantity_traded"`
	ChangeMinor int64  `json:"change_minor"`
}

// MarketMove is the move of one instrument's mark across the interval.
type MarketMove struct {
	Instrument  string `json:"instrument"`
	Underlying  string `json:"underlying"`
	PeakTicks   int64  `json:"peak_ticks"`
	TroughTicks int64  `json:"trough_ticks"`
	ChangeTicks int64  `json:"change_ticks"`
}

// ExposureRow is one position held at the peak, valued at the peak mark.
type ExposureRow struct {
	Trader        string `json:"trader"`
	Strategy      string `json:"strategy"`
	Instrument    string `json:"instrument"`
	Underlying    string `json:"underlying"`
	OpenQty       int64  `json:"open_qty"`
	MarkTicks     int64  `json:"mark_ticks,omitempty"`
	NotionalMinor int64  `json:"notional_minor"`
	Priced        bool   `json:"priced"`
}

// ExposureSummary is signed and gross notional by underlying at the peak.
type ExposureSummary struct {
	Underlying         string `json:"underlying"`
	NetNotionalMinor   int64  `json:"net_notional_minor"`
	GrossNotionalMinor int64  `json:"gross_notional_minor"`
}

// IntervalFill is a fill inside the drawdown interval.
type IntervalFill struct {
	Time       string `json:"time"`
	Trader     string `json:"trader"`
	Strategy   string `json:"strategy"`
	Instrument string `json:"instrument"`
	Side       string `json:"side"`
	Qty        int64  `json:"qty"`
	PriceTicks int64  `json:"price_ticks"`
	FeeMinor   int64  `json:"fee_minor"`
}

type equitySample struct {
	t            time.Time
	net          int64
	complete     bool
	byTrader     map[string]int64
	byStrategy   map[string]int64
	byInstrument map[string]int64
	openQty      map[ledger.Key]int64
	marks        map[string]int64
}

// buildEquity replays the session and values the desk at every fill and
// every timestamped mark, using the latest mark for each instrument at or
// before that time. Closing marks without a timestamp are deliberately not
// used: they would leak the end of the session into earlier times.
//
// Each sample rebuilds the ledger from the opening inventory. That is
// quadratic but exact, and these sessions are small; step 2's replay engine
// replaces it for large inputs.
func buildEquity(ds *dataset.Dataset) ([]equitySample, error) {
	points := ds.MarkPoints()

	seen := make(map[time.Time]struct{}, len(ds.Fills)+len(points))
	var times []time.Time
	add := func(t time.Time) {
		if _, ok := seen[t]; ok {
			return
		}
		seen[t] = struct{}{}
		times = append(times, t)
	}
	for _, f := range ds.Fills {
		add(f.Time())
	}
	for _, p := range points {
		add(p.Time)
	}
	if closeTs, ok := ds.SessionClose(); ok {
		add(closeTs)
	}
	sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })

	samples := make([]equitySample, 0, len(times))
	for _, t := range times {
		l, err := ds.NewLedger()
		if err != nil {
			return nil, err
		}
		for _, f := range ds.Fills {
			if f.Time().After(t) {
				break
			}
			if err := ds.ApplyFill(l, f); err != nil {
				return nil, err
			}
		}
		marks := make(map[string]int64, len(points))
		for _, p := range points {
			if p.Time.After(t) {
				break
			}
			marks[p.Instrument] = p.Ticks
		}
		if closeTs, ok := ds.SessionClose(); ok && !t.Before(closeTs) {
			for inst, px := range ds.CloseMarks() {
				marks[inst] = px
			}
		}
		s := equitySample{
			t:            t,
			complete:     true,
			byTrader:     map[string]int64{},
			byStrategy:   map[string]int64{},
			byInstrument: map[string]int64{},
			openQty:      map[ledger.Key]int64{},
			marks:        marks,
		}
		for _, pos := range l.Positions() {
			s.openQty[pos.Key] = pos.OpenQty()
			mark, hasMark := marks[pos.Key.Instrument]
			v := pos.Value(mark, hasMark)
			if !v.Complete {
				s.complete = false
				continue
			}
			s.net += v.NetMinor
			s.byTrader[pos.Key.Trader] += v.NetMinor
			s.byStrategy[pos.Key.Strategy] += v.NetMinor
			s.byInstrument[pos.Key.Instrument] += v.NetMinor
		}
		samples = append(samples, s)
	}
	return samples, nil
}

// computeDrawdown returns the equity curve and the largest peak-to-trough
// move between two complete samples.
func computeDrawdown(samples []equitySample) ([]EquityPoint, *Drawdown, int, int) {
	curve := make([]EquityPoint, len(samples))
	for i, s := range samples {
		curve[i] = EquityPoint{Time: formatTime(s.t), NetMinor: s.net, Complete: s.complete}
	}
	if len(samples) < 2 {
		return curve, nil, -1, -1
	}

	peak := -1
	best := int64(0)
	peakIdx, troughIdx := -1, -1
	for j := range samples {
		if !samples[j].complete {
			continue
		}
		if peak == -1 || samples[j].net > samples[peak].net {
			peak = j
		}
		if peak == j {
			continue
		}
		if dd := samples[peak].net - samples[j].net; dd > best {
			best = dd
			peakIdx, troughIdx = peak, j
		}
	}
	if peakIdx < 0 || best <= 0 {
		return curve, nil, -1, -1
	}

	dd := &Drawdown{
		PeakTime:     formatTime(samples[peakIdx].t),
		TroughTime:   formatTime(samples[troughIdx].t),
		PeakMinor:    samples[peakIdx].net,
		TroughMinor:  samples[troughIdx].net,
		AmountMinor:  best,
		Complete:     true,
		ByTrader:     diff(samples[peakIdx].byTrader, samples[troughIdx].byTrader),
		ByStrategy:   diff(samples[peakIdx].byStrategy, samples[troughIdx].byStrategy),
		ByInstrument: diff(samples[peakIdx].byInstrument, samples[troughIdx].byInstrument),
	}
	for k := peakIdx; k <= troughIdx; k++ {
		if !samples[k].complete {
			dd.Complete = false
			break
		}
	}
	return curve, dd, peakIdx, troughIdx
}

// annotateInterval adds the positions held at the peak, the market move
// and the fills inside the interval.
func annotateInterval(dd *Drawdown, ds *dataset.Dataset, samples []equitySample, peakIdx, troughIdx int) {
	peak, trough := samples[peakIdx], samples[troughIdx]
	inst := make(map[string]dataset.Instrument, len(ds.Instruments))
	for _, in := range ds.Instruments {
		inst[in.ID] = in
	}

	for id, px := range peak.marks {
		tp, ok := trough.marks[id]
		if !ok {
			continue
		}
		dd.MarketMoves = append(dd.MarketMoves, MarketMove{
			Instrument: id, Underlying: inst[id].Underlying,
			PeakTicks: px, TroughTicks: tp, ChangeTicks: tp - px,
		})
	}
	sort.Slice(dd.MarketMoves, func(i, j int) bool { return dd.MarketMoves[i].Instrument < dd.MarketMoves[j].Instrument })

	byUnderlying := map[string]*ExposureSummary{}
	for key, qty := range peak.openQty {
		if qty == 0 {
			continue
		}
		row := ExposureRow{
			Trader: key.Trader, Strategy: key.Strategy, Instrument: key.Instrument,
			Underlying: inst[key.Instrument].Underlying, OpenQty: qty,
		}
		if px, ok := peak.marks[key.Instrument]; ok {
			row.MarkTicks = px
			row.NotionalMinor = qty * px * inst[key.Instrument].TickValueMinor
			row.Priced = true
		}
		dd.Exposure = append(dd.Exposure, row)
		if !row.Priced {
			continue
		}
		sum := byUnderlying[row.Underlying]
		if sum == nil {
			sum = &ExposureSummary{Underlying: row.Underlying}
			byUnderlying[row.Underlying] = sum
		}
		sum.NetNotionalMinor += row.NotionalMinor
		if row.NotionalMinor < 0 {
			sum.GrossNotionalMinor -= row.NotionalMinor
		} else {
			sum.GrossNotionalMinor += row.NotionalMinor
		}
	}
	sort.Slice(dd.Exposure, func(i, j int) bool {
		a, b := dd.Exposure[i], dd.Exposure[j]
		if a.Trader != b.Trader {
			return a.Trader < b.Trader
		}
		if a.Strategy != b.Strategy {
			return a.Strategy < b.Strategy
		}
		return a.Instrument < b.Instrument
	})
	for _, sum := range byUnderlying {
		dd.ExposureByUnderlying = append(dd.ExposureByUnderlying, *sum)
	}
	sort.Slice(dd.ExposureByUnderlying, func(i, j int) bool {
		return dd.ExposureByUnderlying[i].Underlying < dd.ExposureByUnderlying[j].Underlying
	})

	// Signed exposure at the trough, then the change across the interval.
	troughByUnderlying, troughGross := map[string]int64{}, map[string]int64{}
	for key, qty := range trough.openQty {
		if qty == 0 {
			continue
		}
		px, ok := trough.marks[key.Instrument]
		if !ok {
			continue
		}
		u, n := inst[key.Instrument].Underlying, qty*px*inst[key.Instrument].TickValueMinor
		troughByUnderlying[u] += n
		if n < 0 {
			n = -n
		}
		troughGross[u] += n
	}
	peakByUnderlying, peakGross := map[string]int64{}, map[string]int64{}
	for _, e := range dd.ExposureByUnderlying {
		peakByUnderlying[e.Underlying] = e.NetNotionalMinor
		peakGross[e.Underlying] = e.GrossNotionalMinor
	}
	seen := map[string]bool{}
	for u := range peakByUnderlying {
		seen[u] = true
	}
	for u := range troughByUnderlying {
		seen[u] = true
	}
	for u := range seen {
		dd.ExposureChange = append(dd.ExposureChange, ExposureSummary{
			Underlying:         u,
			NetNotionalMinor:   troughByUnderlying[u] - peakByUnderlying[u],
			GrossNotionalMinor: troughGross[u] - peakGross[u],
		})
	}
	sort.Slice(dd.ExposureChange, func(i, j int) bool {
		return dd.ExposureChange[i].Underlying < dd.ExposureChange[j].Underlying
	})

	for _, f := range ds.Fills {
		if f.Time().After(peak.t) && !f.Time().After(trough.t) {
			dd.IntervalFeesMinor += f.FeeMinor
			dd.IntervalFills = append(dd.IntervalFills, IntervalFill{
				Time: formatTime(f.Time()), Trader: f.Trader, Strategy: f.Strategy,
				Instrument: f.Instrument, Side: f.Side, Qty: f.Qty,
				PriceTicks: f.PriceTicks, FeeMinor: f.FeeMinor,
			})
		}
	}
	dd.TraderParticipants = buildParticipants(peak.openQty, dd.IntervalFills, dd.ByTrader, func(k ledger.Key) string { return k.Trader })
	dd.StrategyParticipants = buildParticipants(peak.openQty, dd.IntervalFills, dd.ByStrategy, func(k ledger.Key) string { return k.Strategy })
}

func buildParticipants(qty map[ledger.Key]int64, fills []IntervalFill, change []Contribution, name func(ledger.Key) string) []Participant {
	idx := map[string]*Participant{}
	get := func(n string) *Participant {
		p := idx[n]
		if p == nil {
			p = &Participant{Name: n}
			idx[n] = p
		}
		return p
	}
	for k, q := range qty {
		if q != 0 {
			get(name(k)).HeldAtPeak = true
		}
	}
	for _, f := range fills {
		p := get(name(ledger.Key{Trader: f.Trader, Strategy: f.Strategy, Instrument: f.Instrument}))
		p.Fills++
		p.Qty += f.Qty
	}
	for _, c := range change {
		get(c.Name).ChangeMinor = c.ChangeMinor
	}
	out := make([]Participant, 0, len(idx))
	for _, p := range idx {
		if !p.HeldAtPeak && p.Fills == 0 {
			continue // flat and never traded: contributed only through valuation noise
		}
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// diff ranks the change in each group from peak to trough, largest loss
// first. Groups present at either end appear, so a trader who was flat
// going in still shows a zero contribution.
func diff(peak, trough map[string]int64) []Contribution {
	seen := make(map[string]struct{}, len(peak)+len(trough))
	var names []string
	for k := range peak {
		seen[k] = struct{}{}
		names = append(names, k)
	}
	for k := range trough {
		if _, ok := seen[k]; !ok {
			names = append(names, k)
		}
	}
	out := make([]Contribution, 0, len(names))
	for _, k := range names {
		out = append(out, Contribution{Name: k, ChangeMinor: trough[k] - peak[k]})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ChangeMinor != out[j].ChangeMinor {
			return out[i].ChangeMinor < out[j].ChangeMinor
		}
		return out[i].Name < out[j].Name
	})
	return out
}
