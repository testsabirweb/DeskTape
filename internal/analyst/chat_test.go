package analyst

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChatCallsToolBeforeAnswering(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		var req chatRequest
		json.Unmarshal(body, &req)
		if len(bodies) == 1 {
			json.NewEncoder(w).Encode(map[string]any{
				"message": map[string]any{
					"role":    "assistant",
					"content": "",
					"tool_calls": []map[string]any{{
						"function": map[string]any{
							"name":      "get_desk_close",
							"arguments": map[string]any{"file": "../../testdata/fixtures/two_contract/dataset.json"},
						},
					}},
				},
			})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]any{"role": "assistant", "content": "Net is ₹76.00."},
		})
	}))
	defer srv.Close()

	c := &Chat{URL: srv.URL, Model: "test", MaxRounds: 4}
	answer, transcript, err := c.Ask("What is the desk net?")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(answer, "76") {
		t.Fatalf("answer = %q", answer)
	}
	if len(bodies) != 2 {
		t.Fatalf("rounds = %d", len(bodies))
	}
	// The second request must carry the tool result back to the model.
	if !strings.Contains(bodies[1], `"role":"tool"`) || !strings.Contains(bodies[1], "7600") {
		t.Fatalf("tool result not fed back: %s", bodies[1])
	}
	if len(transcript) < 4 {
		t.Fatalf("transcript = %d messages", len(transcript))
	}
}

func TestChatToolErrorIsReported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &req)
		if len(req.Messages) < 3 {
			json.NewEncoder(w).Encode(map[string]any{
				"message": map[string]any{
					"role": "assistant",
					"tool_calls": []map[string]any{{
						"function": map[string]any{"name": "get_desk_close", "arguments": map[string]any{"file": "missing.json"}},
					}},
				},
			})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]any{"role": "assistant", "content": "Evidence is missing."},
		})
	}))
	defer srv.Close()

	c := &Chat{URL: srv.URL, Model: "test", MaxRounds: 4}
	answer, _, err := c.Ask("q")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(answer, "missing") {
		t.Fatalf("answer = %q", answer)
	}
}
