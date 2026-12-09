package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/testsabirweb/DeskTape/internal/market"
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

const bookFixture = "../../testdata/fixtures/book_incident/book.json"

func TestBookReplay(t *testing.T) {
	out, stderr, code := run(t, "book", "-file", bookFixture, "-workers", "1")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	for _, want := range []string{"NSE/NIFTY-FUT/2026-12-09", "NSE/BANKNIFTY-FUT/2026-12-09", "GAPS"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}
	// The seeded gap in NIFTY-FUT is restored by the 10:15 snapshot.
	if !strings.Contains(out, "yes       10") {
		t.Fatalf("expected restored NIFTY book at seq 10:\n%s", out)
	}
}

func TestBookWorkersAgree(t *testing.T) {
	one, _, code := run(t, "book", "-file", bookFixture, "-workers", "1")
	if code != 0 {
		t.Fatal("workers 1 failed")
	}
	for _, n := range []string{"2", "4"} {
		many, _, code := run(t, "book", "-file", bookFixture, "-workers", n)
		if code != 0 {
			t.Fatalf("workers %s failed", n)
		}
		if one != many {
			t.Fatalf("replay with %s workers differs from single-worker replay", n)
		}
	}
}

func TestBookAsOf(t *testing.T) {
	out, _, code := run(t, "book", "-file", bookFixture,
		"-at", "2026-12-09T10:15:20Z", "-venue", "NSE", "-instrument", "NIFTY-FUT", "-session", "2026-12-09")
	if code != 0 {
		t.Fatal("as-of failed")
	}
	if !strings.Contains(out, "seq 9") || !strings.Contains(out, "bids: 97×10") {
		t.Fatalf("unexpected as-of book:\n%s", out)
	}

	// Inside the gap there is no reliable book.
	out, _, code = run(t, "book", "-file", bookFixture,
		"-at", "2026-12-09T10:13:10Z", "-venue", "NSE", "-instrument", "NIFTY-FUT", "-session", "2026-12-09")
	if code != 0 || !strings.Contains(out, "no reliable book") {
		t.Fatalf("gap lookup should find no book, exit %d:\n%s", code, out)
	}
}

func TestBookAsOfRequiresKey(t *testing.T) {
	_, stderr, code := run(t, "book", "-file", bookFixture, "-at", "2026-12-09T10:15:20Z")
	if code != 2 || !strings.Contains(stderr, "requires") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestBookJSON(t *testing.T) {
	out, _, code := run(t, "book", "-file", bookFixture, "-workers", "2", "-json")
	if code != 0 {
		t.Fatal("json failed")
	}
	var f struct {
		Version    string             `json:"version"`
		Partitions []market.Partition `json:"partitions"`
	}
	if err := json.Unmarshal([]byte(out), &f); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if f.Version != "book-incident-v1" || len(f.Partitions) != 2 {
		t.Fatalf("unexpected JSON: %+v", f)
	}
}

func TestBookCheckpoint(t *testing.T) {
	dir := t.TempDir()
	out, stderr, code := run(t, "book", "-file", bookFixture, "-workers", "2", "-checkpoint", dir)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.Contains(out, "Checkpoint written") {
		t.Fatalf("missing write notice:\n%s", out)
	}
	out, stderr, code = run(t, "book", "-file", bookFixture, "-workers", "4", "-checkpoint", dir)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.Contains(out, "Checkpoint verified") {
		t.Fatalf("missing verify notice:\n%s", out)
	}
}

func TestBookStream(t *testing.T) {
	out, stderr, code := run(t, "book", "-file", bookFixture, "-stream", "-workers", "2")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.Contains(out, "Streamed 19 events") || !strings.Contains(out, "97×8") {
		t.Fatalf("stream output:\n%s", out)
	}
}

func TestScenarioCLI(t *testing.T) {
	out, stderr, code := run(t, "scenario", "-book", bookFixture,
		"-venue", "NSE", "-instrument", "NIFTY-FUT", "-session", "2026-12-09",
		"-side", "BUY", "-qty", "5", "-at", "2026-12-09T10:10:00Z",
		"-delays", "0", "-sizes", "1")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	// 4 displayed @101 plus 1 @102 at 10:06.
	if !strings.Contains(out, "506") || !strings.Contains(out, "Coverage by scenario") {
		t.Fatalf("scenario output:\n%s", out)
	}
}

func TestScenarioSimulatedPnL(t *testing.T) {
	out, stderr, code := run(t, "scenario", "-book", bookFixture,
		"-venue", "NSE", "-instrument", "NIFTY-FUT", "-session", "2026-12-09",
		"-side", "BUY", "-qty", "5", "-at", "2026-12-09T10:10:00Z",
		"-delays", "0", "-sizes", "1",
		"-dataset", "../../testdata/fixtures/incident_three_traders/dataset.json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.Contains(out, "-₹160.00") {
		t.Fatalf("missing simulated P&L:\n%s", out)
	}
}

func TestTCACLI(t *testing.T) {
	out, stderr, code := run(t, "tca",
		"-dataset", "../../testdata/fixtures/tca/dataset.json",
		"-book", "../../testdata/fixtures/tca/book.json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.Contains(out, "total slippage +5 half-ticks") || !strings.Contains(out, "X1") {
		t.Fatalf("tca output:\n%s", out)
	}
}

func TestBookStreamCheckpoint(t *testing.T) {
	dir := t.TempDir()
	if out, stderr, code := run(t, "book", "-file", bookFixture, "-stream", "-checkpoint", dir); code != 0 || !strings.Contains(out, "Checkpoint written") {
		t.Fatalf("write: exit %d %s\n%s", code, stderr, out)
	}
	if out, stderr, code := run(t, "book", "-file", bookFixture, "-stream", "-workers", "3", "-checkpoint", dir); code != 0 || !strings.Contains(out, "Checkpoint verified") {
		t.Fatalf("verify: exit %d %s\n%s", code, stderr, out)
	}
}

func TestScenarioOpeningInventoryPnL(t *testing.T) {
	out, stderr, code := run(t, "scenario", "-book", bookFixture,
		"-venue", "NSE", "-instrument", "NIFTY-FUT", "-session", "2026-12-09",
		"-side", "BUY", "-qty", "1", "-at", "2026-12-09T10:10:00Z",
		"-delays", "0", "-sizes", "1",
		"-dataset", "../../testdata/fixtures/incident_three_traders/dataset.json",
		"-opening-qty", "1", "-opening-cost", "95", "-opening-prior-mark", "100")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if !strings.Contains(out, "-₹50.00") {
		t.Fatalf("opening inventory not valued:\n%s", out)
	}
}
