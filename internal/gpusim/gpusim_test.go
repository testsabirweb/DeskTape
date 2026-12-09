package gpusim

import (
	"errors"
	"testing"
)

func TestRunCPUConsumesLevels(t *testing.T) {
	sc := []Scenario{
		{Buy: true, Qty: 8, Bids: []Level{{100, 10}}, Asks: []Level{{101, 5}, {102, 7}}},
		{Buy: false, Qty: 4, Bids: []Level{{100, 10}}, Asks: []Level{{101, 5}}},
		{Buy: true, Qty: 3, Asks: nil},
	}
	out := RunCPU(sc)
	if out[0].FilledQty != 8 || out[0].FillValueTicks != 5*101+3*102 {
		t.Fatalf("buy = %+v", out[0])
	}
	if out[1].FilledQty != 4 || out[1].FillValueTicks != 400 {
		t.Fatalf("sell = %+v", out[1])
	}
	if out[2].FilledQty != 0 || out[2].FillValueTicks != 0 {
		t.Fatalf("empty side = %+v", out[2])
	}
}

func TestRunWithoutCUDA(t *testing.T) {
	if _, err := Run([]Scenario{{Buy: true, Qty: 1}}); err != nil && !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unexpected error: %v", err)
	}
}
