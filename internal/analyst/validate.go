package analyst

import (
	"encoding/json"
	"regexp"
	"strings"
)

var amountRe = regexp.MustCompile(`₹[0-9][0-9,]*\.[0-9]{2}`)

// UnverifiedAmounts lists formatted money amounts in the answer that do not
// appear verbatim in any tool result. The model is told to quote display
// strings; anything else is an unsupported claim that callers should surface.
func UnverifiedAmounts(answer string, transcript []chatMessage) []string {
	var toolText strings.Builder
	for _, m := range transcript {
		if m.Role == "tool" {
			toolText.WriteString(m.Content)
			toolText.WriteByte('\n')
		}
	}
	haystack := toolText.String()
	seen := map[string]bool{}
	var out []string
	for _, amt := range amountRe.FindAllString(answer, -1) {
		if seen[amt] {
			continue
		}
		seen[amt] = true
		// Accept the same magnitude with either sign.
		if strings.Contains(haystack, amt) || strings.Contains(haystack, "-"+amt) {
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
