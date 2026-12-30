package vedika

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Kind says what sort of failure an Error is.
type Kind string

const (
	KindInvalidInput      Kind = "invalid_input"      // refused by this client; nothing was sent
	KindInvalidRequest    Kind = "invalid_request"    // refused by the API: fix the request (HTTP 400, 409, 422 and similar)
	KindAuthentication    Kind = "authentication"     // the API key is missing, wrong or expired (401)
	KindPaymentRequired   Kind = "payment_required"   // not enough credit, or the plan has ended (402)
	KindPermission        Kind = "permission"         // the key or the plan does not allow this call (403)
	KindNotFound          Kind = "not_found"          // no such operation or record (404)
	KindRateLimit         Kind = "rate_limit"         // too many calls at once; wait RetryAfter (429)
	KindUsageLimit        Kind = "usage_limit"        // the day's, plan's or month's allowance is used up (429)
	KindServer            Kind = "server"             // the API failed (500 and above)
	KindAPI               Kind = "api"                // an answer this client cannot use, such as a redirect
	KindConnection        Kind = "connection"         // no connection, or it dropped before the answer
	KindTimeout           Kind = "timeout"            // no answer within the time limit
	KindStreamInterrupted Kind = "stream_interrupted" // the stream ended early; PartialAnswer holds the text so far
	KindCanceled          Kind = "canceled"           // your context was canceled
)

// Error is the error of every failed call:
//
//	var e *vedika.Error
//	if errors.As(err, &e) && e.Kind == vedika.KindPaymentRequired { ... }
type Error struct {
	Kind          Kind
	Status        int           // the HTTP status, or 0 when the API did not answer
	Code          string        // the API's own code, such as "INSUFFICIENT_BALANCE"
	Message       string        // safe to log: the API key is taken out
	RequestID     string        // quote it to support
	RetryAfter    time.Duration // how long the API asked you to wait, or 0
	PartialAnswer string        // the text that had arrived when a stream failed
	SupportCard   string        // a text that points the reader to help; show it as it is
	err           error
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("vedika: " + e.Message)
	if e.Status != 0 {
		fmt.Fprintf(&b, " (HTTP %d", e.Status)
		if e.Code != "" {
			b.WriteString(", " + e.Code)
		}
		b.WriteString(")")
	}
	if e.RequestID != "" {
		b.WriteString(" [request " + e.RequestID + "]")
	}
	return b.String()
}

// Unwrap gives the error underneath, so errors.Is(err, context.Canceled) works.
func (e *Error) Unwrap() error { return e.err }

func invalidInput(message string) *Error { return &Error{Kind: KindInvalidInput, Message: message} }

// lost is the error of a call that got no full answer.
func lost(ctx context.Context, err error, requestID string) *Error {
	out := &Error{Kind: KindConnection, Message: "the connection to the API failed", RequestID: requestID, err: err}
	var timeout interface{ Timeout() bool }
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errTooSlow), errors.Is(cause, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		out.Kind, out.Message = KindTimeout, errTooSlow.Error()
	case cause != nil:
		out.Kind, out.Message, out.err = KindCanceled, "the call was canceled", cause
	}
	return out
}

// failure is the JSON of an error answer, and of a stream's error event.
type failure struct {
	Error             json.RawMessage `json:"error"`
	Message           any             `json:"message"`
	Code              any             `json:"code"`
	Type              any             `json:"type"`
	StatusCode        any             `json:"statusCode"`
	RetryAfter        any             `json:"retryAfter"`
	RetryAfterSeconds any             `json:"retryAfterSeconds"`
	HelplineCard      any             `json:"helplineCard"`
}

// refused is the error of an answer with a status outside 200 to 299.
func (c *Client) refused(response *http.Response, body []byte) *Error {
	out := c.failed(response.StatusCode, body)
	out.RequestID = response.Header.Get("X-Request-Id")
	if seconds, ok := seconds(response.Header.Get("Retry-After")); ok && out.RetryAfter == 0 {
		out.RetryAfter = seconds
	}
	return out
}

func (c *Client) failed(status int, body []byte) *Error {
	var f, inner failure
	_ = json.Unmarshal(body, &f) // a body that is not JSON leaves every field empty
	_ = json.Unmarshal(f.Error, &inner)
	var plain string
	_ = json.Unmarshal(f.Error, &plain)
	if status == 0 {
		if n, ok := f.StatusCode.(float64); ok {
			status = int(n)
		}
	}
	out := &Error{Status: status, Code: firstText(f.Code, inner.Code, inner.Type), Message: firstText(f.Message, plain, inner.Message), SupportCard: firstText(f.HelplineCard)}
	if out.Message == "" {
		out.Message = "the API refused the call without saying why"
	}
	out.Message = strings.ReplaceAll(out.Message, c.key, "[REDACTED]")
	for _, value := range []any{f.RetryAfter, inner.RetryAfter, f.RetryAfterSeconds} {
		if wait, ok := seconds(value); ok {
			out.RetryAfter = wait
			break
		}
	}
	out.Kind = kindOf(status, out.Code)
	return out
}

func kindOf(status int, code string) Kind {
	switch {
	case status == 401:
		return KindAuthentication
	case status == 402:
		return KindPaymentRequired
	case status == 403:
		return KindPermission
	case status == 404:
		return KindNotFound
	case status == 429:
		switch code {
		case "DAILY_LIMIT_EXCEEDED", "PLAN_LIMIT_EXCEEDED", "MONTHLY_SPEND_LIMIT_REACHED":
			return KindUsageLimit
		}
		return KindRateLimit
	case status >= 500:
		return KindServer
	case status >= 400:
		return KindInvalidRequest
	}
	return KindAPI
}

func firstText(values ...any) string {
	for _, value := range values {
		if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
}

// seconds reads a wait given as a JSON number, a number in text, or a header.
func seconds(value any) (time.Duration, bool) {
	var n float64
	switch v := value.(type) {
	case float64:
		n = v
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return 0, false
		}
		n = parsed
	default:
		return 0, false
	}
	if math.IsNaN(n) || n < 0 || n > 366*24*3600 {
		return 0, false
	}
	return time.Duration(n * float64(time.Second)), true
}
