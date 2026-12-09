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

	"github.com/testsabirweb/DeskTape/internal/market"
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
	summary := scenario.Summarize(results)

	if *asJSON {
		out := struct {
			Version string             `json:"book_version"`
			Label   string             `json:"book_label"`
			Results []scenario.Result  `json:"results"`
			Summary []scenario.Summary `json:"summary"`
		}{ds.Version, ds.Label, results, summary}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			fmt.Fprintf(stderr, "desk scenario: %v\n", err)
			return 1
		}
		return 0
	}

	fmt.Fprintf(stdout, "Execution scenario — %s · %s\n%s %s %d @ %s\n\n",
		ds.Label, ds.Version, strings.ToUpper(*side), *instrument, *qty, arrival.UTC().Format(time.RFC3339))
	tw := tabwriter.NewWriter(stdout, 2, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "DELAY MS\tSIZE\tREQUESTED\tFILLED\tFILL VALUE\tAVG\tVS MID (x2)\tEXCLUDED")
	for _, r := range results {
		excluded := r.Excluded
		if excluded == "" {
			excluded = "-"
		}
		fmt.Fprintf(tw, "%d\t%d/%d\t%d\t%d\t%d\t%.3f\t%+d\t%s\n",
			r.DelayMs, r.SizeNum, r.SizeDen, r.RequestedQty, r.FilledQty,
			r.FillValueTicks, r.AvgPriceTicks, r.DiffMidX2, excluded)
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
