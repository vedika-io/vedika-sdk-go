package vedika_test

// What every Vedika SDK must do is tested by shared cases that all the kits run.
// These tests cover only what is special to Go.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	vedika "github.com/vedika-io/vedika-sdk-go"
)

func client(t *testing.T, handler http.HandlerFunc) *vedika.Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c, err := vedika.New("vk_test_go", vedika.WithBaseURL(server.URL))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCanceledContextEndsTheCall(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	c := client(t, func(_ http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = io.Copy(io.Discard, r.Body) // the server sees the client leave only after the body is read
		cancel()
		<-r.Context().Done()
	})
	_, err := c.Ask(ctx, vedika.Question{Text: "What is a nakshatra?"})
	var e *vedika.Error
	if !errors.As(err, &e) || e.Kind != vedika.KindCanceled || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %#v, want a canceled call", err)
	}
	if calls != 1 {
		t.Fatalf("the question was sent %d times after it was canceled", calls)
	}
}

func TestCanceledContextEndsAStream(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		fmt.Fprint(w, "event: clause\ndata: {\"text\":\"Your Moon\"}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	stream, err := c.Stream(ctx, vedika.Question{Text: "What is a nakshatra?"})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Next() || stream.Event().Text != "Your Moon" {
		t.Fatalf("got %#v, %v", stream.Event(), stream.Err())
	}
	cancel()
	if stream.Next() {
		t.Fatal("the stream went on after it was canceled")
	}
	var e *vedika.Error
	if !errors.As(stream.Err(), &e) || e.Kind != vedika.KindCanceled || e.PartialAnswer != "Your Moon" {
		t.Fatalf("got %#v", stream.Err())
	}
}

func TestOneClientForManyGoroutines(t *testing.T) {
	c := client(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"response":"Taurus"}`) })
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			if answer, err := c.Ask(context.Background(), vedika.Question{Text: "My Moon sign?"}); err != nil || answer.Text != "Taurus" {
				t.Errorf("got %v, %v", answer, err)
			}
		})
	}
	group.Wait()
}

func TestBatchGivesBackTheAnswers(t *testing.T) {
	c := client(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"success":true,"data":{"batchId":"b1","status":"partial_failure","total":2,"succeeded":1,"failed":1,`+
			`"results":[{"index":0,"success":true,"data":{"response":"Yes."}},{"index":1,"success":false,"error":"Insufficient credits"}]}}`)
	})
	batch, err := c.Batch(context.Background(), []vedika.BatchQuestion{{Text: "First?"}, {Text: "Second?"}})
	if err != nil {
		t.Fatal(err)
	}
	if batch.ID != "b1" || batch.Status != "partial_failure" || batch.Succeeded != 1 || batch.Failed != 1 || len(batch.Results) != 2 {
		t.Fatalf("got %+v", batch)
	}
	if batch.Results[0].Data["response"] != "Yes." || batch.Results[1].Index != 1 || batch.Results[1].Error != "Insufficient credits" {
		t.Fatalf("got %+v", batch.Results)
	}
}

func TestFieldWinsOverExtra(t *testing.T) {
	var body string
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		fmt.Fprint(w, `{}`)
	})
	if _, err := c.Ask(context.Background(), vedika.Question{Text: "My Moon?", Extra: map[string]any{"question": "another", "x": 1}}); err != nil {
		t.Fatal(err)
	}
	if want := `{"question":"My Moon?","x":1}`; body != want {
		t.Fatalf("sent %s, want %s", body, want)
	}
}

