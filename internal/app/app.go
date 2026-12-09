// Package app wires the desk CLI together. It is kept separate from main so
// the commands can be exercised in tests.
package app

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/testsabirweb/DeskTape/internal/analyst"
	"github.com/testsabirweb/DeskTape/internal/dataset"
	"github.com/testsabirweb/DeskTape/internal/market"
	"github.com/testsabirweb/DeskTape/internal/report"
)

const usage = `desk — reference trading desk analytics

Usage:
  desk close -file <dataset.json> [-json]
  desk book  -file <book.json> [-workers N] [-json] [-checkpoint <dir>] [-stream]
             [-at <RFC3339> -venue <v> -instrument <i> -session <s>]
  desk tca   -dataset <dataset.json> -book <book.json> [-json]
  desk scenario -book <book.json> -venue <v> -instrument <i> -session <s>
             -side BUY|SELL -qty N -at <RFC3339> [-delays 0,10,50,100]
             [-sizes 0.5,1,2] [-gpu] [-json]

Commands:
  close   Build the closing report from a session dataset.
  book    Replay partitioned order-book events and optionally answer an
          as-of lookup.
  scenario Replay one order decision across delays and size multipliers.
  tool    Run one typed read-only evidence tool and print its JSON.
  ask     Ask the local Qwen analyst a question using those tools.
  tca     Compare fill prices with the midquote at the fill timestamp.

Flags:
  -file        Path to the input JSON (required).
  -json        Emit JSON instead of text.
  -workers     Goroutines for independent book partitions (book only).
  -checkpoint  Write or verify a replay checkpoint directory (book only).
  -stream      Decode and replay with bounded queues (book only).
  -at          As-of timestamp, RFC3339 (book only).
  -venue       Venue of the as-of book (book only).
  -instrument  Instrument of the as-of book (book only).
  -session     Session of the as-of book (book only).
`

