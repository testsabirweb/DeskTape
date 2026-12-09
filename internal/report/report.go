// Package report builds the desk closing report from a dataset and renders
// it as JSON or text. Official totals are computed here, never by the
// display layer.
package report

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/testsabirweb/DeskTape/internal/dataset"
)

// Close is the complete closing report.
type Close struct {
	DatasetVersion      string        `json:"dataset_version"`
	Label               string        `json:"label"`
	Source              string        `json:"source,omitempty"`
	Scope               Scope         `json:"scope,omitempty"`
	Seed                *int64        `json:"seed,omitempty"`
	Currency            string        `json:"currency"`
	Fills               int           `json:"fills"`
	DuplicateExecutions int           `json:"duplicate_executions_dropped"`
	Corrections         int           `json:"corrections_applied"`
	Marks               []Mark        `json:"marks,omitempty"`
	Desk                Desk          `json:"desk"`
	Traders             []Trader      `json:"traders"`
	Strategies          []Strategy    `json:"strategies,omitempty"`
	Warnings            []string      `json:"warnings,omitempty"`
	Shocks              []Shock       `json:"specified_shocks,omitempty"`
	Reconciled          bool          `json:"reconciled"`
	Equity              []EquityPoint `json:"equity_curve,omitempty"`
}

// Shock is the hypothetical P&L change of closing positions under a
// specified set of instrument moves.
type Shock struct {
	Name         string         `json:"name"`
	Moves        []ShockMove    `json:"moves"`
	ChangeMinor  int64          `json:"change_minor"`
	ByTrader     []Contribution `json:"by_trader"`
	ByUnderlying []Contribution `json:"by_underlying"`
}

// ShockMove is one specified tick move and the mark it is relative to.
type ShockMove struct {
	Instrument  string `json:"instrument"`
	Underlying  string `json:"underlying"`
	ChangeTicks int64  `json:"change_ticks"`
	MarkTicks   int64  `json:"mark_ticks,omitempty"`
}

// Scope is the firm and desk the dataset belongs to.
type Scope struct {
	Firm string `json:"firm,omitempty"`
	Desk string `json:"desk,omitempty"`
}

// Mark is the closing mark used for one instrument.
type Mark struct {
	Instrument string `json:"instrument"`
	MarkTicks  int64  `json:"mark_ticks"`
}

// Desk totals. NetMinor = RealizedMinor + UnrealizedChangeMinor - FeesMinor.
type Desk struct {
	NetMinor               int64       `json:"net_minor"`
	RealizedMinor          int64       `json:"realized_minor"`
	UnrealizedChangeMinor  int64       `json:"unrealized_change_minor"`
	FeesMinor              int64       `json:"fees_minor"`
	Complete               bool        `json:"complete"`
	OpenPositions          int         `json:"open_positions"`
	LargestEpisode         *EpisodeRef `json:"largest_closed_episode,omitempty"`
	GrossProfitMinor       int64       `json:"gross_profit_minor"`
	ProfitConcentrationBps *int64      `json:"profit_concentration_bps,omitempty"`
	Drawdown               *Drawdown   `json:"drawdown,omitempty"`
}

// Trader is one trader's session result.
type Trader struct {
	Rank                  int              `json:"rank"`
	Trader                string           `json:"trader"`
	NetMinor              int64            `json:"net_minor"`
	RealizedMinor         int64            `json:"realized_minor"`
	UnrealizedChangeMinor int64            `json:"unrealized_change_minor"`
	FeesMinor             int64            `json:"fees_minor"`
	CapitalMinor          *int64           `json:"capital_minor,omitempty"`
	ReturnBps             *int64           `json:"return_bps,omitempty"`
	ReturnRank            *int             `json:"return_rank,omitempty"`
	Fills                 int              `json:"fills"`
	OpenQty               map[string]int64 `json:"open_qty,omitempty"`
	Complete              bool             `json:"complete"`
	Issues                []string         `json:"issues,omitempty"`
	BiggestWin            *EpisodeRef      `json:"biggest_closed_win,omitempty"`
	BiggestLoss           *EpisodeRef      `json:"biggest_closed_loss,omitempty"`
	Positions             []Position       `json:"positions"`
}

