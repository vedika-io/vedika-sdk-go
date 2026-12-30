// Package vedika is the Go client for the Vedika astrology API.
//
//	client, err := vedika.New(os.Getenv("VEDIKA_API_KEY"))
//	answer, err := client.Ask(ctx, vedika.Question{Text: "What does my Moon sign say?", Birth: &birth})
//
// Every failed call returns an *Error; read its Kind to decide what to do.
package vedika

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Version is the version of this module, sent in the User-Agent header.
const Version = "0.2.0"

const publicOrigin = "https://api.vedika.io"
const freeCountPath = "/api/v1/models/count-tokens"

// The Vastu scan operations name a repeat in the body and refuse a retry key.
var scanPath = regexp.MustCompile(`^/v2/(astrology/)?vastu/scans/(save|retrieve|list|delete|timelapse)$`)

// Client calls the API with one key. It is safe for use by several goroutines.
type Client struct {
	key          string
	origin       string
	timeout      time.Duration
	maxRetries   int
	maxRetryWait time.Duration
	http         *http.Client
}

// Option changes a setting of a new Client.
type Option func(*Client)

// WithTimeout sets how long one try may take (120 seconds when not set). For a stream it
// is the longest silence between two pieces, so a long answer is never cut off by it.
func WithTimeout(d time.Duration) Option { return func(c *Client) { c.timeout = d } }

// WithMaxRetries sets how many times a failed call is sent again (2 when not set).
func WithMaxRetries(n int) Option { return func(c *Client) { c.maxRetries = n } }

// WithMaxRetryWait sets the longest wait before a retry (60 seconds when not set). When the
// API asks for a longer wait, the call fails at once and the error's RetryAfter holds it.
func WithMaxRetryWait(d time.Duration) Option { return func(c *Client) { c.maxRetryWait = d } }

// WithTransport sets the transport, for a proxy or for tracing. Redirects are never followed.
func WithTransport(t http.RoundTripper) Option { return func(c *Client) { c.http.Transport = t } }

// WithBaseURL points the client at a server on this machine, for tests. The API key is sent
// only to https://api.vedika.io or to a loopback address, so any other address is refused.
func WithBaseURL(u string) Option { return func(c *Client) { c.origin = u } }

// New returns a client for an API key from https://vedika.io/dashboard.html.
func New(apiKey string, options ...Option) (*Client, error) {
	c := &Client{
		key:          strings.TrimSpace(apiKey),
		origin:       publicOrigin,
		timeout:      120 * time.Second,
		maxRetries:   2,
		maxRetryWait: 60 * time.Second,
		// A redirect would carry the question and the birth details to another address.
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	for _, option := range options {
		option(c)
	}
	if c.key == "" {
		return nil, invalidInput("an API key is required; get one at https://vedika.io/dashboard.html")
	}
	if strings.ContainsFunc(c.key, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return nil, invalidInput("the API key holds a space, a line break or another character that a key never has")
	}
	if c.timeout <= 0 || c.maxRetries < 0 || c.maxRetryWait < 0 {
		return nil, invalidInput("the time limit must be above zero, and the retry settings not below zero")
	}
	origin, err := checkedOrigin(c.origin)
	if err != nil {
		return nil, err
	}
	c.origin = origin
	return c, nil
}

// String keeps the API key out of a log line that prints the client or a copy of it.
func (c Client) String() string { return "vedika.Client(" + c.origin + ")" }

// GoString does the same for %#v.
func (c Client) GoString() string { return c.String() }

func checkedOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", invalidInput("the base address must be only a scheme and a host")
	}
	ip := net.ParseIP(u.Hostname())
	loopback := u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())
	if origin := u.Scheme + "://" + u.Host; origin == publicOrigin || (loopback && u.Scheme == "http") {
		return origin, nil
	}
	return "", invalidInput("the API key is sent only to " + publicOrigin + " or to http on this machine")
}

// CallOption changes one call.
type CallOption func(*call)

// WithIdempotencyKey sets the retry key of one call (16 to 64 letters, digits, hyphens or
// underscores). The API answers a repeat of the same request under the same key without
// charging again, so keep the key to repeat a call safely after your program restarts.
// Every call makes a key of its own when you set none (the Vastu scan operations send
// none), and sends it again on each retry.
func WithIdempotencyKey(key string) CallOption { return func(c *call) { c.retryKey = key } }

type call struct {
	method   string
	path     string
	query    url.Values
	body     []byte
	retryKey string
	stream   bool
}

func (c *Client) newCall(method, path string, query url.Values, body any, options []CallOption) (*call, error) {
	out := &call{method: method, path: path, query: query}
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, invalidInput("the request cannot be written as JSON: " + err.Error())
		}
		out.body = raw
	}
	for _, option := range options {
		option(out)
	}
	// A key the caller put in the body is the caller's key, so the header repeats it.
	if out.retryKey == "" {
		var own struct {
			Camel string `json:"idempotencyKey"`
			Snake string `json:"idempotency_key"`
		}
		_ = json.Unmarshal(out.body, &own)
		if out.retryKey = own.Camel; out.retryKey == "" {
			out.retryKey = own.Snake
		}
	}
	if pathOnly, _, _ := strings.Cut(path, "?"); out.retryKey == "" && !scanPath.MatchString(pathOnly) {
		out.retryKey = newUUID()
	}
	if strings.ContainsFunc(out.retryKey, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return nil, invalidInput("the idempotency key may hold only letters, digits, hyphens and underscores")
	}
	return out, nil
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// reply is an answer with a status below 300. A stream's body is still open.
type reply struct {
	status    int
	requestID string
	body      []byte
	stream    io.ReadCloser
}

