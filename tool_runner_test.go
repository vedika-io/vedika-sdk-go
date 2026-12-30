package vedika_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	vedika "github.com/vedika-io/vedika-sdk-go"
)

func stopped(turn, calls string) string {
	return `{"response":"","stopReason":"tool_use","toolTurnId":"` + turn + `","toolUses":[` + calls + `]}`
}

const again = `{"id":"call_1","name":"again","input":{}}`

// sent is one request as the server got it.
type sent struct {
	body map[string]any
	key  string
}

func replying(t *testing.T, requests *[]sent, reply func(n int) string) *vedika.Client {
	t.Helper()
	return client(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		*requests = append(*requests, sent{body, r.Header.Get("Idempotency-Key")})
		fmt.Fprint(w, reply(len(*requests)))
	})
}

func TestRunToolsSendsTheResultsWithTheSameQuestion(t *testing.T) {
	for _, row := range []struct{ question, key string }{
		{"Where is my order?", ""},
		{"mera order kha h, btaiye", "caller-key-0000001"},
		{"मेरा ऑर्डर कहाँ है?", ""},
		{"என் ஆர்டர் எங்கே?", "caller-key-0000002"},
	} {
		var requests []sent
		c := replying(t, &requests, func(n int) string {
			if n == 1 {
				return stopped("turn_first", `{"id":"call_1","name":"order_status","input":{"order":"A-7"}},`+
					`{"id":"call_2","name":"refund","input":{}},`+
					`{"id":"call_3","name":"no_such_tool","input":{}},`+
					`{"id":"call_4","name":"left_click","toolsetName":"computer","input":{}}`)
			}
			return `{"response":"Sent."}`
		})
		var inputs, actions []string
		question := vedika.Question{
			Text:  row.question,
			Birth: &vedika.BirthDetails{Datetime: "2000-01-01T00:00:00Z"},
			Model: "pro-ultra",
			Tools: []vedika.Tool{
				{Name: "order_status", Run: func(_ context.Context, call vedika.ToolCall) (any, error) {
					inputs = append(inputs, string(call.Input))
					return map[string]any{"state": "भेजा"}, nil
				}},
				{Name: "refund", Run: func(context.Context, vedika.ToolCall) (any, error) {
					return nil, errors.New("refunds are closed")
				}},
				{Type: "computer_toolset_20260801", Run: func(_ context.Context, call vedika.ToolCall) (any, error) {
					actions = append(actions, call.Name)
					return "clicked", nil
				}},
			},
		}
		var options []vedika.CallOption
		if row.key != "" {
			options = append(options, vedika.WithIdempotencyKey(row.key))
		}

		answer, err := c.RunTools(context.Background(), question, options...)
		if err != nil {
			t.Fatal(err)
		}
		if answer.Text != "Sent." || len(requests) != 2 {
			t.Fatalf("%s: %q after %d requests", row.question, answer.Text, len(requests))
		}
		if !reflect.DeepEqual(inputs, []string{`{"order":"A-7"}`}) || !reflect.DeepEqual(actions, []string{"left_click"}) {
			t.Fatalf("%s: ran %v and %v", row.question, inputs, actions)
		}
		first, second := requests[0], requests[1]
		if first.body["question"] != row.question || first.body["model"] != "pro-ultra" || first.body["birthDetails"] == nil {
			t.Fatalf("%s: first request %v", row.question, first.body)
		}
		if first.key == "" || second.key == "" || first.key == second.key || (row.key != "" && first.key != row.key) {
			t.Fatalf("%s: retry keys %q and %q", row.question, first.key, second.key)
		}
		var results any
		if err := json.Unmarshal([]byte(`[
			{"toolUseId":"call_1","content":{"state":"भेजा"}},
			{"toolUseId":"call_2","content":"Error: refunds are closed","isError":true},
			{"toolUseId":"call_3","content":"Error: Tool 'no_such_tool' not found","isError":true},
			{"toolUseId":"call_4","content":"clicked"}]`), &results); err != nil {
			t.Fatal(err)
		}
		if second.body["toolTurnId"] != "turn_first" || !reflect.DeepEqual(second.body["toolResults"], results) {
			t.Fatalf("%s: second request %v", row.question, second.body)
		}
		delete(second.body, "toolTurnId")
		delete(second.body, "toolResults")
		if !reflect.DeepEqual(first.body, second.body) {
			t.Fatalf("%s: the question changed, %v then %v", row.question, first.body, second.body)
		}
	}
}

func TestRunToolsStopsAtMaxIterationsAndOtherwiseGoesOn(t *testing.T) {
	ran := 0
	question := vedika.Question{Text: "q", Tools: []vedika.Tool{{Name: "again", Run: func(context.Context, vedika.ToolCall) (any, error) {
		ran++
		return "once more", nil
	}}}}

	var limited []sent
	c := replying(t, &limited, func(n int) string { return stopped(fmt.Sprintf("turn_%d", n), again) })
	question.MaxIterations = 2
	answer, err := c.RunTools(context.Background(), question)
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) != 2 || ran != 1 || answer.ToolCalls == nil || answer.ToolCalls.TurnID != "turn_2" {
		t.Fatalf("%d requests, %d runs, calls %+v", len(limited), ran, answer.ToolCalls)
	}

	ran = 0
	var free []sent
	c = replying(t, &free, func(n int) string {
		if n <= 12 {
			return stopped(fmt.Sprintf("turn_%d", n), again)
		}
		return `{"response":"done"}`
	})
	question.MaxIterations = 0
	answer, err = c.RunTools(context.Background(), question)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, request := range free {
		keys[request.key] = true
	}
	if answer.Text != "done" || ran != 12 || len(keys) != 13 {
		t.Fatalf("%q after %d runs under %d keys", answer.Text, ran, len(keys))
	}
}

func TestRunToolsStopsAToolsetAtItsFirstFailedAction(t *testing.T) {
	var requests []sent
	c := replying(t, &requests, func(n int) string {
		if n == 1 {
			return stopped("turn_first", `{"id":"call_1","name":"left_click","toolsetName":"computer","input":{}},`+
				`{"id":"call_2","name":"type","toolsetName":"computer","input":{}},`+
				`{"id":"call_3","name":"navigate","toolsetName":"browser","input":{}},`+
				`{"id":"call_4","name":"note","input":{}}`)
		}
		return `{"response":"done"}`
	})
	var ran []string
	run := func(_ context.Context, call vedika.ToolCall) (any, error) {
		ran = append(ran, call.Name)
		if call.Name == "left_click" {
			return nil, errors.New("no such button")
		}
		return "ok", nil
	}
	_, err := c.RunTools(context.Background(), vedika.Question{Text: "q", Tools: []vedika.Tool{
		{Type: "computer_toolset_20260801", Run: run},
		{Type: "browser_toolset_20260801", Run: run},
		{Name: "note", Run: run},
	}})
	if err != nil {
		t.Fatal(err)
	}
	var results any
	if err := json.Unmarshal([]byte(`[
		{"toolUseId":"call_1","content":"Error: no such button","isError":true},
		{"toolUseId":"call_2","content":"Not executed: an earlier computer action in this turn failed.","isError":true},
		{"toolUseId":"call_3","content":"ok"},
		{"toolUseId":"call_4","content":"ok"}]`), &results); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ran, []string{"left_click", "navigate", "note"}) || !reflect.DeepEqual(requests[1].body["toolResults"], results) {
		t.Fatalf("ran %v and sent %v", ran, requests[1].body["toolResults"])
	}
}
