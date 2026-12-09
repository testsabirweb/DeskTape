// Package market reconstructs order books from sequenced snapshot and delta
// events. Events are partitioned by venue, instrument and session; each
// partition is replayed sequentially while independent partitions run in a
// bounded worker pool. Results are deterministic regardless of worker count.
package market

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"sort"
	"time"
)

// Kind is the message kind.
type Kind string

const (
	Snapshot Kind = "SNAPSHOT"
	Delta    Kind = "DELTA"
)

// Side is the book side a row belongs to.
type Side string

const (
	Bid Side = "BID"
	Ask Side = "ASK"
)

// Key identifies one independent book.
type Key struct {
	Venue      string `json:"venue"`
	Instrument string `json:"instrument"`
	Session    string `json:"session"`
}

func (k Key) String() string { return k.Venue + "/" + k.Instrument + "/" + k.Session }

// Event is one validated book row. All rows of one exchange message share
// Seq, Time and Kind.
type Event struct {
	Key        Key
	Seq        int64
	Time       time.Time
	Kind       Kind
	Side       Side
	PriceTicks int64
	Size       int64
}

// Level is one price level in a reconstructed book.
type Level struct {
	PriceTicks int64 `json:"price_ticks"`
	Size       int64 `json:"size"`
}

// BookState is a top-of-book view at one point in time.
type BookState struct {
	Time     string  `json:"time"`
	Seq      int64   `json:"seq"`
	Reliable bool    `json:"reliable"`
	Bids     []Level `json:"bids"` // highest price first
	Asks     []Level `json:"asks"` // lowest price first
}

// Depth is how many levels per side are kept in checkpoints and history.
const Depth = 10

// Partition is one reconstructed book.
type Partition struct {
	Key       Key         `json:"key"`
	Reliable  bool        `json:"reliable"`
	LastSeq   int64       `json:"last_seq"`
	Messages  int         `json:"messages"`
	Applied   int         `json:"applied_messages"`
	Ignored   int         `json:"ignored_messages"`
	Gaps      int         `json:"gaps"`
	Snapshots int         `json:"snapshots"`
	Checksum  uint64      `json:"checksum"`
	Book      BookState   `json:"book"`
	History   []BookState `json:"-"`

	times []time.Time
}

