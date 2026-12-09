package market

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func at(min int) time.Time {
	return time.Date(2026, 12, 9, 10, min, 0, 0, time.UTC)
}

func snapshot(key Key, seq int64, t time.Time, bid, ask int64) []Event {
	return []Event{
		{Key: key, Seq: seq, Time: t, Kind: Snapshot, Side: Bid, PriceTicks: bid, Size: 10},
		{Key: key, Seq: seq, Time: t, Kind: Snapshot, Side: Ask, PriceTicks: ask, Size: 10},
	}
}

func delta(key Key, seq int64, t time.Time, side Side, price, size int64) Event {
	return Event{Key: key, Seq: seq, Time: t, Kind: Delta, Side: side, PriceTicks: price, Size: size}
}

var key = Key{Venue: "NSE", Instrument: "NIFTY-FUT", Session: "2026-12-09"}

func TestOneWorkerEqualsMany(t *testing.T) {
	base := at(0)
	var evs []Event
	for i := 0; i < 4; i++ {
		k := Key{Venue: "NSE", Instrument: fmt.Sprintf("INST%d", i), Session: "S1"}
		evs = append(evs, snapshot(k, 1, base, 100, 101)...)
		for seq := int64(2); seq <= 40; seq++ {
			if i == 2 && seq == 20 {
				continue // sequence gap
			}
			side := Bid
			price := int64(100 - seq/4)
			if seq%2 == 0 {
				side = Ask
				price = 101 + seq/4
			}
			evs = append(evs, delta(k, seq, base.Add(time.Duration(seq)*time.Minute), side, price, seq%5))
		}
	}
	one, err := Replay(evs, 1)
	if err != nil {
		t.Fatal(err)
	}
	many, err := Replay(evs, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(one) != len(many) {
		t.Fatalf("partition counts differ: %d vs %d", len(one), len(many))
	}
	for i := range one {
		if one[i].Checksum != many[i].Checksum {
			t.Fatalf("%s checksum differs by worker count", one[i].Key)
		}
		if one[i].Gaps != many[i].Gaps || one[i].Applied != many[i].Applied || one[i].Ignored != many[i].Ignored {
			t.Fatalf("%s counters differ: %+v vs %+v", one[i].Key, one[i], many[i])
		}
		if !sameLevels(one[i].Book.Bids, many[i].Book.Bids) || !sameLevels(one[i].Book.Asks, many[i].Book.Asks) {
			t.Fatalf("%s book differs by worker count", one[i].Key)
		}
		for _, when := range []time.Time{base.Add(10 * time.Minute), base.Add(30 * time.Minute)} {
			a, okA := one[i].AsOf(when)
			b, okB := many[i].AsOf(when)
			if okA != okB || !sameLevels(a.Bids, b.Bids) || !sameLevels(a.Asks, b.Asks) {
				t.Fatalf("%s as-of differs by worker count", one[i].Key)
			}
		}
	}
	if one[2].Gaps != 1 || one[2].Reliable {
		t.Fatalf("INST2 should have one unresolved gap: %+v", one[2])
	}
}

func sameLevels(a, b []Level) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestGapMarksUnreliableUntilSnapshot(t *testing.T) {
	evs := snapshot(key, 1, at(0), 100, 101)
	evs = append(evs,
		delta(key, 2, at(1), Bid, 100, 12),
		delta(key, 3, at(2), Ask, 101, 7),
		delta(key, 5, at(3), Bid, 99, 9), // seq 4 missing
		delta(key, 6, at(4), Bid, 99, 8),
	)
	evs = append(evs, snapshot(key, 7, at(10), 98, 100)...)
	evs = append(evs, delta(key, 8, at(11), Bid, 98, 9))

	parts, err := Replay(evs, 2)
	if err != nil {
		t.Fatal(err)
	}
	p := parts[0]
	if p.Gaps != 1 || p.Ignored != 2 || p.Applied != 3 || p.Snapshots != 2 {
		t.Fatalf("counters: %+v", p)
	}
	if !p.Reliable || p.LastSeq != 8 {
		t.Fatalf("snapshot should restore the book: %+v", p)
	}
	if _, ok := p.AsOf(at(3).Add(30 * time.Second)); ok {
		t.Fatal("as-of inside the gap must not return a book")
	}
	if st, ok := p.AsOf(at(2).Add(30 * time.Second)); !ok || st.Seq != 3 {
		t.Fatalf("as-of before the gap should return seq 3: %+v ok=%v", st, ok)
	}
	if st, ok := p.AsOf(at(11).Add(30 * time.Second)); !ok || st.Seq != 8 {
		t.Fatalf("as-of after restore should return seq 8: %+v ok=%v", st, ok)
	}
}

func TestAsOfNeverLeaksLaterQuote(t *testing.T) {
	evs := snapshot(key, 1, at(0), 100, 101)
	evs = append(evs, delta(key, 2, at(5), Bid, 105, 3))

	parts, err := Replay(evs, 1)
	if err != nil {
		t.Fatal(err)
	}
	p := parts[0]
	before, ok := p.AsOf(at(2))
	if !ok || before.Bids[0].PriceTicks != 100 {
		t.Fatalf("as-of 10:02 = %+v", before)
	}
	after, ok := p.AsOf(at(6))
	if !ok || after.Bids[0].PriceTicks != 105 {
		t.Fatalf("as-of 10:06 = %+v", after)
	}
}

func TestDeltaBeforeSnapshotIgnored(t *testing.T) {
	evs := []Event{delta(key, 1, at(0), Bid, 100, 5)}
	evs = append(evs, snapshot(key, 2, at(1), 100, 101)...)
	parts, err := Replay(evs, 1)
	if err != nil {
		t.Fatal(err)
	}
	if parts[0].Reliable != true || parts[0].Ignored != 1 || parts[0].Snapshots != 1 {
		t.Fatalf("partition: %+v", parts[0])
	}
}

func TestOutOfOrderSequenceRejected(t *testing.T) {
	evs := snapshot(key, 5, at(0), 100, 101)
	evs = append(evs, delta(key, 3, at(1), Bid, 100, 4))
	if _, err := Replay(evs, 1); err == nil || !strings.Contains(err.Error(), "out of sequence") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBackwardsTimestampRejected(t *testing.T) {
	evs := snapshot(key, 1, at(5), 100, 101)
	evs = append(evs, delta(key, 2, at(0), Bid, 100, 4))
	if _, err := Replay(evs, 1); err == nil || !strings.Contains(err.Error(), "timestamped before") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDecodeValidation(t *testing.T) {
	ok := `{"version":"v1","label":"synthetic","events":[{"venue":"NSE","instrument":"X","session":"S","seq":1,"ts":"2026-12-09T10:00:00Z","kind":"SNAPSHOT","side":"BID","price_ticks":100,"size":5}]}`
	if _, err := Decode(strings.NewReader(ok)); err != nil {
		t.Fatal(err)
	}
	bad := []string{
		`{"version":"v1","label":"nope","events":[]}`,
		`{"version":"","label":"synthetic","events":[]}`,
		`{"version":"v1","label":"synthetic","events":[{"venue":"NSE","instrument":"X","session":"S","seq":1,"ts":"2026-12-09T10:00:00Z","kind":"SNAPSHOT","side":"MID","price_ticks":100,"size":5}]}`,
		`{"version":"v1","label":"synthetic","events":[{"venue":"NSE","instrument":"X","session":"S","seq":0,"ts":"2026-12-09T10:00:00Z","kind":"SNAPSHOT","side":"BID","price_ticks":100,"size":5}]}`,
	}
	for i, doc := range bad {
		if _, err := Decode(strings.NewReader(doc)); err == nil {
			t.Fatalf("case %d should fail", i)
		}
	}
}
