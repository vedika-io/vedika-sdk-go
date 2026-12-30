package vedika

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"unicode/utf8"
)

const pdf = "application/pdf"

// File is a file to read with a question, such as an old reading. MediaType is "application/pdf",
// "text/plain", "text/csv", "text/markdown" or "application/json"; Data is what the file holds.
// A PDF on the web needs only its URL.
type File struct {
	Title     string // its name, such as "reading-2024.pdf"
	MediaType string
	Data      []byte
	URL       string // the https link of a PDF, in place of MediaType and Data
}

// MarshalJSON writes the file as the API takes it: a PDF as base64, a text file as its text.
func (f File) MarshalJSON() ([]byte, error) {
	type source struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type,omitempty"`
		Data      string `json:"data,omitempty"`
		URL       string `json:"url,omitempty"`
	}
	block := struct {
		Type   string `json:"type"`
		Title  string `json:"title,omitempty"`
		Source source `json:"source"`
	}{"document", f.Title, source{Type: "text", MediaType: f.MediaType, Data: string(f.Data)}}
	if f.URL != "" {
		block.Source = source{Type: "url", URL: f.URL}
	} else if f.MediaType == pdf {
		block.Source.Type, block.Source.Data = "base64", base64.StdEncoding.EncodeToString(f.Data)
	}
	return json.Marshal(block)
}

func checkFiles(files []File) error {
	for _, f := range files {
		switch {
		case f.URL != "": // the API reads the link
		case f.MediaType == "":
			return invalidInput("a file needs its MediaType, such as \"application/pdf\"")
		case len(f.Data) == 0:
			return invalidInput("the file is empty")
		case f.MediaType != pdf && !utf8.Valid(f.Data):
			return invalidInput("a text file must be UTF-8")
		}
	}
	return nil
}

