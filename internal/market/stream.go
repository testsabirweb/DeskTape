package market

import (
	"encoding/json"
	"fmt"
	"io"
	"runtime"
	"sort"
	"sync"
	"time"
)

// StreamStats records what a streaming replay consumed.
type StreamStats struct {
	Events         int    `json:"events"`
	PeakAllocBytes uint64 `json:"peak_alloc_bytes"`
}

// Stream decodes a book event file incrementally and replays each partition
// in its own goroutine with a bounded queue between the decoder and the
// workers. Memory stays proportional to the queue, not the file.
func Stream(r io.Reader, workers, queue int) (*Dataset, []Partition, StreamStats, error) {
	if workers < 1 {
		workers = 1
	}
	if queue < 1 {
		queue = 1024
	}
	var ds Dataset

	var mu sync.Mutex
	states := map[Key]*streamState{}
	var wg sync.WaitGroup
	var workerErr error
	queues := map[Key]chan Event{}
	var stats StreamStats

	var m0 runtime.MemStats
	runtime.ReadMemStats(&m0)
	stats.PeakAllocBytes = m0.HeapAlloc

	// Decoder side: validate the document and forward rows with backpressure.
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, nil, stats, fmt.Errorf("parse book events: expected a JSON object")
	}
	seen := map[string]bool{}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, nil, stats, err
		}
		key, _ := keyTok.(string)
		if seen[key] {
			return nil, nil, stats, fmt.Errorf("parse book events: duplicate field %q", key)
		}
		seen[key] = true
		switch key {
		case "version":
			err = dec.Decode(&ds.Version)
		case "source":
			err = dec.Decode(&ds.Source)
		case "label":
			err = dec.Decode(&ds.Label)
		case "seed":
			err = dec.Decode(&ds.Seed)
		case "events":
			var open json.Token
			open, err = dec.Token()
			if err != nil || open != json.Delim('[') {
				return nil, nil, stats, fmt.Errorf("parse book events: events must be an array")
			}
			for dec.More() {
				var ej EventJSON
				if err := dec.Decode(&ej); err != nil {
					return nil, nil, stats, err
				}
				ev, err := ej.event()
				if err != nil {
					return nil, nil, stats, err
				}
				stats.Events++
				k := ev.Key
				mu.Lock()
				ch, ok := queues[k]
				if !ok {
					ch = make(chan Event, queue)
					queues[k] = ch
					st := &streamState{key: k, b: &book{bids: map[int64]int64{}, asks: map[int64]int64{}}}
					states[k] = st
					wg.Add(1)
					go func(st *streamState, ch chan Event) {
						defer wg.Done()
						for e := range ch {
							if err := st.add(e); err != nil {
								mu.Lock()
								if workerErr == nil {
									workerErr = err
								}
								mu.Unlock()
							}
						}
					}(st, ch)
				}
				mu.Unlock()
				ch <- ev
				if stats.Events%1000 == 0 {
					var m runtime.MemStats
					runtime.ReadMemStats(&m)
					if m.HeapAlloc > stats.PeakAllocBytes {
						stats.PeakAllocBytes = m.HeapAlloc
					}
				}
			}
			_, err = dec.Token() // closing ']'
		default:
			var raw json.RawMessage
			err = dec.Decode(&raw)
			if err == nil {
				return nil, nil, stats, fmt.Errorf("parse book events: unknown field %q", key)
			}
		}
		if err != nil {
			return nil, nil, stats, err
		}
	}
	if _, err := dec.Token(); err != nil { // closing '}'
		return nil, nil, stats, err
	}
	for _, ch := range queues {
		close(ch)
	}
	wg.Wait()
	if workerErr != nil {
		return nil, nil, stats, workerErr
	}
	if ds.Version == "" || (ds.Label != "synthetic" && ds.Label != "observed") {
		return nil, nil, stats, fmt.Errorf("book events: version and a synthetic/observed label are required")
	}
	if ds.Label == "observed" && ds.Source == "" {
		return nil, nil, stats, fmt.Errorf("book events: an observed book must name its source")
	}
	ds.EventCount = stats.Events

	out := make([]Partition, 0, len(states))
	for _, st := range states {
		p, err := st.finish()
		if err != nil {
			return nil, nil, stats, err
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key.String() < out[j].Key.String() })
	var m1 runtime.MemStats
	runtime.ReadMemStats(&m1)
	if m1.HeapAlloc > stats.PeakAllocBytes {
		stats.PeakAllocBytes = m1.HeapAlloc
	}
	return &ds, out, stats, nil
}

