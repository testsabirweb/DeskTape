package market

import (
	"fmt"
	"testing"
	"time"
)

// benchmarkEvents builds a deterministic multi-partition stream: a snapshot
// plus deltas for each book, with latest-level updates spread across sides.
func benchmarkEvents(partitions, messages int) []Event {
	base := at(0)
	var evs []Event
	for i := 0; i < partitions; i++ {
		k := Key{Venue: "NSE", Instrument: fmt.Sprintf("INST%d", i), Session: "S1"}
		evs = append(evs, snapshot(k, 1, base, 10000, 10001)...)
		for seq := 2; seq <= messages; seq++ {
			side := Bid
			price := int64(10000 - seq%40)
			if seq%2 == 0 {
				side = Ask
				price = int64(10001 + seq%40)
			}
			evs = append(evs, delta(k, int64(seq), base.Add(time.Duration(seq)*time.Millisecond), side, price, int64(seq%50+1)))
		}
	}
	return evs
}

func BenchmarkReplay(b *testing.B) {
	const partitions, messages = 8, 5000
	evs := benchmarkEvents(partitions, messages)
	eventCount := len(evs)
	for _, workers := range []int{1, 2, 4, 8} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			b.ReportAllocs()
			var last uint64
			for i := 0; i < b.N; i++ {
				parts, err := Replay(evs, workers)
				if err != nil {
					b.Fatal(err)
				}
				last = parts[len(parts)-1].Checksum
			}
			_ = last
			b.ReportMetric(float64(eventCount)*float64(b.N)/b.Elapsed().Seconds(), "events/s")
		})
	}
}