// Position is one account/strategy/instrument valued at the close.
type Position struct {
	Trader                string    `json:"trader"`
	Strategy              string    `json:"strategy"`
	Instrument            string    `json:"instrument"`
	OpenQty               int64     `json:"open_qty"`
	RealizedMinor         int64     `json:"realized_minor"`
	UnrealizedMinor       int64     `json:"unrealized_minor"`
	PriorUnrealizedMinor  int64     `json:"prior_unrealized_minor"`
	UnrealizedChangeMinor int64     `json:"unrealized_change_minor"`
	FeesMinor             int64     `json:"fees_minor"`
	NetMinor              int64     `json:"net_minor"`
	Complete              bool      `json:"complete"`
	Issues                []string  `json:"issues,omitempty"`
	FillCount             int       `json:"fills"`
	ExecutionIDs          []string  `json:"execution_ids"`
	Episodes              []Episode `json:"closed_episodes,omitempty"`
}

// Episode is a closed flat-to-flat holding period.
type Episode struct {
	Trader        string `json:"trader"`
	Strategy      string `json:"strategy"`
	Instrument    string `json:"instrument"`
	StartID       string `json:"start_id"`
	EndID         string `json:"end_id"`
	StartTime     string `json:"start_time,omitempty"`
	EndTime       string `json:"end_time,omitempty"`
	RealizedMinor int64  `json:"realized_minor"`
	FeesMinor     int64  `json:"fees_minor"`
	NetMinor      int64  `json:"net_minor"`
	MaxAbsQty     int64  `json:"max_abs_qty"`
}

// EpisodeRef is a pointer to the best or worst closed episode.
type EpisodeRef struct {
	Episode
}

// Strategy aggregates one strategy across traders.
type Strategy struct {
	Strategy              string `json:"strategy"`
	Traders               int    `json:"traders"`
	NetMinor              int64  `json:"net_minor"`
	RealizedMinor         int64  `json:"realized_minor"`
	UnrealizedChangeMinor int64  `json:"unrealized_change_minor"`
	FeesMinor             int64  `json:"fees_minor"`
	Fills                 int    `json:"fills"`
	Complete              bool   `json:"complete"`
}