// Run executes a desk command and returns a process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	case "close":
		return runClose(args[1:], stdout, stderr)
	case "book":
		return runBook(args[1:], stdout, stderr)
	case "scenario":
		return runScenario(args[1:], stdout, stderr)
	case "tool":
		return runTool(args[1:], stdout, stderr)
	case "ask":
		return runAsk(args[1:], stdout, stderr)
	case "tca":
		return runTCA(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "desk: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

func runBook(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("book", flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("file", "", "book event JSON file")
	workers := fs.Int("workers", runtime.NumCPU(), "worker goroutines")
	asJSON := fs.Bool("json", false, "emit JSON")
	at := fs.String("at", "", "as-of timestamp (RFC3339)")
	venue := fs.String("venue", "", "as-of venue")
	instrument := fs.String("instrument", "", "as-of instrument")
	session := fs.String("session", "", "as-of session")
	checkpoint := fs.String("checkpoint", "", "checkpoint directory")
	stream := fs.Bool("stream", false, "bounded-queue streaming replay")
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *file == "" {
		fmt.Fprintln(stderr, "desk book: -file is required")
		return 2
	}

	var ds *market.Dataset
	var parts []market.Partition
	streamMsg := ""
	if *stream {
		f, err := os.Open(*file)
		if err != nil {
			fmt.Fprintf(stderr, "desk book: %v\n", err)
			return 1
		}
		var stats market.StreamStats
		ds, parts, stats, err = market.Stream(f, *workers, 4096)
		f.Close()
		if err != nil {
			fmt.Fprintf(stderr, "desk book: %v\n", err)
			return 1
		}
		streamMsg = fmt.Sprintf("Streamed %d events with bounded queues, peak heap %d MiB", stats.Events, stats.PeakAllocBytes>>20)
	} else {
		var err error
		ds, err = market.Load(*file)
		if err != nil {
			fmt.Fprintf(stderr, "desk book: %v\n", err)
			return 1
		}
		parts, err = market.Replay(ds.Events, *workers)
		if err != nil {
			fmt.Fprintf(stderr, "desk book: %v\n", err)
			return 1
		}
	}

	var query *bookQuery
	if *at != "" {
		ts, err := time.Parse(time.RFC3339, *at)
		if err != nil {
			fmt.Fprintf(stderr, "desk book: -at must be RFC3339: %v\n", err)
			return 2
		}
		if *venue == "" || *instrument == "" || *session == "" {
			fmt.Fprintln(stderr, "desk book: -at requires -venue, -instrument and -session")
			return 2
		}
		query = &bookQuery{Key: market.Key{Venue: *venue, Instrument: *instrument, Session: *session}, At: ts.UTC()}
		for i := range parts {
			if parts[i].Key == query.Key {
				query.State, query.Found = parts[i].AsOf(query.At)
				break
			}
		}
	}

	checkpointMsg := ""
	if *checkpoint != "" {
		msg, err := checkpointStatus(*checkpoint, ds, *workers, parts)
		if err != nil {
			fmt.Fprintf(stderr, "desk book: %v\n", err)
			return 1
		}
		checkpointMsg = msg
	}

	if *asJSON {
		return writeBookJSON(stdout, stderr, ds, parts, query, checkpointMsg, streamMsg, *workers)
	}
	return writeBookText(stdout, stderr, ds, parts, query, checkpointMsg, streamMsg)
}

// checkpointStatus verifies an existing checkpoint against a fresh replay,
// or publishes one if the directory does not hold a manifest yet.
func checkpointStatus(dir string, ds *market.Dataset, workers int, parts []market.Partition) (string, error) {
	m, err := market.LoadCheckpoint(dir)
	if err == nil {
		if err := market.VerifyCheckpoint(m, ds, parts); err != nil {
			return "", fmt.Errorf("checkpoint mismatch: %w", err)
		}
		return fmt.Sprintf("Checkpoint verified against %s (offset %d)", m.Version, m.Offset), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	path, err := market.WriteCheckpoint(dir, ds, workers, parts)
	if err != nil {
		return "", err
	}
	return "Checkpoint written to " + path, nil
}

type bookQuery struct {
	Key   market.Key
	At    time.Time
	State market.BookState
	Found bool
}

type bookFile struct {
	Version    string             `json:"version"`
	Source     string             `json:"source,omitempty"`
	Label      string             `json:"label"`
	Seed       *int64             `json:"seed,omitempty"`
	Workers    int                `json:"workers"`
	Partitions []market.Partition `json:"partitions"`
	AsOf       *bookQueryJSON     `json:"as_of,omitempty"`
	Checkpoint string             `json:"checkpoint,omitempty"`
	Stream     string             `json:"stream,omitempty"`
}

type bookQueryJSON struct {
	Key   market.Key        `json:"key"`
	At    string            `json:"at"`
	Found bool              `json:"found"`
	State *market.BookState `json:"state,omitempty"`
}

func writeBookJSON(stdout, stderr io.Writer, ds *market.Dataset, parts []market.Partition, q *bookQuery, checkpointMsg, streamMsg string, workers int) int {
	out := bookFile{Version: ds.Version, Source: ds.Source, Label: ds.Label, Seed: ds.Seed, Workers: workers, Partitions: parts, Checkpoint: checkpointMsg, Stream: streamMsg}
	if q != nil {
		qj := &bookQueryJSON{Key: q.Key, At: q.At.Format(time.RFC3339), Found: q.Found}
		if q.Found {
			st := q.State
			qj.State = &st
		}
		out.AsOf = qj
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		fmt.Fprintf(stderr, "desk book: %v\n", err)
		return 1
	}
	return 0
}

func writeBookText(stdout, stderr io.Writer, ds *market.Dataset, parts []market.Partition, q *bookQuery, checkpointMsg, streamMsg string) int {
	fmt.Fprintf(stdout, "Book replay — %s · %s", ds.Label, ds.Version)
	if ds.Seed != nil {
		fmt.Fprintf(stdout, " (seed %d)", *ds.Seed)
	}
	if ds.Source != "" {
		fmt.Fprintf(stdout, "\nSource: %s\n", ds.Source)
	}
	fmt.Fprintf(stdout, "\nPartitions %d\n\n", len(parts))

	tw := tabwriter.NewWriter(stdout, 2, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "PARTITION\tRELIABLE\tLAST SEQ\tMESSAGES\tSNAPSHOTS\tDELTAS\tIGNORED\tGAPS\tBEST BID\tBEST ASK\tCHECKSUM")
	for _, p := range parts {
		rel := "no"
		if p.Reliable {
			rel = "yes"
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%d\t%d\t%d\t%d\t%s\t%s\t%016x\n",
			p.Key, rel, p.LastSeq, p.Messages, p.Snapshots, p.Applied, p.Ignored, p.Gaps,
			bestLevel(p.Book.Bids), bestLevel(p.Book.Asks), p.Checksum)
	}
	if err := tw.Flush(); err != nil {
		fmt.Fprintf(stderr, "desk book: %v\n", err)
		return 1
	}

	if streamMsg != "" {
		fmt.Fprintf(stdout, "\n%s\n", streamMsg)
	}
	if checkpointMsg != "" {
		fmt.Fprintf(stdout, "\n%s\n", checkpointMsg)
	}

	if q != nil {
		fmt.Fprintf(stdout, "\nAs-of %s at %s\n", q.Key, q.At.Format(time.RFC3339))
		if !q.Found {
			fmt.Fprintln(stdout, "  no reliable book at or before that time")
		} else {
			fmt.Fprintf(stdout, "  seq %d, %s\n", q.State.Seq, q.State.Time)
			fmt.Fprintf(stdout, "  bids: %s\n", levelList(q.State.Bids))
			fmt.Fprintf(stdout, "  asks: %s\n", levelList(q.State.Asks))
		}
	}
	return 0
}

func bestLevel(ls []market.Level) string {
	if len(ls) == 0 {
		return "-"
	}
	return fmt.Sprintf("%d×%d", ls[0].PriceTicks, ls[0].Size)
}

func levelList(ls []market.Level) string {
	if len(ls) == 0 {
		return "-"
	}
	parts := make([]string, len(ls))
	for i, l := range ls {
		parts[i] = fmt.Sprintf("%d×%d", l.PriceTicks, l.Size)
	}
	return strings.Join(parts, ", ")
}

func runClose(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("close", flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("file", "", "dataset JSON file")
	asJSON := fs.Bool("json", false, "emit JSON")
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "desk close: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if *file == "" {
		fmt.Fprintln(stderr, "desk close: -file is required")
		return 2
	}

	ds, err := dataset.Load(*file)
	if err != nil {
		fmt.Fprintf(stderr, "desk close: %v\n", err)
		return 1
	}
	c, err := report.Build(ds)
	if err != nil {
		fmt.Fprintf(stderr, "desk close: %v\n", err)
		return 1
	}
	if *asJSON {
		err = report.WriteJSON(stdout, c)
	} else {
		err = report.WriteText(stdout, c)
	}
	if err != nil {
		fmt.Fprintf(stderr, "desk close: %v\n", err)
		return 1
	}
	return 0
}

func runTool(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tool", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "tool name")
	argsJSON := fs.String("args", "{}", "tool arguments as JSON")
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *name == "" {
		fmt.Fprintln(stderr, "desk tool: -name is required")
		return 2
	}
	res, err := analyst.Run(*name, json.RawMessage(*argsJSON))
	if err != nil {
		fmt.Fprintf(stderr, "desk tool: %v\n", err)
		return 1
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(res); err != nil {
		fmt.Fprintf(stderr, "desk tool: %v\n", err)
		return 1
	}
	return 0
}

func runAsk(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ask", flag.ContinueOnError)
	fs.SetOutput(stderr)
	prompt := fs.String("prompt", "", "question for the analyst")
	model := fs.String("model", "qwen2.5:7b-instruct", "local model name")
	url := fs.String("url", "http://127.0.0.1:11434", "local model server")
	rounds := fs.Int("max-rounds", 8, "maximum tool rounds")
	verbose := fs.Bool("verbose", false, "log tool calls to stderr")
	strict := fs.Bool("strict", false, "fail when the answer quotes unverified amounts")
	maxScenarios := fs.Int("max-scenarios", 1000, "scenario budget per question")
	firm := fs.String("firm", "", "firm allowed to be read")
	desk := fs.String("desk", "", "desk allowed to be read")
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *prompt == "" {
		fmt.Fprintln(stderr, "desk ask: -prompt is required")
		return 2
	}
	c := &analyst.Chat{URL: *url, Model: *model, MaxRounds: *rounds,
		MaxScenarios: *maxScenarios, Policy: analyst.Policy{Firm: *firm, Desk: *desk}}
	if *verbose {
		c.Verbose = stderr
	}
	answer, transcript, err := c.Ask(*prompt)
	if err != nil {
		fmt.Fprintf(stderr, "desk ask: %v\n", err)
		return 1
	}
	if missing := analyst.UnverifiedAmounts(answer, transcript); len(missing) > 0 {
		fmt.Fprintf(stderr, "desk ask: WARNING unverified amount(s) not in any tool result: %s\n", strings.Join(missing, ", "))
		if *strict {
			return 1
		}
	}
	fmt.Fprintln(stdout, answer)
	return 0
}
