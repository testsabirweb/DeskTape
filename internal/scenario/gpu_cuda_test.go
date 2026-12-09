//go:build cuda

package scenario

import (
	"testing"
	"time"

	"github.com/testsabirweb/DeskTape/internal/market"
)

func TestGPUMatchesCPU(t *testing.T) {
	req := Request{Key: key, Buy: true, Qty: 8, Arrival: base.Add(5 * time.Minute)}
	delays := []int64{0, 10 * 60 * 1000}
	mults := []Multiplier{{1, 2}, {1, 1}, {2, 1}}
	cpu, err := Run(book(t), req, delays, mults)
	if err != nil {
		t.Fatal(err)
	}
	gpu, err := RunGPU(book(t), req, delays, mults)
	if err != nil {
		t.Skipf("CUDA unavailable: %v", err)
	}
	if len(cpu) != len(gpu) {
		t.Fatalf("%d vs %d", len(cpu), len(gpu))
	}
	for i := range cpu {
		if cpu[i].FilledQty != gpu[i].FilledQty || cpu[i].FillValueTicks != gpu[i].FillValueTicks ||
			cpu[i].Excluded != gpu[i].Excluded || cpu[i].RequestedQty != gpu[i].RequestedQty ||
			cpu[i].BenchmarkMidX2 != gpu[i].BenchmarkMidX2 || cpu[i].DiffMidX2 != gpu[i].DiffMidX2 {
			t.Fatalf("scenario %d: cpu %+v gpu %+v", i, cpu[i], gpu[i])
		}
	}
}

func TestGPUParityEdgeCases(t *testing.T) {
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	k := key
	thin, err := market.Replay([]market.Event{
		{Key: k, Seq: 1, Time: base, Kind: market.Snapshot, Side: market.Ask, PriceTicks: 101, Size: 3},
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	oneSided, err := market.Replay([]market.Event{
		{Key: k, Seq: 1, Time: base, Kind: market.Snapshot, Side: market.Bid, PriceTicks: 100, Size: 5},
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	gapped, err := market.Replay([]market.Event{
		{Key: k, Seq: 1, Time: base, Kind: market.Snapshot, Side: market.Bid, PriceTicks: 100, Size: 5},
		{Key: k, Seq: 1, Time: base, Kind: market.Snapshot, Side: market.Ask, PriceTicks: 101, Size: 5},
		{Key: k, Seq: 3, Time: base.Add(time.Minute), Kind: market.Delta, Side: market.Ask, PriceTicks: 101, Size: 6},
	}, 1)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name  string
		parts []market.Partition
		req   Request
	}{
		{"thin book partial", thin, Request{Key: k, Buy: true, Qty: 8, Arrival: base.Add(time.Minute)}},
		{"one sided", oneSided, Request{Key: k, Buy: true, Qty: 2, Arrival: base.Add(time.Minute)}},
		{"gap excludes", gapped, Request{Key: k, Buy: true, Qty: 2, Arrival: base.Add(2 * time.Minute)}},
		{"before book", thin, Request{Key: k, Buy: true, Qty: 2, Arrival: base.Add(-time.Hour)}},
		{"equal timestamps", thin, Request{Key: k, Buy: true, Qty: 2, Arrival: base}},
	}
	for _, c := range cases {
		delays := []int64{0, 100}
		mults := []Multiplier{{1, 2}, {1, 1}, {2, 1}}
		cpu, err := Run(c.parts, c.req, delays, mults)
		if err != nil {
			t.Fatalf("%s cpu: %v", c.name, err)
		}
		gpu, err := RunGPU(c.parts, c.req, delays, mults)
		if err != nil {
			t.Fatalf("%s gpu: %v", c.name, err)
		}
		for i := range cpu {
			if cpu[i].FilledQty != gpu[i].FilledQty || cpu[i].FillValueTicks != gpu[i].FillValueTicks ||
				cpu[i].Excluded != gpu[i].Excluded || cpu[i].RequestedQty != gpu[i].RequestedQty {
				t.Fatalf("%s scenario %d: cpu %+v gpu %+v", c.name, i, cpu[i], gpu[i])
			}
		}
	}
}
