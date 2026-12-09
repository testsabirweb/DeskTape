//go:build cuda

package scenario

import (
	"testing"
	"time"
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