func TestToolsFilesAndTheCallersKeyReachBothCalls(t *testing.T) {
	var body, key string
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body, key = string(raw), r.Header.Get("Idempotency-Key")
		calls := `{"toolTurnId":"turn_1","toolUses":[{"id":"call_1","name":"left_click","toolsetName":"computer","input":{}}]}`
		const file = `{"format":"file","id":"file_1","title":"dasha.csv","mimeType":"text/csv","sizeBytes":6}`
		if strings.HasSuffix(r.URL.Path, "/stream") {
			fmt.Fprint(w, "event: tool_use_delta\ndata: {\"id\":\"call_1\",\"name\":\"left_click\",\"partialJson\":\"{}\"}\n\n")
			fmt.Fprintf(w, "event: file\ndata: %s\n\n", file)
			fmt.Fprintf(w, "event: tool_use\ndata: %s\n\nevent: completed\ndata: {\"response\":\"ok\"}\n\n", calls)
			return
		}
		fmt.Fprint(w, strings.TrimSuffix(calls, "}")+`,"files":[`+file+`]}`)
	})
	question := vedika.Question{
		Text: "What does this reading say?",
		Tools: []vedika.Tool{{
			Type: "bash_20250124", Name: "bash", Extra: map[string]any{"cache_control": map[string]any{"type": "ephemeral"}},
		}, {Type: "computer_toolset_20260801"}},
		ToolChoice:  &vedika.ToolChoice{Type: "tool", Name: "bash", DisableParallelToolUse: true},
		Model:       "pro-ultra",
		Thinking:    &vedika.Thinking{Type: "disabled"},
		Attachments: []vedika.File{{Title: "reading.pdf", URL: "https://example.com/reading.pdf"}},
		Show:        []string{"card"},
	}
	want := `{"question":"What does this reading say?",` +
		`"attachments":[{"type":"document","title":"reading.pdf","source":{"type":"url","url":"https://example.com/reading.pdf"}}],` +
		`"show":["card"],` +
		`"tools":[{"cache_control":{"type":"ephemeral"},"name":"bash","type":"bash_20250124"},{"type":"computer_toolset_20260801"}],` +
		`"toolChoice":{"type":"tool","name":"bash","disable_parallel_tool_use":true},"model":"pro-ultra","thinking":{"type":"disabled"}}`
	const own = "my-own-key-0123456789"

	answer, err := c.Ask(context.Background(), question, vedika.WithIdempotencyKey(own))
	if err != nil {
		t.Fatal(err)
	}
	if answer.ToolCalls == nil || answer.ToolCalls.Calls[0].ToolsetName != "computer" {
		t.Fatalf("ask read %+v", answer.ToolCalls)
	}
	want1 := vedika.AnswerFile{Format: "file", ID: "file_1", Title: "dasha.csv", MimeType: "text/csv", SizeBytes: 6}
	if len(answer.Files) != 1 || answer.Files[0] != want1 {
		t.Fatalf("ask read files %+v", answer.Files)
	}
	if body != want || key != own {
		t.Fatalf("ask sent %s under key %q", body, key)
	}

	body, key = "", ""
	stream, err := c.Stream(context.Background(), question, vedika.WithIdempotencyKey(own))
	if err != nil {
		t.Fatal(err)
	}
	partial := ""
	for stream.Next() {
		if stream.Event().Name == "tool_use_delta" {
			partial = stream.Event().Data
		}
	}
	if !strings.Contains(partial, `"partialJson":"{}"`) {
		t.Fatalf("stream gave delta %q", partial)
	}
	streamed, err := stream.Answer()
	stream.Close()
	if err != nil {
		t.Fatal(err)
	}
	if streamed.ToolCalls == nil || streamed.ToolCalls.Calls[0].ToolsetName != "computer" {
		t.Fatalf("stream read %+v", streamed.ToolCalls)
	}
	if len(streamed.Files) != 1 || streamed.Files[0] != want1 {
		t.Fatalf("stream read files %+v", streamed.Files)
	}
	if body != want || key != own {
		t.Fatalf("stream sent %s under key %q", body, key)
	}
}

func TestPrintingAClientHidesTheKey(t *testing.T) {
	c := client(t, nil)
	if shown := fmt.Sprintf("%v %+v %#v %s %v %+v %#v %s", c, c, c, c, *c, *c, *c, *c); strings.Contains(shown, "vk_test_go") {
		t.Fatal(shown)
	}
}

func TestCallerDeadlinePreservesRefusedStatusAndRequestID(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("X-Request-Id", "req_402")
		w.Header().Set("Content-Length", "64")
		w.WriteHeader(http.StatusPaymentRequired)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	c, err := vedika.New("vk_test_go", vedika.WithBaseURL(server.URL), vedika.WithMaxRetries(2))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Ask(ctx, vedika.Question{Text: "What is a nakshatra?"})
	var e *vedika.Error
	if !errors.As(err, &e) || e.Kind != vedika.KindPaymentRequired || e.Status != http.StatusPaymentRequired || e.RequestID != "req_402" {
		t.Fatalf("got %#v, want HTTP 402 with req_402", err)
	}
	if calls != 1 {
		t.Fatalf("the question was sent %d times, want 1", calls)
	}
}

func TestCanceledContextDuringRefusedBodyStillCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("X-Request-Id", "req_402")
		w.Header().Set("Content-Length", "64")
		w.WriteHeader(http.StatusPaymentRequired)
		w.(http.Flusher).Flush()
		cancel()
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	c, err := vedika.New("vk_test_go", vedika.WithBaseURL(server.URL), vedika.WithMaxRetries(2))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Ask(ctx, vedika.Question{Text: "What is a nakshatra?"})
	var e *vedika.Error
	if !errors.As(err, &e) || e.Kind != vedika.KindCanceled || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %#v, want a canceled call", err)
	}
	if calls != 1 {
		t.Fatalf("the question was sent %d times after it was canceled", calls)
	}
}

func TestCountTokensRejectsCaseInsensitiveKeyOverwrite(t *testing.T) {
	calls := 0
	c := client(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("X-Request-Id", "req_case")
		fmt.Fprint(w, `{"inputTokens":-1,"INPUTTOKENS":28,"savedChatMessages":0}`)
	})
	_, err := c.CountTokens(context.Background(), vedika.Question{Text: "What is a nakshatra?"})
	var e *vedika.Error
	if !errors.As(err, &e) || e.Kind != vedika.KindAPI || e.Status != http.StatusOK || e.RequestID != "req_case" {
		t.Fatalf("got %#v, want KindAPI status 200 req_case", err)
	}
	if calls != 1 {
		t.Fatalf("got %d calls, want 1", calls)
	}
}

