package analyst

import "testing"

func TestUnverifiedAmounts(t *testing.T) {
	transcript := []chatMessage{{Role: "tool", Content: `{"net":"₹76.00","fees":"₹4.00"}`}}
	missing := UnverifiedAmounts("Net ₹76.00 with fees ₹4.00; slippage ₹9.99.", transcript)
	if len(missing) != 1 || missing[0] != "₹9.99" {
		t.Fatalf("missing = %v", missing)
	}
}

func TestUnverifiedAmountsCatchesWholeRupeeAndScaling(t *testing.T) {
	transcript := []chatMessage{{Role: "tool", Content: `{"notional":"₹3,060.00","net":"-₹9,835.00","fee":"₹20.00"}`}}
	answer := "Notional ₹306,000 (really ₹3,060), net ₹9,835.00, fee ₹20, and ₹3 more."
	missing := UnverifiedAmounts(answer, transcript)
	want := map[string]bool{"₹306,000": true, "₹3": true}
	if len(missing) != len(want) {
		t.Fatalf("missing = %q", missing)
	}
	for _, m := range missing {
		if !want[m] {
			t.Fatalf("unexpected unverified %q in %q", m, missing)
		}
	}
}
