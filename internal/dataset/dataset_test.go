package dataset

import (
	"strconv"
	"strings"
	"testing"
)

const header = `{
  "version": "v1",
  "label": "synthetic",
  "currency": "INR",
  "instruments": [{"id":"FUT","underlying":"NIFTY","tick_value_minor":1000,"currency":"INR"}],`

func decode(t *testing.T, body string) *Dataset {
	t.Helper()
	d, err := Decode(strings.NewReader(header + body + "}"))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func decodeErr(t *testing.T, body string) error {
	t.Helper()
	_, err := Decode(strings.NewReader(header + body + "}"))
	if err == nil {
		t.Fatal("want error")
	}
	return err
}

func fill(id, side string, qty, px, fee int64, ts, extra string) string {
	return `{"source_event_id":"E-` + id + `","execution_id":"` + id + `","order_id":"O-` + id +
		`","trader":"T1","strategy":"s","instrument":"FUT","side":"` + side +
		`","qty":` + itoa(qty) + `,"price_ticks":` + itoa(px) + `,"fee_minor":` + itoa(fee) +
		`,"ts":"` + ts + `"` + extra + `}`
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

func TestDuplicateExecutionDropped(t *testing.T) {
	ts := "2026-12-09T09:00:00Z"
	f := fill("X1", "BUY", 1, 100, 0, ts, "")
	d := decode(t, `"fills":[`+f+`,`+f+`]`)
	if len(d.Fills) != 1 || d.DuplicatesDropped != 1 {
		t.Fatalf("fills %d duplicates %d", len(d.Fills), d.DuplicatesDropped)
	}
	l, _, err := d.Ledger()
	if err != nil {
		t.Fatal(err)
	}
	if l.Positions()[0].FillCount != 1 {
		t.Fatal("duplicate must not be applied twice")
	}
}

func TestConflictingDuplicateRejected(t *testing.T) {
	ts := "2026-12-09T09:00:00Z"
	err := decodeErr(t, `"fills":[`+
		fill("X1", "BUY", 1, 100, 0, ts, "")+`,`+
		fill("X1", "BUY", 2, 100, 0, ts, "")+`]`)
	if !strings.Contains(err.Error(), "different content") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCorrectionReplacesExecution(t *testing.T) {
	d := decode(t, `"fills":[`+
		fill("X1", "BUY", 1, 100, 0, "2026-12-09T09:00:00Z", "")+`,`+
		fill("X2", "SELL", 1, 105, 0, "2026-12-09T09:01:00Z", "")+`,`+
		fill("X3", "SELL", 1, 104, 0, "2026-12-09T09:05:00Z", `,"corrects":"X2"`)+`]`)
	if d.CorrectionsApplied != 1 {
		t.Fatalf("corrections = %d", d.CorrectionsApplied)
	}
	l, _, err := d.Ledger()
	if err != nil {
		t.Fatal(err)
	}
	p := l.Positions()[0]
	if p.RealizedMinor != 4000 {
		t.Fatalf("realized = %d, want 4000 (corrected price 104)", p.RealizedMinor)
	}
	if len(p.ExecutionIDs) != 2 || p.ExecutionIDs[1] != "X3" {
		t.Fatalf("executions = %v", p.ExecutionIDs)
	}
}

func TestCorrectionOfCorrectionRejected(t *testing.T) {
	err := decodeErr(t, `"fills":[`+
		fill("X1", "BUY", 1, 100, 0, "2026-12-09T09:00:00Z", "")+`,`+
		fill("X2", "BUY", 1, 100, 0, "2026-12-09T09:01:00Z", `,"corrects":"X1"`)+`,`+
		fill("X3", "BUY", 1, 100, 0, "2026-12-09T09:02:00Z", `,"corrects":"X2"`)+`]`)
	if !strings.Contains(err.Error(), "correction chains") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestUnknownCorrectionTargetRejected(t *testing.T) {
	err := decodeErr(t, `"fills":[`+
		fill("X1", "BUY", 1, 100, 0, "2026-12-09T09:00:00Z", `,"corrects":"NOPE"`)+`]`)
	if !strings.Contains(err.Error(), "unknown execution") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestUnknownStrategyNormalized(t *testing.T) {
	f := strings.Replace(fill("X1", "BUY", 1, 100, 0, "2026-12-09T09:00:00Z", ""), `"strategy":"s"`, `"strategy":"  "`, 1)
	d := decode(t, `"fills":[`+f+`]`)
	if d.Fills[0].Strategy != UnknownStrategy || d.UnknownStrategyFills != 1 {
		t.Fatalf("strategy %q count %d", d.Fills[0].Strategy, d.UnknownStrategyFills)
	}
}

func TestUnsortedTimestampsRejected(t *testing.T) {
	err := decodeErr(t, `"fills":[`+
		fill("X1", "BUY", 1, 100, 0, "2026-12-09T09:01:00Z", "")+`,`+
		fill("X2", "BUY", 1, 100, 0, "2026-12-09T09:00:00Z", "")+`]`)
	if !strings.Contains(err.Error(), "time order") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestUnknownFieldRejected(t *testing.T) {
	err := decodeErr(t, `"fillz":[]`)
	if !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBadLabelRejected(t *testing.T) {
	_, err := Decode(strings.NewReader(`{"version":"v1","label":"made-up","currency":"INR","instruments":[{"id":"F","tick_value_minor":1000,"currency":"INR"}],"fills":[]}`))
	if err == nil || !strings.Contains(err.Error(), "label") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestOpeningWithoutPriorMarkIsIncomplete(t *testing.T) {
	d := decode(t, `"opening":[{"lot_id":"L1","trader":"T1","strategy":"s","instrument":"FUT","qty":1,"cost_ticks":100}],"fills":[]`)
	l, _, err := d.Ledger()
	if err != nil {
		t.Fatal(err)
	}
	v := l.Positions()[0].Value(0, false)
	if v.Complete {
		t.Fatal("opening inventory without prior mark must be incomplete")
	}
}

func TestDuplicateWithDifferentCorrectionRejected(t *testing.T) {
	ts := "2026-12-09T09:00:00Z"
	plain := fill("A", "BUY", 1, 100, 0, ts, "")
	correcting := fill("A", "BUY", 1, 100, 0, ts, `,"corrects":"B"`)
	b := fill("B", "SELL", 1, 100, 0, "2026-12-09T09:01:00Z", "")
	err := decodeErr(t, `"fills":[`+plain+`,`+correcting+`,`+b+`]`)
	if !strings.Contains(err.Error(), "different content") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestOpeningStrategyNormalized(t *testing.T) {
	d := decode(t, `"opening":[{"lot_id":"L1","trader":"T1","strategy":"  s  ","instrument":"FUT","qty":1,"cost_ticks":100,"prior_mark_ticks":100}],"fills":[`+
		fill("X1", "SELL", 1, 100, 0, "2026-12-09T09:00:00Z", "")+`]`)
	l, _, err := d.Ledger()
	if err != nil {
		t.Fatal(err)
	}
	ps := l.Positions()
	if len(ps) != 1 || ps[0].Key.Strategy != "s" {
		t.Fatalf("opening and fill strategies must merge: %+v", ps)
	}
}

func TestSourceRetained(t *testing.T) {
	d, err := Decode(strings.NewReader(`{"version":"v1","source":"NSE F&O bhavcopy","label":"observed","currency":"INR",
  "instruments":[{"id":"F","tick_value_minor":1000,"currency":"INR"}],"fills":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if d.Source != "NSE F&O bhavcopy" {
		t.Fatalf("source = %q", d.Source)
	}
}

func TestObservedRequiresSource(t *testing.T) {
	_, err := Decode(strings.NewReader(`{"version":"v1","label":"observed","currency":"INR",
  "instruments":[{"id":"F","tick_value_minor":1000,"currency":"INR"}],"fills":[]}`))
	if err == nil || !strings.Contains(err.Error(), "source") {
		t.Fatalf("want source error, got %v", err)
	}
}