// Build computes the closing report. It fails only on an internal
// reconciliation error: a mismatch means the aggregation is wrong.
func Build(ds *dataset.Dataset) (*Close, error) {
	l, marks, err := ds.Ledger()
	if err != nil {
		return nil, err
	}
	c := &Close{
		DatasetVersion:      ds.Version,
		Label:               ds.Label,
		Source:              ds.Source,
		Scope:               Scope{Firm: ds.Firm, Desk: ds.Desk},
		Seed:                ds.Seed,
		Currency:            ds.Currency,
		Fills:               len(ds.Fills),
		DuplicateExecutions: ds.DuplicatesDropped,
		Corrections:         ds.CorrectionsApplied,
	}
	for inst, ticks := range marks {
		c.Marks = append(c.Marks, Mark{Instrument: inst, MarkTicks: ticks})
	}
	sort.Slice(c.Marks, func(i, j int) bool { return c.Marks[i].Instrument < c.Marks[j].Instrument })

	capital := make(map[string]int64, len(ds.Capital))
	for _, cp := range ds.Capital {
		capital[cp.Trader] = cp.CapitalMinor
	}

	traders := map[string]*Trader{}
	var allEpisodes []Episode

	for _, p := range l.Positions() {
		mark, hasMark := marks[p.Key.Instrument]
		v := p.Value(mark, hasMark)
		pos := Position{
			Trader:                p.Key.Trader,
			Strategy:              p.Key.Strategy,
			Instrument:            p.Key.Instrument,
			OpenQty:               v.OpenQty,
			RealizedMinor:         v.RealizedMinor,
			UnrealizedMinor:       v.UnrealizedMinor,
			PriorUnrealizedMinor:  v.PriorUnrealizedMinor,
			UnrealizedChangeMinor: v.UnrealizedChangeMinor,
			FeesMinor:             v.FeesMinor,
			NetMinor:              v.NetMinor,
			Complete:              v.Complete,
			Issues:                v.Issues,
			FillCount:             v.FillCount,
			ExecutionIDs:          v.ExecutionIDs,
		}
		for _, e := range v.Episodes {
			ep := Episode{
				Trader:        p.Key.Trader,
				Strategy:      p.Key.Strategy,
				Instrument:    p.Key.Instrument,
				StartID:       e.StartID,
				EndID:         e.EndID,
				StartTime:     formatTime(e.StartTime),
				EndTime:       formatTime(e.EndTime),
				RealizedMinor: e.RealizedMinor,
				FeesMinor:     e.FeesMinor,
				NetMinor:      e.NetMinor(),
				MaxAbsQty:     e.MaxAbsQty,
			}
			pos.Episodes = append(pos.Episodes, ep)
			allEpisodes = append(allEpisodes, ep)
		}

		tr := traders[p.Key.Trader]
		if tr == nil {
			tr = &Trader{Trader: p.Key.Trader, Complete: true, OpenQty: map[string]int64{}}
			traders[p.Key.Trader] = tr
		}
		tr.Positions = append(tr.Positions, pos)
		tr.NetMinor += pos.NetMinor
		tr.RealizedMinor += pos.RealizedMinor
		tr.UnrealizedChangeMinor += pos.UnrealizedChangeMinor
		tr.FeesMinor += pos.FeesMinor
		tr.Fills += pos.FillCount
		if pos.OpenQty != 0 {
			tr.OpenQty[pos.Instrument] += pos.OpenQty
		}
		for _, ep := range pos.Episodes {
			ref := EpisodeRef{Episode: ep}
			if tr.BiggestWin == nil || ep.NetMinor > tr.BiggestWin.NetMinor {
				tr.BiggestWin = &ref
			}
			if tr.BiggestLoss == nil || ep.NetMinor < tr.BiggestLoss.NetMinor {
				tr.BiggestLoss = &ref
			}
		}
		if !pos.Complete {
			tr.Complete = false
			sawIssue := false
			for _, issue := range pos.Issues {
				tr.Issues = append(tr.Issues, fmt.Sprintf("%s/%s: %s", pos.Strategy, pos.Instrument, issue))
				sawIssue = true
			}
			if !sawIssue {
				tr.Issues = append(tr.Issues, fmt.Sprintf("%s/%s: valuation incomplete", pos.Strategy, pos.Instrument))
			}
		}
	}

	c.Traders = make([]Trader, 0, len(traders))
	for _, tr := range traders {
		if cap, ok := capital[tr.Trader]; ok {
			capCopy := cap
			tr.CapitalMinor = &capCopy
			if capCopy > 0 && tr.Complete {
				bps, ok := returnBps(tr.NetMinor, capCopy)
				if ok {
					tr.ReturnBps = &bps
				} else {
					tr.Issues = append(tr.Issues, "return on capital overflows int64")
				}
			}
		} else {
			tr.Issues = append(tr.Issues, "no allocated capital supplied; return not computed")
		}
		c.Traders = append(c.Traders, *tr)
	}
	sortTraders(c.Traders)
	assignReturnRanks(c.Traders)

	// Desk totals come from the positions, not from the traders; the two
	// aggregates are then required to agree.
	desk := Desk{Complete: true}
	for _, tr := range c.Traders {
		for _, pos := range tr.Positions {
			desk.NetMinor += pos.NetMinor
			desk.RealizedMinor += pos.RealizedMinor
			desk.UnrealizedChangeMinor += pos.UnrealizedChangeMinor
			desk.FeesMinor += pos.FeesMinor
			if pos.OpenQty != 0 {
				desk.OpenPositions++
			}
			if !pos.Complete {
				desk.Complete = false
			}
		}
	}
	for _, tr := range c.Traders {
		if tr.NetMinor != sumPositions(tr.Positions, func(p Position) int64 { return p.NetMinor }) ||
			tr.RealizedMinor != sumPositions(tr.Positions, func(p Position) int64 { return p.RealizedMinor }) ||
			tr.UnrealizedChangeMinor != sumPositions(tr.Positions, func(p Position) int64 { return p.UnrealizedChangeMinor }) ||
			tr.FeesMinor != sumPositions(tr.Positions, func(p Position) int64 { return p.FeesMinor }) {
			return nil, fmt.Errorf("reconciliation failed for trader %s: trader totals differ from component positions", tr.Trader)
		}
	}
	c.Desk = desk
	c.Reconciled = true

	// Strategy aggregation.
	strategies := map[string]*Strategy{}
	for _, tr := range c.Traders {
		for _, pos := range tr.Positions {
			s := strategies[pos.Strategy]
			if s == nil {
				s = &Strategy{Strategy: pos.Strategy, Complete: true}
				strategies[pos.Strategy] = s
			}
			s.NetMinor += pos.NetMinor
			s.RealizedMinor += pos.RealizedMinor
			s.UnrealizedChangeMinor += pos.UnrealizedChangeMinor
			s.FeesMinor += pos.FeesMinor
			s.Fills += pos.FillCount
			if !pos.Complete {
				s.Complete = false
			}
		}
	}
	strategyTraders := map[string]map[string]bool{}
	for _, tr := range c.Traders {
		for _, pos := range tr.Positions {
			m := strategyTraders[pos.Strategy]
			if m == nil {
				m = map[string]bool{}
				strategyTraders[pos.Strategy] = m
			}
			m[tr.Trader] = true
		}
	}
	for name, s := range strategies {
		s.Traders = len(strategyTraders[name])
		c.Strategies = append(c.Strategies, *s)
	}
	sort.Slice(c.Strategies, func(i, j int) bool {
		if c.Strategies[i].NetMinor != c.Strategies[j].NetMinor {
			return c.Strategies[i].NetMinor > c.Strategies[j].NetMinor
		}
		return c.Strategies[i].Strategy < c.Strategies[j].Strategy
	})

	// Profit concentration across closed episodes.
	var gross int64
	var largest *Episode
	for i := range allEpisodes {
		e := &allEpisodes[i]
		if e.NetMinor > 0 {
			gross += e.NetMinor
			if largest == nil || e.NetMinor > largest.NetMinor {
				largest = e
			}
		}
	}
	desk.GrossProfitMinor = gross
	if largest != nil {
		ref := EpisodeRef{Episode: *largest}
		desk.LargestEpisode = &ref
		if bps, ok := ratioBps(largest.NetMinor, gross); ok {
			desk.ProfitConcentrationBps = &bps
		}
	}
	c.Desk = desk

	samples, err := buildEquity(ds)
	if err != nil {
		return nil, err
	}
	var peakIdx, troughIdx int
	c.Equity, c.Desk.Drawdown, peakIdx, troughIdx = computeDrawdown(samples)
	if c.Desk.Drawdown != nil {
		annotateInterval(c.Desk.Drawdown, ds, samples, peakIdx, troughIdx)
	}

	if len(ds.Shocks) > 0 {
		inst := make(map[string]dataset.Instrument, len(ds.Instruments))
		for _, in := range ds.Instruments {
			inst[in.ID] = in
		}
		marks := ds.CloseMarks()
		for _, sh := range ds.Shocks {
			sr := Shock{Name: sh.Name}
			move := make(map[string]int64, len(sh.Moves))
			for _, m := range sh.Moves {
				move[m.Instrument] = m.ChangeTicks
				sr.Moves = append(sr.Moves, ShockMove{
					Instrument: m.Instrument, Underlying: inst[m.Instrument].Underlying,
					ChangeTicks: m.ChangeTicks, MarkTicks: marks[m.Instrument],
				})
			}
			byTrader := map[string]int64{}
			byUnderlying := map[string]int64{}
			for _, tr := range c.Traders {
				for _, pos := range tr.Positions {
					ch, ok := move[pos.Instrument]
					if !ok || pos.OpenQty == 0 {
						continue
					}
					delta := pos.OpenQty * ch * inst[pos.Instrument].TickValueMinor
					sr.ChangeMinor += delta
					byTrader[tr.Trader] += delta
					byUnderlying[inst[pos.Instrument].Underlying] += delta
				}
			}
			sr.ByTrader = rank(byTrader)
			sr.ByUnderlying = rank(byUnderlying)
			c.Shocks = append(c.Shocks, sr)
		}
	}

	if ds.UnknownStrategyFills > 0 {
		c.Warnings = append(c.Warnings, fmt.Sprintf("%d fill(s) carry no strategy tag and are grouped as %s", ds.UnknownStrategyFills, dataset.UnknownStrategy))
	}
	if ds.DuplicatesDropped > 0 {
		c.Warnings = append(c.Warnings, fmt.Sprintf("%d identical duplicate execution(s) ignored on import", ds.DuplicatesDropped))
	}
	if ds.CorrectionsApplied > 0 {
		c.Warnings = append(c.Warnings, fmt.Sprintf("%d execution correction(s) applied", ds.CorrectionsApplied))
	}
	if !desk.Complete {
		var open int
		for _, tr := range c.Traders {
			for _, pos := range tr.Positions {
				if !pos.Complete {
					open++
				}
			}
		}
		c.Warnings = append(c.Warnings, fmt.Sprintf("%d position(s) cannot be fully valued; desk totals are incomplete", open))
	}
	return c, nil
}

