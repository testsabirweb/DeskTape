package analyst

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// amountRe matches a rupee amount with optional grouping and decimals, such
// as ₹76, ₹306,000 or ₹9,835.00.
var amountRe = regexp.MustCompile(`₹\s?[0-9][0-9,]*(?:\.[0-9]+)?`)

// paise parses a matched amount into minor units; ok is false when it has
// more than two decimals.
func paise(s string) (int64, bool) {
	s = strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(strings.TrimPrefix(s, "₹")), ",", ""), ".")
	whole, frac, _ := strings.Cut(s, ".")
	if len(frac) > 2 {
		return 0, false
	}
	frac += strings.Repeat("0", 2-len(frac))
	v, err := strconv.ParseInt(whole+frac, 10, 64)
	return v, err == nil
}

// UnverifiedAmounts lists rupee amounts in the answer whose value does not
// match any display amount in a tool result. Values are compared in paise,
// so ₹76 and ₹76.00 are the same claim, while ₹306,000 is rejected when the
// evidence only says ₹3,060.00. Sign is ignored.
func UnverifiedAmounts(answer string, transcript []chatMessage) []string {
	evidence := map[int64]bool{}
	for _, m := range transcript {
		if m.Role != "tool" {
			continue
		}
		for _, amt := range amountRe.FindAllString(m.Content, -1) {
			if v, ok := paise(amt); ok {
				evidence[v] = true
			}
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, amt := range amountRe.FindAllString(answer, -1) {
		amt = strings.TrimRight(amt, ",")
		if seen[amt] {
			continue
		}
		seen[amt] = true
		if v, ok := paise(amt); ok && evidence[v] {
			continue
		}
		out = append(out, amt)
	}
	return out
}

// ScenarioCount estimates the number of scenarios one tool call will run.
func ScenarioCount(args string) int {
	return scenarioCost([]byte(args))
}

func scenarioCost(args []byte) int {
	var a struct {
		DelaysMs []int64    `json:"delays_ms"`
		Sizes    [][2]int64 `json:"sizes"`
	}
	_ = json.Unmarshal(args, &a)
	delays, sizes := len(a.DelaysMs), len(a.Sizes)
	if delays == 0 {
		delays = 4
	}
	if sizes == 0 {
		sizes = 3
	}
	return delays * sizes
}
