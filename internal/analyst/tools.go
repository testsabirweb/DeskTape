// Package analyst exposes the desk's typed, read-only evidence tools. The
// tools compute nothing themselves: totals and rankings come from the
// ledger and report packages, and each result carries its units, dataset
// version, label and limitations so a model can cite them.
package analyst

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/testsabirweb/DeskTape/internal/dataset"
	"github.com/testsabirweb/DeskTape/internal/market"
	"github.com/testsabirweb/DeskTape/internal/report"
	"github.com/testsabirweb/DeskTape/internal/scenario"
)

// Policy is the firm/desk a caller may read. An empty field allows any
// value; a set field requires the dataset to match it exactly.
type Policy struct {
	Firm string
	Desk string
}

// Tool is one typed read-only operation.
type Tool struct {
	Name        string                             `json:"name"`
	Description string                             `json:"description"`
	Parameters  json.RawMessage                    `json:"parameters"`
	Run         func(json.RawMessage) (any, error) `json:"-"`
}

// Result is the envelope every tool returns.
type Result struct {
	Tool           string   `json:"tool"`
	DatasetVersion string   `json:"dataset_version"`
	Label          string   `json:"label"`
	Source         string   `json:"source,omitempty"`
	Seed           *int64   `json:"seed,omitempty"`
	Units          string   `json:"units"`
	Limitations    []string `json:"limitations,omitempty"`
	Data           any      `json:"data"`
}

// Tools returns the catalogue in a stable order.
func Tools() []Tool {
	return []Tool{
		{
			Name:        "get_desk_close",
			Description: "Closing report: desk totals, trader ranking by net P&L and return on capital, strategy results and closed episodes.",
			Parameters:  schema(map[string]any{"type": "object", "properties": map[string]any{"file": map[string]any{"type": "string", "description": "session dataset JSON path"}}, "required": []string{"file"}}),
			Run:         func(a json.RawMessage) (any, error) { return getDeskClose(a, Policy{}) },
		},
		{
			Name:        "explain_drawdown",
			Description: "Largest peak-to-trough desk drawdown with contributor rankings by trader, strategy and instrument, market moves, exposure at the peak and fills inside the interval.",
			Parameters:  schema(map[string]any{"type": "object", "properties": map[string]any{"file": map[string]any{"type": "string"}}, "required": []string{"file"}}),
			Run:         func(a json.RawMessage) (any, error) { return explainDrawdown(a, Policy{}) },
		},
		{
			Name:        "compare_exposures",
			Description: "Signed and gross notional by underlying at the drawdown peak, and the change to the trough. Gross keeps offsetting positions visible.",
			Parameters:  schema(map[string]any{"type": "object", "properties": map[string]any{"file": map[string]any{"type": "string"}}, "required": []string{"file"}}),
			Run:         func(a json.RawMessage) (any, error) { return compareExposures(a, Policy{}) },
		},
		{
			Name:        "run_execution_scenario",
			Description: "Replay one fixed order decision against a replayed book at simulated arrival delays and size multipliers; returns fill quantity, fill value, average price, distance from the arrival midquote and coverage.",
			Parameters: schema(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"book":       map[string]any{"type": "string"},
					"venue":      map[string]any{"type": "string"},
					"instrument": map[string]any{"type": "string"},
					"session":    map[string]any{"type": "string"},
					"side":       map[string]any{"type": "string", "enum": []string{"BUY", "SELL"}},
					"qty":        map[string]any{"type": "integer"},
					"at":         map[string]any{"type": "string", "description": "RFC3339 arrival time"},
					"delays_ms":  map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
					"sizes":      map[string]any{"type": "array", "items": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}}, "description": "[numerator, denominator] pairs"},
				},
				"required": []string{"book", "venue", "instrument", "session", "side", "qty", "at"},
			}),
			Run: runExecutionScenario,
		},
	}
}

// Run dispatches one tool call by name with no access restriction.
func Run(name string, args json.RawMessage) (any, error) {
	return RunWithPolicy(name, args, Policy{})
}