func TestCallerDeadlineDuringRetryBackoffIsTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("X-Request-Id", "req_503")
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, `{"error":"unavailable","code":"UNAVAILABLE"}`)
	}))
	t.Cleanup(server.Close)
	c, err := vedika.New("vk_test_go", vedika.WithBaseURL(server.URL), vedika.WithMaxRetries(2))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Ask(ctx, vedika.Question{Text: "What is a nakshatra?"})
	var e *vedika.Error
	if !errors.As(err, &e) || e.Kind != vedika.KindTimeout || e.RequestID != "req_503" || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %#v, want KindTimeout wrapping DeadlineExceeded with req_503", err)
	}
	if calls != 1 {
		t.Fatalf("the question was sent %d times, want 1", calls)
	}
}

func TestModelError529ExtractsErrorType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(529)
		fmt.Fprint(w, `{"type":"error","error":{"type":"overloaded_error","message":"Model busy"}}`)
	}))
	t.Cleanup(server.Close)
	c, err := vedika.New("vk_test_go", vedika.WithBaseURL(server.URL), vedika.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Ask(context.Background(), vedika.Question{Text: "What is a nakshatra?"})
	var e *vedika.Error
	if !errors.As(err, &e) || e.Kind != vedika.KindServer || e.Status != 529 || e.Code != "overloaded_error" || e.Message != "Model busy" {
		t.Fatalf("got %#v, want HTTP 529 overloaded_error", err)
	}
}

func Example() {
	client, err := vedika.New(os.Getenv("VEDIKA_API_KEY"))
	if err != nil {
		fmt.Println(err)
		return
	}
	answer, err := client.Ask(context.Background(), vedika.Question{
		Text: "What does my Moon sign say about my work?",
		Birth: &vedika.BirthDetails{
			Datetime: "1990-06-15T14:30:00+05:30", Latitude: 28.6139, Longitude: 77.2090, Timezone: "+05:30",
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(answer.Text)
}

func ExampleClient_Stream() {
	client, err := vedika.New(os.Getenv("VEDIKA_API_KEY"))
	if err != nil {
		fmt.Println(err)
		return
	}
	stream, err := client.Stream(context.Background(), vedika.Question{Text: "What is a nakshatra?", Language: "hi"})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer stream.Close()
	for stream.Next() {
		fmt.Print(stream.Event().Text)
	}
	if err := stream.Err(); err != nil {
		fmt.Println(err)
	}
}

func TestContainerIsSentAsWritten(t *testing.T) {
	skills := map[string]any{"skills": []any{map[string]any{"skill_id": "pdf", "version": "latest"}}, "id": "cont_1"}
	for _, question := range []string{"Make my chart a PDF", "meri kundli ka pdf bna do, btaiye", "मेरी कुंडली की PDF बना दीजिए", "என் ஜாதகத்தை PDF ஆக்குங்கள்"} {
		for _, container := range []any{skills, "cont_abc123"} {
			var sent []any
			c := client(t, func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				var body map[string]any
				_ = json.Unmarshal(raw, &body)
				sent = append(sent, body["container"])
				if r.URL.Path == "/api/v1/astrology/query/stream" {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, "event: completed\ndata: {\"response\":\"ok\"}\n\n")
					return
				}
				_, _ = io.WriteString(w, `{"response":"ok"}`)
			})
			q := vedika.Question{Text: question, Container: container}
			if _, err := c.Ask(context.Background(), q); err != nil {
				t.Fatal(err)
			}
			stream, err := c.Stream(context.Background(), q)
			if err != nil {
				t.Fatal(err)
			}
			for stream.Next() {
			}
			_ = stream.Close()
			if !reflect.DeepEqual(sent, []any{container, container}) {
				t.Fatalf("sent %v, want %v twice", sent, container)
			}
		}
	}
}

func TestDownloadFileReturnsTheBytes(t *testing.T) {
	file := []byte{'%', 'P', 0x00, 0xff, 0xfe, ' '}
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/v1/files/file_a%20b%3F/content" || r.Header.Get("Authorization") != "Bearer vk_test_go" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"No such file"}`)
			return
		}
		_, _ = w.Write(file)
	})
	got, err := c.DownloadFile(context.Background(), "file_a b?")
	if err != nil || !bytes.Equal(got, file) {
		t.Fatalf("got %v, %v", got, err)
	}
	_, err = c.DownloadFile(context.Background(), "missing")
	var refused *vedika.Error
	if !errors.As(err, &refused) || refused.Status != http.StatusNotFound || refused.Kind != vedika.KindNotFound {
		t.Fatalf("got %v", err)
	}
}
