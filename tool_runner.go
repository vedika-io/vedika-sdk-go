package vedika

import (
	"context"
	"fmt"
	"strings"
)

// RunTools asks a question and runs your own tools for it: each call of the model goes to the Run
// of its Tool, and the results go back with the same question, until an answer asks for no tool.
// Each request is paid for by itself: one that stops on your tools costs its tokens and no platform
// fee, and the one that brings the answer carries the fee.
//
// Question.MaxIterations limits the requests; by default there is no limit. ToolChoice goes with
// every round, so with "any" or "tool" you must set a limit: without one the loop does not end, and
// each round is paid. When the last request still asks for tools, its answer
// comes back with ToolCalls and those calls are not run. A Run that returns an error, and a call
// with no Run, go back to the model as a failed result. WithIdempotencyKey names the first request;
// each later one has the key that every call makes for itself. A key that you put in Question.Extra
// goes with every request.
func (c *Client) RunTools(ctx context.Context, q Question, options ...CallOption) (*Answer, error) {
	answer, err := c.Ask(ctx, q, options...)
	for made := 1; err == nil && answer.ToolCalls != nil && made != q.MaxIterations; made++ {
		q.ToolTurnID, q.ToolResults = answer.ToolCalls.TurnID, runToolCalls(ctx, q.Tools, answer.ToolCalls.Calls)
		answer, err = c.Ask(ctx, q) // the caller's options name the first request only
	}
	return answer, err
}

// runToolCalls runs the calls one after another, in the model's order, and gives one result for each.
// As the model API asks, once an action of a toolset fails, its later actions in the turn are not run.
func runToolCalls(ctx context.Context, tools []Tool, calls []ToolCall) []ToolResult {
	results := make([]ToolResult, len(calls))
	failed := map[string]bool{} // the toolsets with a failed action
	for i, call := range calls {
		if failed[call.ToolsetName] {
			text := "Not executed: an earlier action in this turn failed."
			if call.ToolsetName == "computer" {
				text = "Not executed: an earlier computer action in this turn failed."
			}
			results[i] = ToolResult{ToolUseID: call.ID, Content: text, IsError: true}
			continue
		}
		content, err := runToolCall(ctx, tools, call)
		if err != nil {
			content = "Error: " + err.Error()
			failed[call.ToolsetName] = call.ToolsetName != ""
		}
		results[i] = ToolResult{ToolUseID: call.ID, Content: content, IsError: err != nil}
	}
	return results
}

func runToolCall(ctx context.Context, tools []Tool, call ToolCall) (any, error) {
	for _, tool := range tools {
		known := tool.Name == call.Name
		if call.ToolsetName != "" { // a toolset's call names its action: the tool is the toolset
			known = strings.HasPrefix(tool.Type, call.ToolsetName+"_toolset_")
		}
		if known && tool.Run != nil {
			return tool.Run(ctx, call)
		}
	}
	return nil, fmt.Errorf("Tool '%s' not found", call.Name)
}