// event validates and converts one on-disk row.
func (ej EventJSON) event() (Event, error) {
	if ej.Venue == "" || ej.Instrument == "" || ej.Session == "" {
		return Event{}, fmt.Errorf("event: venue, instrument and session are required")
	}
	if ej.Seq < 1 {
		return Event{}, fmt.Errorf("event seq %d: must be positive", ej.Seq)
	}
	if ej.Size < 0 {
		return Event{}, fmt.Errorf("event seq %d: size must be non-negative", ej.Seq)
	}
	ts, err := time.Parse(time.RFC3339Nano, ej.Ts)
	if err != nil {
		return Event{}, fmt.Errorf("event seq %d: ts must be RFC3339: %w", ej.Seq, err)
	}
	kind := Kind(ej.Kind)
	if kind != Snapshot && kind != Delta {
		return Event{}, fmt.Errorf("event seq %d: kind %q must be SNAPSHOT or DELTA", ej.Seq, ej.Kind)
	}
	side := Side(ej.Side)
	if side != Bid && side != Ask {
		return Event{}, fmt.Errorf("event seq %d: side %q must be BID or ASK", ej.Seq, ej.Side)
	}
	return Event{
		Key:        Key{Venue: ej.Venue, Instrument: ej.Instrument, Session: ej.Session},
		Seq:        ej.Seq,
		Time:       ts.UTC(),
		Kind:       kind,
		Side:       side,
		PriceTicks: ej.PriceTicks,
		Size:       ej.Size,
	}, nil
}

// streamState applies rows of one partition incrementally.
type streamState struct {
	key     Key
	p       Partition
	b       *book
	lastSeq int64
	pending *message
}

func (s *streamState) add(e Event) error {
	if s.pending != nil {
		if e.Seq == s.pending.seq {
			if e.Kind != s.pending.kind {
				return fmt.Errorf("%s seq %d: rows mix %s and %s", s.key, e.Seq, s.pending.kind, e.Kind)
			}
			if !e.Time.Equal(s.pending.ts) {
				return fmt.Errorf("%s seq %d: rows share a sequence but differ in timestamp", s.key, e.Seq)
			}
			s.pending.rows = append(s.pending.rows, e)
			return nil
		}
		if e.Seq < s.pending.seq {
			return fmt.Errorf("%s seq %d follows seq %d out of sequence order", s.key, e.Seq, s.pending.seq)
		}
		if e.Time.Before(s.pending.ts) {
			return fmt.Errorf("%s seq %d at %s is timestamped before seq %d at %s",
				s.key, e.Seq, e.Time.Format(time.RFC3339Nano), s.pending.seq, s.pending.ts.Format(time.RFC3339Nano))
		}
		if err := s.flush(); err != nil {
			return err
		}
	}
	s.pending = &message{seq: e.Seq, ts: e.Time, kind: e.Kind, rows: []Event{e}}
	return nil
}

func (s *streamState) flush() error {
	if s.pending == nil {
		return nil
	}
	m := *s.pending
	s.pending = nil
	s.p.Messages++
	switch m.kind {
	case Snapshot:
		if m.seq < s.lastSeq {
			s.p.Ignored++
			return nil
		}
		s.b = &book{bids: map[int64]int64{}, asks: map[int64]int64{}}
		for _, r := range m.rows {
			s.b.apply(r)
		}
		s.lastSeq = m.seq
		s.p.Reliable = true
		s.p.Snapshots++
	case Delta:
		switch {
		case !s.p.Reliable:
			s.p.Ignored++
			s.lastSeq = m.seq
		case m.seq != s.lastSeq+1:
			s.p.Gaps++
			s.p.Reliable = false
			s.p.Ignored++
			s.lastSeq = m.seq
		default:
			for _, r := range m.rows {
				s.b.apply(r)
			}
			s.lastSeq = m.seq
			s.p.Applied++
		}
	}
	s.p.LastSeq = s.lastSeq
	s.p.History = append(s.p.History, s.b.state(m.ts, s.lastSeq, s.p.Reliable))
	s.p.times = append(s.p.times, m.ts)
	return nil
}

func (s *streamState) finish() (Partition, error) {
	if err := s.flush(); err != nil {
		return Partition{}, err
	}
	s.p.Key = s.key
	s.p.Checksum = s.b.checksum(s.p.Reliable, s.p.LastSeq)
	if len(s.p.times) > 0 {
		s.p.Book = s.b.state(s.p.times[len(s.p.times)-1], s.p.LastSeq, s.p.Reliable)
	}
	return s.p, nil
}