func sortTraders(ts []Trader) {
	sort.Slice(ts, func(i, j int) bool {
		if ts[i].NetMinor != ts[j].NetMinor {
			return ts[i].NetMinor > ts[j].NetMinor
		}
		return ts[i].Trader < ts[j].Trader
	})
	for i := range ts {
		ts[i].Rank = i + 1
	}
}

func assignReturnRanks(ts []Trader) {
	var ranked []*Trader
	for i := range ts {
		if ts[i].ReturnBps != nil {
			ranked = append(ranked, &ts[i])
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if *ranked[i].ReturnBps != *ranked[j].ReturnBps {
			return *ranked[i].ReturnBps > *ranked[j].ReturnBps
		}
		return ranked[i].Trader < ranked[j].Trader
	})
	for i, tr := range ranked {
		r := i + 1
		tr.ReturnRank = &r
	}
}

func sumPositions(ps []Position, f func(Position) int64) int64 {
	var s int64
	for _, p := range ps {
		s += f(p)
	}
	return s
}

func returnBps(net, capital int64) (int64, bool) {
	return ratioBps(net, capital)
}

// ratioBps returns num/den in basis points, rounded half away from zero.
// It refuses inputs whose scaled product would overflow int64.
func ratioBps(num, den int64) (int64, bool) {
	if den <= 0 || num == math.MinInt64 {
		return 0, false
	}
	neg := num < 0
	if neg {
		num = -num
	}
	if num > math.MaxInt64/10000 {
		return 0, false
	}
	scaled := num * 10000
	q, r := scaled/den, scaled%den
	if r >= den-r {
		q++
	}
	if neg {
		q = -q
	}
	return q, true
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// WriteJSON writes the report as indented JSON.
func WriteJSON(w io.Writer, c *Close) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = w.Write(b)
	return err
}

