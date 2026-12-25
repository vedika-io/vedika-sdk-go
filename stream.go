package vedika

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// Event is one event of a stream.
type Event struct {
	// Name is the event's name: "started", "clause", "completed" and so on. The API may add
	// events at any time, so pass over a name you do not know.
	// https://vedika.io/developers/capabilities/streaming.html lists them.
	Name string
	// Text is the next piece of the answer, with the space or line break in front of it. It is set
	// on "clause" events, and on "completed" when the answer came whole, so printing the Text of
	// every event prints the answer once.
	Text string
	// SupportCard is a text that points the reader to help, on a "safety" event. Show it as it is,
	// before the answer, and keep it on screen.
	SupportCard string
	// Data is the event's data, JSON in every event the API documents.
	Data string
}

// Stream is an answer that is still being written. Read it to the end, or close it:
//
//	stream, err := client.Stream(ctx, question)
//	if err != nil { ... }
//	defer stream.Close()
//	for stream.Next() {
//		fmt.Print(stream.Event().Text)
//	}
//	answer, err := stream.Answer()
//
// A Stream is for one goroutine.
type Stream struct {
	// RequestID is known as soon as the stream is open; quote it to support.
	RequestID string

	client    *Client
	body      io.ReadCloser
	lines     lineReader
	event     Event
	text      strings.Builder
	card      string
	completed json.RawMessage
	cost      *float64
	ask       *AskUser
	beside    besideJSON
	thinking  string
	err       error
	ended     bool
}

// Stream asks a question and gives the answer as it is written. The request is retried like any
// other until the stream opens. A stream that breaks after that is never asked again by itself:
// the error has Kind KindStreamInterrupted and holds the text so far.
func (c *Client) Stream(ctx context.Context, q Question, options ...CallOption) (*Stream, error) {
	call, err := c.questionCall("/api/v1/astrology/query/stream", q, options)
	if err != nil {
		return nil, err
	}
	call.stream = true
	reply, err := c.send(ctx, call)
	if err != nil {
		return nil, err
	}
	if reply.stream == nil {
		return nil, &Error{Kind: KindAPI, Status: reply.status, RequestID: reply.requestID, Message: "the API did not open a stream"}
	}
	return &Stream{RequestID: reply.requestID, client: c, body: reply.stream, lines: lineReader{in: bufio.NewReader(reply.stream)}}, nil
}

// Next reads the next event. It returns false at the end of the stream and on a failure.
func (s *Stream) Next() bool {
	if s.ended {
		return false
	}
	event, err := s.read()
	if err != nil {
		s.end(err)
		return false
	}
	if event.Name == "error" || event.Name == "billing_error" {
		s.err = s.failure(event)
		s.Close()
		return false
	}
	s.note(&event)
	s.event = event
	return true
}

// Event is the event that the last call of Next read.
func (s *Stream) Event() Event { return s.event }

// Err is the failure that ended the stream, or nil.
func (s *Stream) Err() error { return s.err }

// Close ends the stream and frees its connection. It is safe to call twice.
func (s *Stream) Close() error {
	s.ended = true
	return s.body.Close()
}

// Answer reads the rest of the stream and gives the whole answer.
func (s *Stream) Answer() (*Answer, error) {
	for s.Next() {
	}
	if s.err != nil {
		return nil, s.err
	}
	if s.completed == nil {
		return nil, s.interrupted(nil) // closed by the caller before the end
	}
	answer, err := answerFrom(s.completed, s.RequestID)
	if err != nil {
		return nil, err
	}
	if answer.Text == "" {
		answer.Text = s.text.String()
	}
	s.beside.put(answer)
	if s.ask != nil {
		answer.AskUser = s.ask
	}
	answer.ThinkingSummary = s.thinking
	if s.cost != nil {
		answer.CostUSD = s.cost
	}
	if answer.SupportCard == "" {
		answer.SupportCard = s.card
	}
	return answer, nil
}

