//go:build cuda

package gpusim

import "testing"

func TestGPUParity(t *testing.T) {
	var sc []Scenario
	for i := 0; i < 1000; i++ {
		sc = append(sc, Scenario{
			Buy:  i%3 != 0,
			Qty:  int64(i%20 + 1),
			Bids: []Level{{100, 5}, {99, 7}, {98, 9}},
			Asks: []Level{{101, 4}, {102, 6}, {103, 8}},
		})
	}
	sc = append(sc, Scenario{Buy: true, Qty: 5}) // empty book
	want := RunCPU(sc)
	got, err := Run(sc)
	if err != nil {
		t.Skipf("CUDA unavailable: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("length %d vs %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("scenario %d: gpu %+v cpu %+v", i, got[i], want[i])
		}
	}
}
