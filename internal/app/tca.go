package app

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/testsabirweb/DeskTape/internal/dataset"
	"github.com/testsabirweb/DeskTape/internal/market"
	"github.com/testsabirweb/DeskTape/internal/tca"
)

func runTCA(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tca", flag.ContinueOnError)
	fs.SetOutput(stderr)
	datasetPath := fs.String("dataset", "", "dataset JSON file")
	bookPath := fs.String("book", "", "book event JSON file")
	asJSON := fs.Bool("json", false, "emit JSON")
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *datasetPath == "" || *bookPath == "" {
		fmt.Fprintln(stderr, "desk tca: -dataset and -book are required")
		return 2
	}
	ds, err := dataset.Load(*datasetPath)
	if err != nil {
		fmt.Fprintf(stderr, "desk tca: %v\n", err)
		return 1
	}
	book, err := market.Load(*bookPath)
	if err != nil {
		fmt.Fprintf(stderr, "desk tca: %v\n", err)
		return 1
	}
	parts, err := market.Replay(book.Events, 1)
	if err != nil {
		fmt.Fprintf(stderr, "desk tca: %v\n", err)
		return 1
	}
	rows := tca.Compare(ds, parts)
	total, included, excluded := tca.Total(rows)

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(map[string]any{
			"dataset_version": ds.Version, "label": ds.Label, "source": ds.Source,
			"book_version": book.Version, "book_label": book.Label, "book_source": book.Source,
			"currency": ds.Currency,
			"rows":     rows, "total_slippage_ticks_x2": total, "included": included, "excluded": excluded,
		}); err != nil {
			fmt.Fprintf(stderr, "desk tca: %v\n", err)
			return 1
		}
		return 0
	}

	fmt.Fprintf(stdout, "Execution quality — %s · %s (fill timestamp used as arrival proxy)\n", ds.Label, ds.Version)
	fmt.Fprintf(stdout, "Book: %s · %s\n", book.Label, book.Version)
	for _, src := range []struct{ name, text string }{{"Fills", ds.Source}, {"Book", book.Source}} {
		if src.text != "" {
			fmt.Fprintf(stdout, "%s source: %s\n", src.name, src.text)
		}
	}
	fmt.Fprintln(stdout)
	tw := tabwriter.NewWriter(stdout, 2, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "EXEC\tTRADER\tSIDE\tQTY\tPRICE\tMID (x2)\tSLIP (x2)\tTOTAL (x2)\tEXCLUDED")
	for _, r := range rows {
		excluded := r.Excluded
		if excluded == "" {
			excluded = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%d\t%+d\t%+d\t%s\n",
			r.ExecutionID, r.Trader, r.Side, r.Qty, r.PriceTicks, r.MidTicksX2,
			r.SlippageX2, r.TotalSlippageX2, excluded)
	}
	if err := tw.Flush(); err != nil {
		fmt.Fprintf(stderr, "desk tca: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "\nIncluded %d fill(s), excluded %d; total slippage %+d half-ticks\n", included, excluded, total)
	return 0
}