func (s *Stream) note(event *Event) {
	switch event.Name {
	case "clause":
		var clause struct {
			Text string  `json:"text"`
			Gap  *string `json:"gap"`
		}
		_ = json.Unmarshal([]byte(event.Data), &clause) // a clause without text adds none
		switch {
		case s.text.Len() == 0 || clause.Text == "":
			event.Text = clause.Text
		case clause.Gap != nil:
			event.Text = *clause.Gap + clause.Text
		default:
			event.Text = " " + clause.Text
		}
		s.text.WriteString(event.Text)
	case "safety":
		var safety struct {
			Metadata safetyMetadata `json:"metadata"`
		}
		if json.Unmarshal([]byte(event.Data), &safety) == nil {
			event.SupportCard = safety.Metadata.Safety.SupportCard
			s.card = event.SupportCard
		}
	case "completed":
		if json.Valid([]byte(event.Data)) {
			s.completed = json.RawMessage(event.Data)
		}
		if s.text.Len() == 0 {
			var whole struct {
				Response string `json:"response"`
			}
			_ = json.Unmarshal([]byte(event.Data), &whole)
			event.Text = whole.Response
		}
	case "billing_completed":
		var bill struct {
			Charged *float64 `json:"charged"`
		}
		if json.Unmarshal([]byte(event.Data), &bill) == nil {
			s.cost = bill.Charged
		}
	case "ask_user":
		var ask AskUser
		if json.Unmarshal([]byte(event.Data), &ask) == nil && len(ask.Questions) > 0 {
			s.ask = &ask
		}
	case "tool_use":
		_ = json.Unmarshal([]byte(event.Data), &s.beside)
	case "chart":
		var chart Chart
		if json.Unmarshal([]byte(event.Data), &chart) == nil {
			s.beside.Charts = append(s.beside.Charts, chart)
		}
	case "card":
		var card Card
		if json.Unmarshal([]byte(event.Data), &card) == nil {
			s.beside.Cards = append(s.beside.Cards, card)
		}
	case "file":
		var file AnswerFile
		if json.Unmarshal([]byte(event.Data), &file) == nil {
			s.beside.Files = append(s.beside.Files, file)
		}
	case "web_search":
		var web WebSearch
		if json.Unmarshal([]byte(event.Data), &web) == nil {
			s.beside.WebSearch = &web
		}
	case "answer_limited":
		_ = json.Unmarshal([]byte(event.Data), &s.beside.AnswerLimited)
	case "thinking_summary":
		var note struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(event.Data), &note) == nil {
			s.thinking = note.Text
		}
	}
}

// failure is the error that an "error" or a "billing_error" event reports.
func (s *Stream) failure(event Event) *Error {
	out := s.client.failed(0, []byte(event.Data))
	out.RequestID = s.RequestID
	if out.SupportCard == "" {
		out.SupportCard = s.card
	}
	if event.Name == "error" {
		out.PartialAnswer = s.text.String()
		return out
	}
	// The answer could not be charged, so the API takes it back: the text is not handed on.
	out.Status = http.StatusInternalServerError
	if out.Code == "INSUFFICIENT_BALANCE" {
		out.Status = http.StatusPaymentRequired
	}
	out.Kind = kindOf(out.Status, out.Code)
	return out
}

// end handles the end of the connection. After "completed" the answer is whole, so a
// connection that drops then is no failure.
func (s *Stream) end(err error) {
	if s.completed == nil {
		s.err = s.interrupted(err)
	}
	s.Close()
}

func (s *Stream) interrupted(err error) *Error {
	out := &Error{Kind: KindStreamInterrupted, RequestID: s.RequestID, PartialAnswer: s.text.String(), SupportCard: s.card, err: err, Message: "the stream ended before the answer was complete"}
	var why *Error
	if errors.As(err, &why) {
		out.Message += ": " + why.Message
		if why.Kind == KindCanceled {
			out.Kind = KindCanceled
		}
	}
	return out
}

// read gives the next whole event. An event that the connection cuts in half is dropped.
// https://html.spec.whatwg.org/multipage/server-sent-events.html#event-stream-interpretation
func (s *Stream) read() (Event, error) {
	var event Event
	var data []string
	for {
		line, err := s.lines.next()
		if err != nil {
			return Event{}, err
		}
		if line == "" {
			if data == nil {
				event.Name = ""
				continue
			}
			event.Data = strings.Join(data, "\n")
			if event.Name == "" {
				event.Name = "message"
			}
			return event, nil
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event.Name = value
		case "data":
			data = append(data, value)
		}
	}
}

// lineReader reads lines that end in LF, CR or CRLF, and skips a byte order mark at the start.
type lineReader struct {
	in      *bufio.Reader
	started bool
	afterCR bool
}

// next gives the next whole line. Text after the last line end is not a line.
func (r *lineReader) next() (string, error) {
	var line []byte
	for {
		b, err := r.in.ReadByte()
		if err != nil {
			return "", err
		}
		if r.afterCR {
			// The LF of a CRLF. It is looked for now and not right after the CR, because a
			// look ahead would hold back a whole event until the next one arrives.
			r.afterCR = false
			if b == '\n' {
				continue
			}
		}
		if b != '\n' && b != '\r' {
			line = append(line, b)
			continue
		}
		r.afterCR = b == '\r'
		if !r.started {
			r.started = true
			line = bytes.TrimPrefix(line, []byte("\ufeff"))
		}
		return strings.ToValidUTF8(string(line), "\ufffd"), nil
	}
}
