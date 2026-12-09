package analyst

import "testing"

func TestUnverifiedAmounts(t *testing.T) {
	transcript := []chatMessage{{Role: "tool", Content: `{"net":"₹76.00","fees":"₹4.00"}`}}
	missing := UnverifiedAmounts("Net ₹76.00 with fees ₹4.00; slippage ₹9.99.", transcript)
	if len(missing) != 1 || missing[0] != "₹9.99" {
		t.Fatalf("missing = %v", missing)
	}
}