// Tool is one of your own tools. The model calls it when the answer needs it: see Answer.ToolCalls.
type Tool struct {
	// Type is set only for a tool type the model API has of its own, one that starts "bash_",
	// "text_editor_", "computer_", "browser_", "memory_" or "wait_". Such a tool needs no Description
	// and no InputSchema, and a toolset such as "computer_toolset_20260801" takes no Name either.
	Type        string `json:"type,omitempty"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	InputSchema any    `json:"inputSchema,omitempty"` // any JSON Schema the model API takes

	// Run runs one call of this tool for Client.RunTools; it is not sent. call.Input is what the
	// model wrote: check it. Return text, content blocks or a struct or map; a list is read as
	// content blocks. An error tells the model that the tool failed.
	Run func(ctx context.Context, call ToolCall) (any, error) `json:"-"`

	// Extra holds the tool's other keys, such as "strict", "cache_control" or "display_width_px".
	// A name that has a field is taken from there.
	Extra map[string]any `json:"-"`
}

// MarshalJSON writes the tool with the keys of Extra beside its fields.
func (t Tool) MarshalJSON() ([]byte, error) {
	type fields Tool // the same fields, without this method
	if len(t.Extra) == 0 {
		return json.Marshal(fields(t))
	}
	all, err := merged(fields(t), t.Extra)
	if err != nil {
		return nil, err
	}
	return json.Marshal(all)
}

// Thinking says whether Pro Ultra thinks before it answers: Type "disabled" answers at once, and
// "adaptive" is the same as leaving Question.Thinking out. It can be off at Effort "high" or lower;
// Pro Ultra Max always thinks.
type Thinking struct {
	Type string `json:"type"`
}

// ToolChoice says whether the model may, must or must not call a tool.
type ToolChoice struct {
	Type                   string `json:"type"`           // "auto", "any", "tool" or "none"
	Name                   string `json:"name,omitempty"` // the tool to call, with Type "tool"
	DisableParallelToolUse bool   `json:"disable_parallel_tool_use,omitempty"`
}

// merged is the JSON fields of v laid over what extra holds.
func merged(v any, extra map[string]any) (map[string]any, error) {
	known, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(known, &fields); err != nil {
		return nil, err
	}
	all := make(map[string]any, len(extra)+len(fields))
	for name, value := range extra {
		all[name] = value
	}
	for name, value := range fields {
		all[name] = value
	}
	return all, nil
}

// ToolCalls is a turn that waits for your tools; Client.RunTools runs them for you. By hand, run
// each call, then send the same question again
// with TurnID as its ToolTurnID and one ToolResult for each call. A turn waits 24 hours, 7 days
// with an Enterprise key.
type ToolCalls struct {
	TurnID string
	Calls  []ToolCall
}

// ToolCall is one call of a tool. Input is what the model wrote: check it before you use it.
type ToolCall struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
	// ToolsetName is the toolset the call belongs to, such as "computer"; empty for every other tool.
	ToolsetName string `json:"toolsetName,omitempty"`
}

// ToolResult is what a tool gave.
type ToolResult struct {
	ToolUseID string `json:"toolUseId"` // the ID of the ToolCall
	Content   any    `json:"content"`   // text or any JSON value
	IsError   bool   `json:"isError,omitempty"`
}

// Chart is a picture the turn drew: a birth, transit or dasha chart, or a planet or a sign.
type Chart struct {
	Type     string `json:"type"` // "natal", "transit", "dasha" or "art"
	Title    string `json:"title"`
	Alt      string `json:"alt"` // the picture in words
	MimeType string `json:"mimeType"`
	DataURL  string `json:"dataUrl"`
}

// Card is the result of one calculation, to draw beside the answer.
type Card struct {
	Tool string          `json:"tool"`
	Data json.RawMessage `json:"data"`
}

// AnswerFile is a finished file the model wrote with code: a CSV, or a Word, Excel, PowerPoint or
// PDF file when Question.Container names that skill. Get its bytes with Client.DownloadFile and
// its ID. It is stored until you delete it.
type AnswerFile struct {
	Format    string `json:"format"` // always "file"
	ID        string `json:"id"`     // for Client.DownloadFile
	Title     string `json:"title"`  // the file's name
	MimeType  string `json:"mimeType,omitempty"`
	SizeBytes int64  `json:"sizeBytes,omitempty"`
}

// WebSearch is what a web search found and cost. Show the sources with the answer.
type WebSearch struct {
	Searches  int         `json:"searches"`
	PagesRead int         `json:"pagesRead"`
	PriceUSD  float64     `json:"priceUsd"`
	Sources   []WebSource `json:"sources"`
	Results   []WebSource `json:"results"` // every page the searches returned
}

// WebSource is a page the answer used or a search returned.
type WebSource struct {
	URL     string `json:"url"`
	Title   string `json:"title"`
	PageAge string `json:"pageAge,omitempty"` // when it was last updated, when the search knows
}

// besideJSON is what the API sends beside the words of an answer. A stream sends it in events.
type besideJSON struct {
	ToolTurnID    string       `json:"toolTurnId"`
	ToolUses      []ToolCall   `json:"toolUses"`
	Charts        []Chart      `json:"charts"`
	Cards         []Card       `json:"cards"`
	Files         []AnswerFile `json:"files"`
	WebSearch     *WebSearch   `json:"webSearch"`
	AskUser       *AskUser     `json:"askUser"`
	AnswerLimited struct {
		Reason string `json:"reason"`
	} `json:"answerLimited"`
}

// put sets on answer what is there, and leaves the rest as it was.
func (b besideJSON) put(answer *Answer) {
	if len(b.ToolUses) > 0 {
		answer.ToolCalls = &ToolCalls{TurnID: b.ToolTurnID, Calls: b.ToolUses}
	}
	if len(b.Charts) > 0 {
		answer.Charts = b.Charts
	}
	if len(b.Cards) > 0 {
		answer.Cards = b.Cards
	}
	if len(b.Files) > 0 {
		answer.Files = b.Files
	}
	if b.WebSearch != nil {
		answer.WebSearch = b.WebSearch
	}
	if b.AskUser != nil && len(b.AskUser.Questions) > 0 {
		answer.AskUser = b.AskUser
	}
	if b.AnswerLimited.Reason != "" {
		answer.LimitedReason = b.AnswerLimited.Reason
	}
}
