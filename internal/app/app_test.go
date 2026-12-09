package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/testsabirweb/DeskTape/internal/report"
)

const fixture = "../../testdata/fixtures/two_contract/dataset.json"

func run(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Run(args, &out, &errOut)
	return out.String(), errOut.String(), code
}

func TestCloseMatchesGolden(t *testing.T) {
	got, stderr, code := run(t, "close", "-file", fixture)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	want, err := os.ReadFile(filepath.Join("..", "..", "testdata/fixtures/two_contract/expected/close.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("report differs from golden file\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestReimportIsReproducible(t *testing.T) {
	// Reimporting the same input must still produce ₹76, byte for byte.
	first, _, code := run(t, "close", "-file", fixture)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	second, _, code := run(t, "close", "-file", fixture)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if first != second {
		t.Fatal("two imports of the same file produced different reports")
	}
	if !strings.Contains(first, "₹76.00") {
		t.Fatalf("expected net ₹76.00 in report, got:\n%s", first)
	}
}

func TestCloseJSON(t *testing.T) {
	out, stderr, code := run(t, "close", "-file", fixture, "-json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	var c report.Close
	if err := json.Unmarshal([]byte(out), &c); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if c.Desk.NetMinor != 7600 || c.Desk.RealizedMinor != 5000 || c.Desk.FeesMinor != 400 {
		t.Fatalf("unexpected desk totals: %+v", c.Desk)
	}
	if c.Desk.UnrealizedChangeMinor != 3000 {
		t.Fatalf("unrealized change = %d, want 3000", c.Desk.UnrealizedChangeMinor)
	}
	if !c.Reconciled || !c.Desk.Complete {
		t.Fatal("report should be complete and reconciled")
	}
	if c.Label != "synthetic" || c.Seed == nil || *c.Seed != 42 {
		t.Fatalf("label/seed not carried: %s %v", c.Label, c.Seed)
	}
	if len(c.Traders) != 1 || c.Traders[0].NetMinor != 7600 {
		t.Fatalf("unexpected traders: %+v", c.Traders)
	}
}

func TestMissingFile(t *testing.T) {
	_, stderr, code := run(t, "close", "-file", "does-not-exist.json")
	if code != 1 || !strings.Contains(stderr, "desk close:") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestUnknownCommand(t *testing.T) {
	_, _, code := run(t, "replay")
	if code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
}

func TestHelp(t *testing.T) {
	out, _, code := run(t, "help")
	if code != 0 || !strings.Contains(out, "desk close") {
		t.Fatalf("exit %d, out %q", code, out)
	}
}