// RunWithPolicy dispatches a tool call under a firm/desk policy.
func RunWithPolicy(name string, args json.RawMessage, p Policy) (any, error) {
	switch name {
	case "get_desk_close":
		return getDeskClose(args, p)
	case "explain_drawdown":
		return explainDrawdown(args, p)
	case "compare_exposures":
		return compareExposures(args, p)
	case "run_execution_scenario":
		// Book-only tool: no desk data is read.
		return runExecutionScenario(args)
	}
	return nil, fmt.Errorf("unknown tool %q", name)
}

func schema(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func checkAccess(ds *dataset.Dataset, p Policy) error {
	if p.Firm != "" && ds.Firm != p.Firm {
		return fmt.Errorf("access denied: dataset firm %q is outside firm %q", ds.Firm, p.Firm)
	}
	if p.Desk != "" && ds.Desk != p.Desk {
		return fmt.Errorf("access denied: dataset desk %q is outside desk %q", ds.Desk, p.Desk)
	}
	if (p.Firm != "" || p.Desk != "") && ds.Firm == "" && ds.Desk == "" {
		return fmt.Errorf("access denied: dataset carries no firm/desk metadata")
	}
	return nil
}

func loadClose(args json.RawMessage, p Policy) (*report.Close, error) {
	var a struct {
		File string `json:"file"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, err
	}
	if a.File == "" {
		return nil, fmt.Errorf("file is required")
	}
	ds, err := dataset.Load(a.File)
	if err != nil {
		return nil, err
	}
	if err := checkAccess(ds, p); err != nil {
		return nil, err
	}
	return report.Build(ds)
}

func getDeskClose(args json.RawMessage, p Policy) (any, error) {
	c, err := loadClose(args, p)
	if err != nil {
		return nil, err
	}
	traderDisplay := make([]map[string]any, 0, len(c.Traders))
	for _, tr := range c.Traders {
		traderDisplay = append(traderDisplay, map[string]any{
			"trader": tr.Trader, "rank": tr.Rank,
			"net":      report.FormatMoney(tr.NetMinor, c.Currency),
			"realized": report.FormatMoney(tr.RealizedMinor, c.Currency),
			"fees":     report.FormatMoney(tr.FeesMinor, c.Currency),
		})
	}
	return Result{
		Tool: "get_desk_close", DatasetVersion: c.DatasetVersion, Label: c.Label, Source: c.Source, Seed: c.Seed,
		Units:       "minor currency units; prices in ticks; returns in basis points",
		Limitations: c.Warnings,
		Data: map[string]any{
			"desk": c.Desk, "traders": c.Traders, "strategies": c.Strategies, "reconciled": c.Reconciled, "shocks": c.Shocks,
			"traders_display": traderDisplay,
			"desk_display": map[string]string{
				"net":               report.FormatMoney(c.Desk.NetMinor, c.Currency),
				"realized":          report.FormatMoney(c.Desk.RealizedMinor, c.Currency),
				"unrealized_change": report.FormatMoney(c.Desk.UnrealizedChangeMinor, c.Currency),
				"fees":              report.FormatMoney(c.Desk.FeesMinor, c.Currency),
			},
		},
	}, nil
}

func explainDrawdown(args json.RawMessage, p Policy) (any, error) {
	c, err := loadClose(args, p)
	if err != nil {
		return nil, err
	}
	if c.Desk.Drawdown == nil {
		return Result{
			Tool: "explain_drawdown", DatasetVersion: c.DatasetVersion, Label: c.Label, Source: c.Source, Seed: c.Seed,
			Units:       "minor currency units; prices in ticks",
			Limitations: append(c.Warnings, "no drawdown could be computed: the marked equity curve had fewer than two complete points"),
			Data:        nil,
		}, nil
	}
	contributorDisplay := func(cs []report.Contribution) []map[string]string {
		out := make([]map[string]string, 0, len(cs))
		for _, x := range cs {
			out = append(out, map[string]string{"name": x.Name, "change": report.FormatMoney(x.ChangeMinor, c.Currency)})
		}
		return out
	}
	return Result{
		Tool: "explain_drawdown", DatasetVersion: c.DatasetVersion, Label: c.Label, Source: c.Source, Seed: c.Seed,
		Units:       "minor currency units; prices in ticks; contributions are changes from peak to trough",
		Limitations: c.Warnings,
		Data: map[string]any{
			"drawdown": c.Desk.Drawdown,
			"contributors_display": map[string]any{
				"by_trader":     contributorDisplay(c.Desk.Drawdown.ByTrader),
				"by_strategy":   contributorDisplay(c.Desk.Drawdown.ByStrategy),
				"by_instrument": contributorDisplay(c.Desk.Drawdown.ByInstrument),
			},
			"display": map[string]string{
				"amount": report.FormatMoney(c.Desk.Drawdown.AmountMinor, c.Currency),
				"peak":   report.FormatMoney(c.Desk.Drawdown.PeakMinor, c.Currency),
				"trough": report.FormatMoney(c.Desk.Drawdown.TroughMinor, c.Currency),
			},
		},
	}, nil
}

func compareExposures(args json.RawMessage, p Policy) (any, error) {
	c, err := loadClose(args, p)
	if err != nil {
		return nil, err
	}
	if c.Desk.Drawdown == nil {
		return nil, fmt.Errorf("no drawdown interval to compare exposures over")
	}
	dd := c.Desk.Drawdown
	return Result{
		Tool: "compare_exposures", DatasetVersion: c.DatasetVersion, Label: c.Label, Source: c.Source, Seed: c.Seed,
		Units:       "signed notional in minor currency units at the peak and trough marks",
		Limitations: c.Warnings,
		Data: map[string]any{
			"peak_time": dd.PeakTime, "trough_time": dd.TroughTime,
			"positions": dd.Exposure, "by_underlying": dd.ExposureByUnderlying, "change": dd.ExposureChange,
			"participants": map[string]any{
				"by_trader":   dd.TraderParticipants,
				"by_strategy": dd.StrategyParticipants,
			},
			"fills_in_interval": dd.IntervalFills,
		},
	}, nil
}

func runExecutionScenario(args json.RawMessage) (any, error) {
	var a struct {
		Book       string     `json:"book"`
		Venue      string     `json:"venue"`
		Instrument string     `json:"instrument"`
		Session    string     `json:"session"`
		Side       string     `json:"side"`
		Qty        int64      `json:"qty"`
		At         string     `json:"at"`
		DelaysMs   []int64    `json:"delays_ms"`
		Sizes      [][2]int64 `json:"sizes"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, err
	}
	arrival, err := time.Parse(time.RFC3339, a.At)
	if err != nil {
		return nil, fmt.Errorf("at must be RFC3339: %w", err)
	}
	side, err := parseSide(a.Side)
	if err != nil {
		return nil, err
	}
	if a.Qty <= 0 {
		return nil, fmt.Errorf("qty must be positive")
	}
	if len(a.DelaysMs) == 0 {
		a.DelaysMs = []int64{0, 10, 50, 100}
	}
	mults := make([]scenario.Multiplier, 0, len(a.Sizes))
	for _, s := range a.Sizes {
		mults = append(mults, scenario.Multiplier{Num: s[0], Den: s[1]})
	}
	if len(mults) == 0 {
		mults = []scenario.Multiplier{{Num: 1, Den: 2}, {Num: 1, Den: 1}, {Num: 2, Den: 1}}
	}

	ds, err := market.Load(a.Book)
	if err != nil {
		return nil, err
	}
	parts, err := market.Replay(ds.Events, 1)
	if err != nil {
		return nil, err
	}
	results, err := scenario.Run(parts, scenario.Request{
		Key:     market.Key{Venue: a.Venue, Instrument: a.Instrument, Session: a.Session},
		Buy:     side,
		Qty:     a.Qty,
		Arrival: arrival.UTC(),
	}, a.DelaysMs, mults)
	if err != nil {
		return nil, err
	}
	return Result{
		Tool: "run_execution_scenario", DatasetVersion: ds.Version, Label: ds.Label, Source: ds.Source, Seed: ds.Seed,
		Units: "prices and fill value in ticks; size multipliers are exact rationals",
		Limitations: []string{
			"isolated order replay: an execution-cost sensitivity estimate, not a scenario P&L ranking",
			"independent-order assumption: other desk orders consuming the same liquidity are ignored",
		},
		Data: map[string]any{"results": results, "summary": scenario.Summarize(results)},
	}, nil
}

func parseSide(s string) (bool, error) {
	switch s {
	case "BUY", "buy":
		return true, nil
	case "SELL", "sell":
		return false, nil
	}
	return false, fmt.Errorf("side must be BUY or SELL")
}
