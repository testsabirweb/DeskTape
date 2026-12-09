package market

import (
	"strings"
	"testing"
)

const streamDoc = `{"version":"v1","label":"synthetic","events":[
{"venue":"NSE","instrument":"A","session":"S","seq":1,"ts":"2026-12-09T10:00:00Z","kind":"SNAPSHOT","side":"BID","price_ticks":100,"size":5},
{"venue":"NSE","instrument":"A","session":"S","seq":1,"ts":"2026-12-09T10:00:00Z","kind":"SNAPSHOT","side":"ASK","price_ticks":101,"size":5},
{"venue":"NSE","instrument":"B","session":"S","seq":1,"ts":"2026-12-09T10:00:00Z","kind":"SNAPSHOT","side":"BID","price_ticks":200,"size":5},
{"venue":"NSE","instrument":"A","session":"S","seq":2,"ts":"2026-12-09T10:01:00Z","kind":"DELTA","side":"BID","price_ticks":100,"size":7},
{"venue":"NSE","instrument":"A","session":"S","seq":4,"ts":"2026-12-09T10:02:00Z","kind":"DELTA","side":"ASK","price_ticks":101,"size":6},
{"venue":"NSE","instrument":"A","session":"S","seq":5,"ts":"2026-12-09T10:03:00Z","kind":"SNAPSHOT","side":"BID","price_ticks":99,"size":4},
{"venue":"NSE","instrument":"A","session":"S","seq":5,"ts":"2026-12-09T10:03:00Z","kind":"SNAPSHOT","side":"ASK","price_ticks":100,"size":6}
]}`

func TestStreamMatchesReplay(t *testing.T) {
	ds, err := Decode(strings.NewReader(streamDoc))
	if err != nil {
		t.Fatal(err)
	}
	want, err := Replay(ds.Events, 2)
	if err != nil {
		t.Fatal(err)
	}
	gotDS, got, stats, err := Stream(strings.NewReader(streamDoc), 4, 8)
	if err != nil {
		t.Fatal(err)
	}
	if gotDS.Version != "v1" || stats.Events != len(ds.Events) {
		t.Fatalf("stream dataset %q events %d", gotDS.Version, stats.Events)
	}
	if len(got) != len(want) {
		t.Fatalf("partitions %d vs %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Key != want[i].Key || got[i].Checksum != want[i].Checksum ||
			got[i].Gaps != want[i].Gaps || got[i].LastSeq != want[i].LastSeq {
			t.Fatalf("partition %s differs: %+v vs %+v", want[i].Key, got[i], want[i])
		}
	}
}

func TestStreamRejectsUnknownField(t *testing.T) {
	_, _, _, err := Stream(strings.NewReader(`{"version":"v1","label":"synthetic","oops":1,"events":[]}`), 1, 4)
	if err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("unexpected error: %v", err)
	}
}