// AsOf returns the latest reliable book at or before ts. History times are
// non-decreasing within a partition, so a quote after ts can never leak
// into the answer.
func (p *Partition) AsOf(ts time.Time) (BookState, bool) {
	lo, hi := 0, len(p.times)-1
	best := -1
	for lo <= hi {
		mid := (lo + hi) / 2
		if !p.times[mid].After(ts) {
			best = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if best < 0 || !p.History[best].Reliable {
		// A book after a sequence gap is not valid, and a pre-gap book is
		// stale: neither may answer a lookup in the gap.
		return BookState{}, false
	}
	return p.History[best], true
}

// Replay reconstructs every partition using at most workers goroutines.
// Partitions are independent; within a partition events are applied in
// sequence order. Results are sorted by key.
func Replay(events []Event, workers int) ([]Partition, error) {
	if workers < 1 {
		workers = 1
	}
	grouped := map[Key][]Event{}
	var order []Key
	for _, e := range events {
		if _, ok := grouped[e.Key]; !ok {
			order = append(order, e.Key)
		}
		grouped[e.Key] = append(grouped[e.Key], e)
	}
	sort.Slice(order, func(i, j int) bool { return order[i].String() < order[j].String() })
	if workers > len(order) {
		workers = len(order)
	}

	type job struct {
		index int
		key   Key
		evs   []Event
	}
	type outcome struct {
		index int
		part  Partition
		err   error
	}
	jobs := make(chan job)
	results := make(chan outcome, len(order))
	for w := 0; w < workers; w++ {
		go func() {
			for j := range jobs {
				p, err := replayPartition(j.key, j.evs)
				results <- outcome{index: j.index, part: p, err: err}
			}
		}()
	}
	go func() {
		for i, k := range order {
			jobs <- job{index: i, key: k, evs: grouped[k]}
		}
		close(jobs)
	}()

	parts := make([]Partition, len(order))
	var firstErr error
	errIdx := len(order)
	for range order {
		r := <-results
		if r.err != nil {
			if r.index < errIdx {
				firstErr, errIdx = r.err, r.index
			}
			continue
		}
		parts[r.index] = r.part
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return parts, nil
}

type message struct {
	seq  int64
	ts   time.Time
	kind Kind
	rows []Event
}

func groupMessages(evs []Event) ([]message, error) {
	var msgs []message
	for _, e := range evs {
		if n := len(msgs); n > 0 && msgs[n-1].seq == e.Seq {
			m := &msgs[n-1]
			if e.Kind != m.kind {
				return nil, fmt.Errorf("%s seq %d: rows mix %s and %s", e.Key, e.Seq, m.kind, e.Kind)
			}
			if !e.Time.Equal(m.ts) {
				return nil, fmt.Errorf("%s seq %d: rows share a sequence but differ in timestamp", e.Key, e.Seq)
			}
			m.rows = append(m.rows, e)
			continue
		}
		if n := len(msgs); n > 0 && e.Seq < msgs[n-1].seq {
			return nil, fmt.Errorf("%s seq %d follows seq %d out of sequence order", e.Key, e.Seq, msgs[n-1].seq)
		}
		if n := len(msgs); n > 0 && e.Time.Before(msgs[n-1].ts) {
			return nil, fmt.Errorf("%s seq %d at %s is timestamped before seq %d at %s",
				e.Key, e.Seq, e.Time.Format(time.RFC3339Nano), msgs[n-1].seq, msgs[n-1].ts.Format(time.RFC3339Nano))
		}
		msgs = append(msgs, message{seq: e.Seq, ts: e.Time, kind: e.Kind, rows: []Event{e}})
	}
	return msgs, nil
}

type book struct {
	bids map[int64]int64
	asks map[int64]int64
}

func (b *book) apply(e Event) {
	m := b.bids
	if e.Side == Ask {
		m = b.asks
	}
	if e.Size == 0 {
		delete(m, e.PriceTicks)
		return
	}
	m[e.PriceTicks] = e.Size
}

func (b *book) state(ts time.Time, seq int64, reliable bool) BookState {
	st := BookState{Time: ts.UTC().Format(time.RFC3339Nano), Seq: seq, Reliable: reliable}
	st.Bids = top(b.bids, true)
	st.Asks = top(b.asks, false)
	return st
}

func top(m map[int64]int64, desc bool) []Level {
	out := make([]Level, 0, len(m))
	for p, s := range m {
		out = append(out, Level{PriceTicks: p, Size: s})
	}
	sort.Slice(out, func(i, j int) bool {
		if desc {
			return out[i].PriceTicks > out[j].PriceTicks
		}
		return out[i].PriceTicks < out[j].PriceTicks
	})
	if len(out) > Depth {
		out = out[:Depth]
	}
	return out
}

func (b *book) checksum(reliable bool, lastSeq int64) uint64 {
	h := fnv.New64a()
	var buf [24]byte
	put := func(v uint64) {
		for i := 0; i < 8; i++ {
			buf[i] = byte(v >> (8 * i))
		}
		h.Write(buf[:8])
	}
	put(boolBit(reliable))
	put(uint64(lastSeq))
	for _, side := range []struct {
		book map[int64]int64
		desc bool
	}{{b.bids, true}, {b.asks, false}} {
		levels := top(side.book, side.desc)
		put(uint64(len(levels)))
		for _, l := range levels {
			put(uint64(l.PriceTicks))
			put(uint64(l.Size))
		}
	}
	return h.Sum64()
}

func boolBit(v bool) uint64 {
	if v {
		return 1
	}
	return 0
}

func replayPartition(key Key, evs []Event) (Partition, error) {
	msgs, err := groupMessages(evs)
	if err != nil {
		return Partition{}, err
	}
	p := Partition{Key: key}
	b := &book{bids: map[int64]int64{}, asks: map[int64]int64{}}
	var lastSeq int64
	for _, m := range msgs {
		p.Messages++
		switch m.kind {
		case Snapshot:
			if m.seq < lastSeq {
				p.Ignored++
				continue
			}
			b = &book{bids: map[int64]int64{}, asks: map[int64]int64{}}
			for _, r := range m.rows {
				b.apply(r)
			}
			lastSeq = m.seq
			p.Reliable = true
			p.Snapshots++
		case Delta:
			switch {
			case !p.Reliable && p.Snapshots == 0:
				// No snapshot yet: the book cannot be reconstructed.
				p.Ignored++
				lastSeq = m.seq
			case !p.Reliable:
				// Still waiting for a restoring snapshot.
				p.Ignored++
				lastSeq = m.seq
			case m.seq != lastSeq+1:
				p.Gaps++
				p.Reliable = false
				p.Ignored++
				lastSeq = m.seq
			default:
				for _, r := range m.rows {
					b.apply(r)
				}
				lastSeq = m.seq
				p.Applied++
			}
		default:
			return Partition{}, fmt.Errorf("%s seq %d: unknown kind %q", key, m.seq, m.kind)
		}
		p.LastSeq = lastSeq
		p.History = append(p.History, b.state(m.ts, lastSeq, p.Reliable))
		p.times = append(p.times, m.ts)
	}
	p.Checksum = b.checksum(p.Reliable, p.LastSeq)
	p.Book = b.state(lastTime(msgs), p.LastSeq, p.Reliable)
	return p, nil
}

func lastTime(msgs []message) time.Time {
	if len(msgs) == 0 {
		return time.Time{}
	}
	return msgs[len(msgs)-1].ts
}

// Dataset is a parsed book event file.
type Dataset struct {
	Version    string
	Source     string
	Seed       *int64
	Label      string
	Events     []Event
	EventCount int // source rows; set even when streaming without materialising
}

// Load reads a book event file.
func Load(path string) (*Dataset, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Decode(f)
}

// File is the on-disk book event document.
type File struct {
	Version string      `json:"version"`
	Source  string      `json:"source,omitempty"`
	Seed    *int64      `json:"seed,omitempty"`
	Label   string      `json:"label"`
	Events  []EventJSON `json:"events"`
}

// EventJSON is one row of the on-disk document.
type EventJSON struct {
	Venue      string `json:"venue"`
	Instrument string `json:"instrument"`
	Session    string `json:"session"`
	Seq        int64  `json:"seq"`
	Ts         string `json:"ts"`
	Kind       string `json:"kind"`
	Side       string `json:"side"`
	PriceTicks int64  `json:"price_ticks"`
	Size       int64  `json:"size"`
}

// Decode parses and validates a book event document.
func Decode(r io.Reader) (*Dataset, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var f File
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("parse book events: %w", err)
	}
	if f.Version == "" {
		return nil, fmt.Errorf("book events: version is required")
	}
	if f.Label != "synthetic" && f.Label != "observed" {
		return nil, fmt.Errorf("book events: label %q must be synthetic or observed", f.Label)
	}
	if f.Label == "observed" && f.Source == "" {
		return nil, fmt.Errorf("book events: an observed book must name its source")
	}
	out := make([]Event, 0, len(f.Events))
	for i, e := range f.Events {
		if e.Venue == "" || e.Instrument == "" || e.Session == "" {
			return nil, fmt.Errorf("events[%d]: venue, instrument and session are required", i)
		}
		if e.Seq < 1 {
			return nil, fmt.Errorf("events[%d]: seq must be positive", i)
		}
		if e.Size < 0 {
			return nil, fmt.Errorf("events[%d]: size must be non-negative", i)
		}
		ts, err := time.Parse(time.RFC3339Nano, e.Ts)
		if err != nil {
			return nil, fmt.Errorf("events[%d]: ts must be RFC3339: %w", i, err)
		}
		kind := Kind(e.Kind)
		if kind != Snapshot && kind != Delta {
			return nil, fmt.Errorf("events[%d]: kind %q must be SNAPSHOT or DELTA", i, e.Kind)
		}
		side := Side(e.Side)
		if side != Bid && side != Ask {
			return nil, fmt.Errorf("events[%d]: side %q must be BID or ASK", i, e.Side)
		}
		out = append(out, Event{
			Key:        Key{Venue: e.Venue, Instrument: e.Instrument, Session: e.Session},
			Seq:        e.Seq,
			Time:       ts.UTC(),
			Kind:       kind,
			Side:       side,
			PriceTicks: e.PriceTicks,
			Size:       e.Size,
		})
	}
	return &Dataset{Version: f.Version, Source: f.Source, Seed: f.Seed, Label: f.Label, Events: out, EventCount: len(out)}, nil
}
