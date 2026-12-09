package analyst

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Chat talks to a local OpenAI-style model server. It is written for
// Ollama's /api/chat endpoint (Qwen models support tool calling there).
type Chat struct {
	URL          string
	Model        string
	MaxRounds    int
	MaxScenarios int
	Policy       Policy
	Client       *http.Client
	Verbose      io.Writer
}

const systemPrompt = `You are a trading desk analyst. Answer only from tool results.
Always call a tool before quoting a number. Every answer must state the dataset
version and label, and say explicitly when evidence is missing or incomplete.
Never invent totals, prices or times. When a result includes *_display fields,
quote those strings verbatim instead of converting minor units yourself. When the
question names a file, call tools on exactly that file. Fixture files live under
testdata/fixtures; the seeded incident is
testdata/fixtures/incident_three_traders/dataset.json, the book fixture is
testdata/fixtures/book_incident/book.json, and observed NSE data is under
testdata/fixtures/observed_nse/ (session.json, dataset.json, book.json).`

type chatMessage struct {
	Role      string     `json:"role"`
	Content   string     `json:"content"`
	ToolCalls []toolCall `json:"tool_calls,omitempty"`
}

type toolCall struct {
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

type ollamaTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Tools    []ollamaTool  `json:"tools,omitempty"`
	Stream   bool          `json:"stream"`
}

type chatResponse struct {
	Message chatMessage `json:"message"`
	Error   string      `json:"error,omitempty"`
}

// Ask sends the question and lets the model call tools until it answers.
// The returned text is the model's final message; every tool call and
// result is kept in the transcript for auditing.
func (c *Chat) Ask(question string) (answer string, transcript []chatMessage, err error) {
	if c.URL == "" {
		c.URL = "http://127.0.0.1:11434"
	}
	if c.Model == "" {
		c.Model = "qwen2.5:7b-instruct"
	}
	if c.MaxRounds == 0 {
		c.MaxRounds = 8
	}
	if c.Client == nil {
		c.Client = &http.Client{Timeout: 5 * time.Minute}
	}
	tools := make([]ollamaTool, 0)
	for _, t := range Tools() {
		var ot ollamaTool
		ot.Type = "function"
		ot.Function.Name = t.Name
		ot.Function.Description = t.Description
		ot.Function.Parameters = t.Parameters
		tools = append(tools, ot)
	}
	msgs := []chatMessage{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: question},
	}
	budget := c.MaxScenarios
	if budget <= 0 {
		budget = 1000
	}
	used := 0
	cache := map[string]string{}

	for round := 0; round < c.MaxRounds; round++ {
		reqBody, err := json.Marshal(chatRequest{Model: c.Model, Messages: msgs, Tools: tools})
		if err != nil {
			return "", msgs, err
		}
		req, err := http.NewRequest(http.MethodPost, strings.TrimRight(c.URL, "/")+"/api/chat", bytes.NewReader(reqBody))
		if err != nil {
			return "", msgs, err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.Client.Do(req)
		if err != nil {
			return "", msgs, err
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return "", msgs, err
		}
		var out chatResponse
		if err := json.Unmarshal(body, &out); err != nil {
			return "", msgs, fmt.Errorf("model response: %w: %s", err, truncate(string(body), 300))
		}
		if out.Error != "" {
			return "", msgs, fmt.Errorf("model error: %s", out.Error)
		}
		if resp.StatusCode != http.StatusOK {
			return "", msgs, fmt.Errorf("model HTTP %d: %s", resp.StatusCode, truncate(string(body), 300))
		}

		msgs = append(msgs, out.Message)
		if len(out.Message.ToolCalls) == 0 {
			return out.Message.Content, msgs, nil
		}
		for _, call := range out.Message.ToolCalls {
			args := call.Function.Arguments
			if len(args) == 0 || string(args) == "null" {
				args = json.RawMessage(`{}`)
			}
			cacheKey := call.Function.Name + "|" + string(args) + "|" + c.Policy.Firm + "|" + c.Policy.Desk
			payload, cached := cache[cacheKey]
			if !cached {
				if err := checkBudget(call.Function.Name, args, &used, budget); err != nil {
					payload = mustJSON(map[string]any{"tool_error": err.Error()})
				} else {
					res, err := RunWithPolicy(call.Function.Name, args, c.Policy)
					if err != nil {
						res = map[string]any{"tool_error": err.Error()}
					}
					payload = mustJSON(res)
				}
				cache[cacheKey] = payload
			}
			if c.Verbose != nil {
				fmt.Fprintf(c.Verbose, "tool %s %s -> %s\n", call.Function.Name, truncate(string(args), 200), truncate(payload, 300))
			}
			msgs = append(msgs, chatMessage{Role: "tool", Content: payload})
		}
	}
	return "", msgs, fmt.Errorf("model exceeded %d tool rounds without answering", c.MaxRounds)
}

// checkBudget charges a scenario tool call against the per-request budget
// before it runs. A cached call does not consume budget.
func checkBudget(name string, args json.RawMessage, used *int, budget int) error {
	if name != "run_execution_scenario" {
		return nil
	}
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
	cost := delays * sizes
	if *used+cost > budget {
		return fmt.Errorf("scenario budget exceeded: %d of %d already used, this call needs %d", *used, budget, cost)
	}
	*used += cost
	return nil
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
