package app

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/testsabirweb/DeskTape/internal/dataset"
	"github.com/testsabirweb/DeskTape/internal/ledger"
	"github.com/testsabirweb/DeskTape/internal/market"
	"github.com/testsabirweb/DeskTape/internal/report"
	"github.com/testsabirweb/DeskTape/internal/scenario"
)

func runScenario(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("scenario", flag.ContinueOnError)
	fs.SetOutput(stderr)
	book := fs.String("book", "", "book event JSON file")
	venue := fs.String("venue", "", "venue")
	instrument := fs.String("instrument", "", "instrument")
	session := fs.String("session", "", "session")
	side := fs.String("side", "BUY", "BUY or SELL")
	qty := fs.Int64("qty", 0, "order quantity")
	at := fs.String("at", "", "arrival time (RFC3339)")
	delays := fs.String("delays", "0,10,50,100", "comma-separated delays in ms")
	sizes := fs.String("sizes", "0.5,1,2", "comma-separated size multipliers")
	asJSON := fs.Bool("json", false, "emit JSON")
	gpu := fs.Bool("gpu", false, "run scenarios on CUDA")
	datasetPath := fs.String("dataset", "", "dataset for simulated P&L (instrument close mark and tick value)")
	trader := fs.String("trader", "SIM", "trader key for simulated P&L")
	strategy := fs.String("strategy", "SIM", "strategy key for simulated P&L")
	fee := fs.Int64("fee", 0, "total fee for simulated P&L, minor units")
	openingQty := fs.Int64("opening-qty", 0, "opening inventory quantity (signed)")
	openingCost := fs.Int64("opening-cost", 0, "opening inventory cost in ticks")
	priorMark := fs.Int64("opening-prior-mark", 0, "prior close mark for opening inventory")
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *book == "" || *venue == "" || *instrument == "" || *session == "" || *qty <= 0 || *at == "" {
		fmt.Fprintln(stderr, "desk scenario: -book, -venue, -instrument, -session, -qty and -at are required")
		return 2
	}
	arrival, err := time.Parse(time.RFC3339, *at)
	if err != nil {
		fmt.Fprintf(stderr, "desk scenario: -at must be RFC3339: %v\n", err)
		return 2
	}
	buy := true
	switch strings.ToUpper(*side) {
	case "SELL":
		buy = false
	case "BUY":
	default:
		fmt.Fprintln(stderr, "desk scenario: -side must be BUY or SELL")
		return 2
	}
	delayList, err := parseInts(*delays)
	if err != nil {
		fmt.Fprintf(stderr, "desk scenario: -delays: %v\n", err)
		return 2
	}
	multList, err := parseSizes(*sizes)
	if err != nil {
		fmt.Fprintf(stderr, "desk scenario: -sizes: %v\n", err)
		return 2
	}

	ds, err := market.Load(*book)
	if err != nil {
		fmt.Fprintf(stderr, "desk scenario: %v\n", err)
		return 1
	}
	parts, err := market.Replay(ds.Events, 1)
	if err != nil {
		fmt.Fprintf(stderr, "desk scenario: %v\n", err)
		return 1
	}
	req := scenario.Request{
		Key:     market.Key{Venue: *venue, Instrument: *instrument, Session: *session},
		Buy:     buy,
		Qty:     *qty,
		Arrival: arrival.UTC(),
	}
	var results []scenario.Result
	if *gpu {
		results, err = scenario.RunGPU(parts, req, delayList, multList)
		if err != nil {
			fmt.Fprintf(stderr, "desk scenario: GPU unavailable (%v); using CPU\n", err)
		}
	}
	if results == nil {
		results, err = scenario.Run(parts, req, delayList, multList)
		if err != nil {
			fmt.Fprintf(stderr, "desk scenario: %v\n", err)
			return 1
		}
	}
	var pnls []*ledger.Valuation
	currency := ""
	if *datasetPath != "" {
		ds, err := dataset.Load(*datasetPath)
		if err != nil {
			fmt.Fprintf(stderr, "desk scenario: %v\n", err)
			return 1
		}
		var inst *dataset.Instrument
		for i := range ds.Instruments {
			if ds.Instruments[i].ID == *instrument {
				inst = &ds.Instruments[i]
				break
			}
		}
		if inst == nil {
			fmt.Fprintf(stderr, "desk scenario: dataset has no instrument %q\n", *instrument)
			return 1
		}
		closeMark, ok := ds.CloseMarks()[*instrument]
		if !ok {
			fmt.Fprintf(stderr, "desk scenario: dataset has no closing mark for %q\n", *instrument)
			return 1
		}
		if *gpu {
			fmt.Fprintln(stderr, "desk scenario: -dataset computes P&L on the CPU; ignoring -gpu")
		}
		currency = ds.Currency
		key := ledger.Key{Trader: *trader, Strategy: *strategy, Instrument: *instrument}
		var opening *ledger.Opening
		if *openingQty != 0 {
			opening = &ledger.Opening{LotID: "SIM-OPEN", Key: key, Qty: *openingQty,
				CostTicks: *openingCost, PriorMarkTicks: *priorMark, HasPriorMark: true}
		}
		results, pnls, err = scenario.ScenarioPnL(parts, req, delayList, multList,
			key, inst.TickValueMinor, closeMark, *fee, opening)
		if err != nil {
			fmt.Fprintf(stderr, "desk scenario: %v\n", err)
			return 1
		}
	}
	summary := scenario.Summarize(results)

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(map[string]any{"book_version": ds.Version, "book_label": ds.Label, "book_source": ds.Source, "results": results, "summary": summary, "simulated_pnl": pnls}); err != nil {
			fmt.Fprintf(stderr, "desk scenario: %v\n", err)
			return 1
		}
		return 0
	}

	fmt.Fprintf(stdout, "Execution scenario — %s · %s\n", ds.Label, ds.Version)
	if ds.Source != "" {
		fmt.Fprintf(stdout, "Source: %s\n", ds.Source)
	}
	fmt.Fprintf(stdout, "%s %s %d @ %s\n\n", strings.ToUpper(*side), *instrument, *qty, arrival.UTC().Format(time.RFC3339))
	tw := tabwriter.NewWriter(stdout, 2, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "DELAY MS\tSIZE\tREQUESTED\tFILLED\tFILL VALUE\tAVG\tVS MID (x2)\tNET\tEXCLUDED")
	for i, r := range results {
		excluded := r.Excluded
		if excluded == "" {
			excluded = "-"
		}
		net := "-"
		if pnls != nil && pnls[i] != nil {
			net = report.FormatMoney(pnls[i].NetMinor, currency)
		}
		fmt.Fprintf(tw, "%d\t%d/%d\t%d\t%d\t%d\t%.3f\t%+d\t%s\t%s\n",
			r.DelayMs, r.SizeNum, r.SizeDen, r.RequestedQty, r.FilledQty,
			r.FillValueTicks, r.AvgPriceTicks, r.DiffMidX2, net, excluded)
	}
	if err := tw.Flush(); err != nil {
		fmt.Fprintf(stderr, "desk scenario: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, "\nCoverage by scenario")
	tw = tabwriter.NewWriter(stdout, 2, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "DELAY MS\tSIZE\tREQUESTED\tFILLED\tCOVERAGE\tEXCLUDED")
	for _, s := range summary {
		fmt.Fprintf(tw, "%d\t%d/%d\t%d\t%d\t%d bps\t%d\n",
			s.DelayMs, s.SizeNum, s.SizeDen, s.RequestedQty, s.FilledQty, s.CoverageBps, s.Excluded)
	}
	if err := tw.Flush(); err != nil {
		fmt.Fprintf(stderr, "desk scenario: %v\n", err)
		return 1
	}
	return 0
}

func parseInts(s string) ([]int64, error) {
	var out []int64
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		v, err := strconv.ParseInt(part, 10, 64)
		if err != nil || v < 0 {
			return nil, fmt.Errorf("invalid delay %q", part)
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("at least one delay is required")
	}
	return out, nil
}

// parseSizes turns decimal multipliers into exact rationals: "0.5" is 1/2.
func parseSizes(s string) ([]scenario.Multiplier, error) {
	var out []scenario.Multiplier
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		whole, frac, ok := strings.Cut(part, ".")
		if !ok {
			frac = ""
		}
		num, err := strconv.ParseInt(whole+frac, 10, 64)
		if err != nil || num < 0 {
			return nil, fmt.Errorf("invalid size %q", part)
		}
		den := int64(1)
		for range frac {
			den *= 10
		}
		if num == 0 {
			return nil, fmt.Errorf("size %q must be positive", part)
		}
		out = append(out, scenario.Multiplier{Num: num, Den: den})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("at least one size is required")
	}
	return out, nil
}