// WriteText writes the human-readable closing report.
func WriteText(w io.Writer, c *Close) error {
	bw := bufio.NewWriter(w)
	defer bw.Flush()

	header := "Desk close — " + c.Label + " input"
	if c.Seed != nil {
		header += " (seed " + strconv.FormatInt(*c.Seed, 10) + ")"
	}
	fmt.Fprintf(bw, "%s · dataset %s · %s\n", header, c.DatasetVersion, c.Currency)
	if c.Source != "" {
		fmt.Fprintf(bw, "Source: %s\n", c.Source)
	}
	if len(c.Marks) > 0 {
		var parts []string
		for _, m := range c.Marks {
			parts = append(parts, fmt.Sprintf("%s %d", m.Instrument, m.MarkTicks))
		}
		fmt.Fprintf(bw, "Closing marks (ticks): %s\n", strings.Join(parts, ", "))
	}
	fmt.Fprintf(bw, "Fills %d · duplicates ignored %d · corrections %d\n", c.Fills, c.DuplicateExecutions, c.Corrections)
	for _, warn := range c.Warnings {
		fmt.Fprintf(bw, "WARNING: %s\n", warn)
	}
	fmt.Fprintln(bw)

	tw := tabwriter.NewWriter(bw, 2, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "RANK\tTRADER\tNET\tREALIZED\tUNREAL Δ\tFEES\tRETURN\tFILLS\tOPEN")
	for _, tr := range c.Traders {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s\n",
			tr.Rank, tr.Trader,
			FormatMoney(tr.NetMinor, c.Currency),
			FormatMoney(tr.RealizedMinor, c.Currency),
			FormatMoney(tr.UnrealizedChangeMinor, c.Currency),
			FormatMoney(tr.FeesMinor, c.Currency),
			formatReturn(tr.ReturnBps),
			tr.Fills,
			openSummary(tr.OpenQty),
		)
	}
	if err := tw.Flush(); err != nil {
		return err
	}

	fmt.Fprintln(bw, "\nPositions")
	tw = tabwriter.NewWriter(bw, 2, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "TRADER\tSTRATEGY\tINSTRUMENT\tOPEN\tREALIZED\tUNREALIZED\tFEES\tNET\tSTATUS")
	for _, tr := range c.Traders {
		for _, pos := range tr.Positions {
			status := "complete"
			if !pos.Complete {
				status = "INCOMPLETE"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%+d\t%s\t%s\t%s\t%s\t%s\n",
				pos.Trader, pos.Strategy, pos.Instrument, pos.OpenQty,
				FormatMoney(pos.RealizedMinor, c.Currency),
				FormatMoney(pos.UnrealizedMinor, c.Currency),
				FormatMoney(pos.FeesMinor, c.Currency),
				FormatMoney(pos.NetMinor, c.Currency),
				status,
			)
		}
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, tr := range c.Traders {
		for _, pos := range tr.Positions {
			fmt.Fprintf(bw, "  %s/%s/%s fills: %s\n", pos.Trader, pos.Strategy, pos.Instrument, strings.Join(pos.ExecutionIDs, ", "))
			for _, e := range pos.Episodes {
				fmt.Fprintf(bw, "    episode %s→%s net %s (max %d contracts)\n",
					e.StartID, e.EndID, FormatMoney(e.NetMinor, c.Currency), e.MaxAbsQty)
			}
			for _, issue := range pos.Issues {
				fmt.Fprintf(bw, "    issue: %s\n", issue)
			}
		}
	}

	fmt.Fprintln(bw, "\nClosed episodes")
	tw = tabwriter.NewWriter(bw, 2, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "TRADER\tBEST CLOSED\tNET\tWORST CLOSED\tNET")
	for _, tr := range c.Traders {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
			tr.Trader,
			episodeLabel(tr.BiggestWin), episodeNet(tr.BiggestWin, c.Currency),
			episodeLabel(tr.BiggestLoss), episodeNet(tr.BiggestLoss, c.Currency),
		)
	}
	if err := tw.Flush(); err != nil {
		return err
	}

	if len(c.Strategies) > 0 {
		fmt.Fprintln(bw, "\nStrategies")
		tw = tabwriter.NewWriter(bw, 2, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "STRATEGY\tTRADERS\tNET\tFEES\tFILLS\tSTATUS")
		for _, s := range c.Strategies {
			status := "complete"
			if !s.Complete {
				status = "INCOMPLETE"
			}
			fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%d\t%s\n",
				s.Strategy, s.Traders, FormatMoney(s.NetMinor, c.Currency),
				FormatMoney(s.FeesMinor, c.Currency), s.Fills, status)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}

	deskLine := fmt.Sprintf("\nDesk net %s = realized %s + unrealized change %s − fees %s",
		FormatMoney(c.Desk.NetMinor, c.Currency),
		FormatMoney(c.Desk.RealizedMinor, c.Currency),
		FormatMoney(c.Desk.UnrealizedChangeMinor, c.Currency),
		FormatMoney(c.Desk.FeesMinor, c.Currency))
	if !c.Desk.Complete {
		deskLine += " (incomplete)"
	}
	fmt.Fprintln(bw, deskLine)
	if dd := c.Desk.Drawdown; dd != nil {
		fmt.Fprintf(bw, "Drawdown %s → %s: %s (peak %s, trough %s)",
			dd.PeakTime, dd.TroughTime,
			FormatMoney(dd.AmountMinor, c.Currency),
			FormatMoney(dd.PeakMinor, c.Currency),
			FormatMoney(dd.TroughMinor, c.Currency))
		if !dd.Complete {
			fmt.Fprint(bw, " — INCOMPLETE book coverage")
		}
		fmt.Fprintln(bw)
		fmt.Fprintf(bw, "  traders:      %s\n", contributions(dd.ByTrader, c.Currency))
		fmt.Fprintf(bw, "  strategies:   %s\n", contributions(dd.ByStrategy, c.Currency))
		fmt.Fprintf(bw, "  instruments:  %s\n", contributions(dd.ByInstrument, c.Currency))
		if len(dd.MarketMoves) > 0 {
			var parts []string
			for _, m := range dd.MarketMoves {
				parts = append(parts, fmt.Sprintf("%s %d→%d (%+d ticks)", m.Instrument, m.PeakTicks, m.TroughTicks, m.ChangeTicks))
			}
			fmt.Fprintf(bw, "  market:       %s\n", strings.Join(parts, "; "))
		}
		if len(dd.ExposureByUnderlying) > 0 {
			var parts []string
			for _, e := range dd.ExposureByUnderlying {
				parts = append(parts, fmt.Sprintf("%s net %s / gross %s", e.Underlying,
					FormatMoney(e.NetNotionalMinor, c.Currency), FormatMoney(e.GrossNotionalMinor, c.Currency)))
			}
			fmt.Fprintf(bw, "  exposure at peak: %s\n", strings.Join(parts, "; "))
		}
		if len(dd.IntervalFills) > 0 {
			var parts []string
			for _, f := range dd.IntervalFills {
				parts = append(parts, fmt.Sprintf("%s %s %d @%d", f.Trader, strings.ToLower(f.Side), f.Qty, f.PriceTicks))
			}
			fmt.Fprintf(bw, "  fills in interval: %s (fees %s)\n", strings.Join(parts, ", "), FormatMoney(dd.IntervalFeesMinor, c.Currency))
		}
	}
	for _, sh := range c.Shocks {
		var moves []string
		for _, m := range sh.Moves {
			moves = append(moves, fmt.Sprintf("%s (%s) %+d ticks", m.Instrument, m.Underlying, m.ChangeTicks))
		}
		fmt.Fprintf(bw, "Specified shock %q: %s — hypothetical change %s\n",
			sh.Name, strings.Join(moves, ", "), FormatMoney(sh.ChangeMinor, c.Currency))
		fmt.Fprintf(bw, "  traders:      %s\n", contributions(sh.ByTrader, c.Currency))
		fmt.Fprintf(bw, "  underlyings:  %s\n", contributions(sh.ByUnderlying, c.Currency))
	}
	if c.Desk.LargestEpisode != nil {
		e := c.Desk.LargestEpisode
		fmt.Fprintf(bw, "Profit concentration: largest closed episode %s/%s/%s net %s = %s of gross episode profit %s\n",
			e.Trader, e.Strategy, e.Instrument, FormatMoney(e.NetMinor, c.Currency),
			formatBpsPtr(c.Desk.ProfitConcentrationBps), FormatMoney(c.Desk.GrossProfitMinor, c.Currency))
	}
	status := "reconciled with component positions"
	if !c.Reconciled {
		status = "NOT reconciled"
	}
	fmt.Fprintf(bw, "Desk totals %s · %d trader(s) · %d open position(s)\n", status, len(c.Traders), c.Desk.OpenPositions)
	return nil
}

