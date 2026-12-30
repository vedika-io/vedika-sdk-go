package vedika

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

// BirthDetails is one person's birth moment and place.
type BirthDetails struct {
	// Datetime is the local time of birth, "1990-06-15T14:30:00+05:30". When the time is not
	// known, send the date alone, "1990-06-15": the answer then leaves out what needs the time.
	Datetime  string  `json:"datetime"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	// Timezone is the UTC offset at birth, "+05:30", or a zone name, "Asia/Kolkata". An offset in
	// Datetime wins, and with neither the API works the zone out from the place.
	Timezone string `json:"timezone,omitempty"`
}

// Question is one question. Only Text is required; a setting left empty is not sent, and the
// API then uses its default. https://vedika.io/developers/ai-query/parameters.html has them all.
type Question struct {
	Text         string        `json:"question"`
	Birth        *BirthDetails `json:"birthDetails,omitempty"`        // needed for an answer read from a chart
	PartnerBirth *BirthDetails `json:"partnerBirthDetails,omitempty"` // the second person, for compatibility

	Language       string `json:"language,omitempty"`       // "en", "hi", "ta"...; read from the question when empty
	ConversationID string `json:"conversationId,omitempty"` // from the last Answer, to go on with that chat
	Speed          string `json:"speed,omitempty"`          // leave it empty and choose with Model; the levels it chose between are retired and Vedika Pro Ultra answers them
	System         string `json:"system,omitempty"`         // "vedic", "western", "kp" or "vastu"
	SystemPrompt   string `json:"systemPrompt,omitempty"`   // your own instructions for the answer

	Detail         string   `json:"detail,omitempty"` // "brief", "standard" or "detailed"
	Effort         string   `json:"effort,omitempty"` // "low", "medium", "high", "xhigh" or "max"; "medium" when empty
	MaxTokens      int      `json:"maxTokens,omitempty"`
	Seed           *int64   `json:"seed,omitempty"`
	Stop           []string `json:"stop,omitempty"`
	ResponseFormat string   `json:"responseFormat,omitempty"` // "text", "markdown", "json" or "json_schema"

	Images    []string `json:"images,omitempty"`    // https links, data URLs or base64 of photos
	WebSearch *bool    `json:"webSearch,omitempty"` // may the answer use the web

	PromptSystem    string `json:"promptSystem,omitempty"`    // another way to choose the chart system: "vedic", "western", "kp" or "vastu"
	ResponseSchema  any    `json:"responseSchema,omitempty"`  // the JSON Schema of the answer, with ResponseFormat "json_schema"
	ThinkingSummary bool   `json:"thinkingSummary,omitempty"` // a short note on how the model reasoned; streams only
	VastuContext    any    `json:"vastuContext,omitempty"`    // a Vastu report the question is about
	Container       any    `json:"container,omitempty"`       // skills, sent as you write them. See Answer.Files

	Attachments  []File       `json:"attachments,omitempty"`  // files to read with the question
	Show         []string     `json:"show,omitempty"`         // what your app can show beside the answer: "chart", "art", "card", "questions" (FollowUps)
	MemoryUserID string       `json:"memoryUserId,omitempty"` // your own id for the end user; see Client.Memory
	Tools        []Tool       `json:"tools,omitempty"`        // your own tools; see Answer.ToolCalls
	ToolChoice   *ToolChoice  `json:"toolChoice,omitempty"`   // which tool the model may or must call
	Model        string       `json:"model,omitempty"`        // "pro-ultra" or "pro-ultra-max", the stronger model; pro-ultra when empty
	Thinking     *Thinking    `json:"thinking,omitempty"`     // whether it thinks before it answers
	ToolTurnID   string       `json:"toolTurnId,omitempty"`   // from Answer.ToolCalls, to send back the results
	ToolResults  []ToolResult `json:"toolResults,omitempty"`  // one for each call

	// MaxIterations is the most requests Client.RunTools makes; 0 is no limit. With ToolChoice
	// "any" or "tool" set it, or the loop does not end and each round is paid. It is not sent.
	MaxIterations int `json:"-"`

	// Extra holds request fields that have no field here. A name that does is taken from there.
	Extra map[string]any `json:"-"`
}

// body is the JSON to send.
func (q Question) body() (any, error) {
	if strings.TrimSpace(q.Text) == "" {
		return nil, invalidInput("the question is empty")
	}
	if err := checkFiles(q.Attachments); err != nil {
		return nil, err
	}
	if len(q.Extra) == 0 {
		return q, nil
	}
	all, err := merged(q, q.Extra)
	if err != nil {
		return nil, invalidInput("the question cannot be written as JSON: " + err.Error())
	}
	return all, nil
}

// Answer is a finished answer.
type Answer struct {
	Text           string
	ConversationID string   // send it with the next question to go on with this chat
	RequestID      string   // quote it to support
	FollowUps      []string // questions the person may want to ask next
	FinishReason   string   // "complete", "length", "filtered" (declined; Text says so)...
	Truncated      bool     // the text may stop in the middle; such an answer is not charged
	DegradedReason string   // set on a reduced answer, such as "budget_truncated"
	CostUSD        *float64 // what the answer cost, when the API said
	SupportCard    string   // a text that points the reader to help; show it as it is, before the answer
	AskUser        *AskUser // set when the model asks the person something; send the pick as the next question

	ToolCalls       *ToolCalls   // set when the model called your tools instead of finishing
	Charts          []Chart      // the pictures the turn drew, when the question set Show
	Cards           []Card       // the results the turn chose to show, when the question set Show
	Files           []AnswerFile // the finished files the model wrote; see Client.DownloadFile
	WebSearch       *WebSearch   // what a web search found and cost
	LimitedReason   string       // set when the answer was written at a limit, such as "time" or "length"
	ThinkingSummary string       // the note a stream gives when the question asked for it

	// Raw is the API's JSON: the whole answer of Ask, or the data of a stream's "completed" event.
	// It holds the fields that have no field here, such as birthChart and sources.
	Raw json.RawMessage
}

// AskUser is the model asking the person: one to four questions with options to pick from.
type AskUser struct {
	CallID    string        `json:"call_id"`
	Questions []AskQuestion `json:"questions"`
}

// AskQuestion is one question of an AskUser.
type AskQuestion struct {
	ID          string      `json:"id"`
	Header      string      `json:"header"`
	Question    string      `json:"question"`
	MultiSelect bool        `json:"multi_select"`
	Options     []AskOption `json:"options"`
}

// AskOption is one option of an AskQuestion.
type AskOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Recommended bool   `json:"recommended"`
}

// safetyMetadata is the part of an answer's metadata that holds the support card.
type safetyMetadata struct {
	Safety struct {
		SupportCard string `json:"supportCard"`
	} `json:"safety"`
}

func answerFrom(raw json.RawMessage, requestID string) (*Answer, error) {
	var a struct {
		Response       string   `json:"response"`
		ConversationID string   `json:"conversationId"`
		FollowUps      []string `json:"followUps"`
		Metadata       struct {
			safetyMetadata
			FinishReason   string `json:"finishReason"`
			Truncated      bool   `json:"truncated"`
			DegradedReason string `json:"degradedReason"`
			Cost           struct {
				USD *float64 `json:"costUsd"`
			} `json:"cost"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, &Error{Kind: KindAPI, Status: http.StatusOK, RequestID: requestID, Message: "the API sent an answer that is not the expected JSON", err: err}
	}
	answer := &Answer{
		Text: a.Response, ConversationID: a.ConversationID, RequestID: requestID, FollowUps: a.FollowUps,
		FinishReason: a.Metadata.FinishReason, Truncated: a.Metadata.Truncated, DegradedReason: a.Metadata.DegradedReason,
		CostUSD: a.Metadata.Cost.USD, SupportCard: a.Metadata.Safety.SupportCard, Raw: raw,
	}
	var beside besideJSON
	_ = json.Unmarshal(raw, &beside) // the words are there even when a part beside them cannot be read
	beside.put(answer)
	return answer, nil
}

// Ask asks a question and waits for the whole answer. Use Stream to show it as it is written.
func (c *Client) Ask(ctx context.Context, q Question, options ...CallOption) (*Answer, error) {
	call, err := c.questionCall("/api/v1/astrology/query", q, options)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	reply, err := c.fetch(ctx, call, &raw)
	if err != nil {
		return nil, err
	}
	return answerFrom(raw, reply.requestID)
}

func (c *Client) questionCall(path string, q Question, options []CallOption) (*call, error) {
	body, err := q.body()
	if err != nil {
		return nil, err
	}
	return c.newCall(http.MethodPost, path, nil, body, options)
}
