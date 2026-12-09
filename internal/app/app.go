// Package app wires the desk CLI together. It is kept separate from main so
// the commands can be exercised in tests.
package app

import (
	"flag"
	"fmt"
	"io"

	"github.com/testsabirweb/DeskTape/internal/dataset"
	"github.com/testsabirweb/DeskTape/internal/report"
)

const usage = `desk — reference trading desk analytics

Usage:
  desk close -file <dataset.json> [-json]

Commands:
  close   Build the closing report from a dataset file.

Flags:
  -file   Path to the dataset JSON (required).
  -json   Emit JSON instead of text.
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
	default:
		fmt.Fprintf(stderr, "desk: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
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