func openSummary(q map[string]int64) string {
	if len(q) == 0 {
		return "flat"
	}
	var parts []string
	for inst, n := range q {
		if n != 0 {
			parts = append(parts, fmt.Sprintf("%s %+d", inst, n))
		}
	}
	sort.Strings(parts)
	if len(parts) == 0 {
		return "flat"
	}
	return strings.Join(parts, ", ")
}

func episodeLabel(e *EpisodeRef) string {
	if e == nil {
		return "-"
	}
	return e.Strategy + "/" + e.Instrument
}

func episodeNet(e *EpisodeRef, currency string) string {
	if e == nil {
		return "-"
	}
	return FormatMoney(e.NetMinor, currency)
}

func rank(m map[string]int64) []Contribution {
	out := make([]Contribution, 0, len(m))
	for name, v := range m {
		out = append(out, Contribution{Name: name, ChangeMinor: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ChangeMinor != out[j].ChangeMinor {
			return out[i].ChangeMinor < out[j].ChangeMinor
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func contributions(cs []Contribution, currency string) string {
	var parts []string
	for _, c := range cs {
		parts = append(parts, c.Name+" "+FormatMoney(c.ChangeMinor, currency))
	}
	return strings.Join(parts, ", ")
}

func formatReturn(bps *int64) string {
	if bps == nil {
		return "-"
	}
	return formatBpsPtr(bps)
}

func formatBpsPtr(bps *int64) string {
	if bps == nil {
		return "-"
	}
	v := *bps
	sign := ""
	if v > 0 {
		sign = "+"
	} else if v < 0 {
		sign = "-"
		v = -v
	}
	return fmt.Sprintf("%s%d.%02d%%", sign, v/100, v%100)
}