// send retries a server error, a dropped connection and a short rate limit. Every call may be
// sent again: it carries a retry key, or is a scan operation that names itself in the body.
func (c *Client) send(ctx context.Context, call *call) (*reply, error) {
	for try := 0; ; try++ {
		reply, err := c.try(ctx, call)
		if err == nil {
			return reply, nil
		}
		wait := min(c.maxRetryWait, 500*time.Millisecond<<min(try, 20))
		switch err.Kind {
		case KindRateLimit:
			if err.RetryAfter > 0 {
				wait = err.RetryAfter
			}
		case KindServer, KindConnection, KindTimeout:
			if err.RetryAfter > 0 {
				wait = min(c.maxRetryWait, err.RetryAfter)
			}
		default:
			return nil, err
		}
		if try >= c.maxRetries || wait > c.maxRetryWait {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, lost(ctx, ctx.Err(), err.RequestID)
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, lost(ctx, ctx.Err(), err.RequestID)
		}
	}
}

// try sends the request once.
func (c *Client) try(ctx context.Context, call *call) (*reply, *Error) {
	limited, cancel := context.WithCancelCause(ctx)
	limit := time.AfterFunc(c.timeout, func() { cancel(errTooSlow) })
	done := func() { limit.Stop(); cancel(nil) }

	address := c.origin + call.path
	if len(call.query) > 0 {
		mark := "?"
		if strings.Contains(call.path, "?") {
			mark = "&"
		}
		address += mark + call.query.Encode()
	}
	request, err := http.NewRequestWithContext(limited, call.method, address, bytes.NewReader(call.body))
	if err != nil {
		done()
		return nil, invalidInput("the request cannot be made: " + err.Error())
	}
	request.Header.Set("Authorization", "Bearer "+c.key)
	request.Header.Set("User-Agent", "vedika-go/"+Version)
	request.Header.Set("Accept", "application/json")
	if call.stream {
		request.Header.Set("Accept", "text/event-stream, application/json")
	}
	if call.body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if call.retryKey != "" {
		request.Header.Set("Idempotency-Key", call.retryKey)
	}
	response, err := c.http.Do(request)
	if err != nil {
		failed := lost(limited, err, "") // before done, which cancels the context it reads
		done()
		return nil, failed
	}
	out := &reply{status: response.StatusCode, requestID: response.Header.Get("X-Request-Id")}
	if call.stream && response.StatusCode == http.StatusOK {
		out.stream = &timedBody{ReadCloser: response.Body, limit: limit, every: c.timeout, ctx: limited, done: done}
		return out, nil
	}
	defer done()
	defer response.Body.Close()
	out.body, err = io.ReadAll(response.Body)
	if err != nil {
		if !errors.Is(ctx.Err(), context.Canceled) && out.status >= 300 && out.status < 500 {
			return nil, c.refused(response, nil)
		}
		return nil, lost(limited, err, out.requestID)
	}
	if out.status < 200 || out.status > 299 {
		return nil, c.refused(response, out.body)
	}
	return out, nil
}

// timedBody is the body of a stream: the time limit starts again with every piece that arrives.
type timedBody struct {
	io.ReadCloser
	limit *time.Timer
	every time.Duration
	ctx   context.Context
	done  func()
}

func (b *timedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.limit.Reset(b.every)
	}
	if err != nil && err != io.EOF {
		err = lost(b.ctx, err, "")
	}
	return n, err
}

func (b *timedBody) Close() error {
	b.done()
	return b.ReadCloser.Close()
}

var errTooSlow = errors.New("no answer within the time limit")

// Do calls any operation that has no method of its own, with the same key, retries and errors.
// The path is a path on the API, such as "/v2/astrology/kundli". The JSON answer is decoded into
// out, which may be nil.
func (c *Client) Do(ctx context.Context, method, path string, query url.Values, body, out any, options ...CallOption) error {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") ||
		strings.ContainsFunc(path, func(r rune) bool { return r <= ' ' || r > '~' || r == '\\' || r == '#' }) {
		return invalidInput(`the path must be a path on the API, such as "/v2/astrology/kundli"`)
	}
	call, err := c.newCall(strings.ToUpper(method), path, query, body, options)
	if err != nil {
		return err
	}
	_, err = c.fetch(ctx, call, out)
	return err
}

// fetch sends the call and decodes its JSON answer into out.
func (c *Client) fetch(ctx context.Context, call *call, out any) (*reply, error) {
	reply, err := c.send(ctx, call)
	if err != nil {
		return nil, err
	}
	if out == nil || len(bytes.TrimSpace(reply.body)) == 0 {
		return reply, nil
	}
	if err := json.Unmarshal(reply.body, out); err != nil {
		return nil, &Error{Kind: KindAPI, Status: reply.status, RequestID: reply.requestID, Message: "the API sent an answer that is not the expected JSON", err: err}
	}
	return reply, nil
}
