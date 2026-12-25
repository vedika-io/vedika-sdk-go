# Vedika for Go

The Go client for the [Vedika astrology API](https://vedika.io/developers/): questions answered from a birth
chart, answers streamed as they are written, batches, saved conversations, and any other operation of the API.
It uses only the standard library.

Needs Go 1.26 or later.

```bash
go get github.com/vedika-io/vedika-sdk-go
```

## Ask a question

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	vedika "github.com/vedika-io/vedika-sdk-go"
)

func main() {
	client, err := vedika.New(os.Getenv("VEDIKA_API_KEY"))
	if err != nil {
		log.Fatal(err)
	}
	answer, err := client.Ask(context.Background(), vedika.Question{
		Text: "What does my Moon sign say about my work?",
		Birth: &vedika.BirthDetails{
			Datetime:  "1990-06-15T14:30:00+05:30",
			Latitude:  28.6139,
			Longitude: 77.2090,
			Timezone:  "+05:30",
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(answer.Text)
}
```

Get a key at [vedika.io/dashboard.html](https://vedika.io/dashboard.html). Keep it on your server: anyone who
has it can spend your balance.

To go on with the same chat, send the conversation id and the same birth details with the next question:

```go
next, err := client.Ask(ctx, vedika.Question{
	Text:           "And when is a good month for a new job?",
	Birth:          birth,
	ConversationID: answer.ConversationID,
})
```

`Question` has a field for each common setting: `Speed` (`"pro-ultra"`, `"fast"`...), `Language`, `Detail`,
`Images` and more. A setting that has no field goes in `Extra`, by its
[name in the API](https://vedika.io/developers/ai-query/parameters.html).

When `answer.Truncated` is true the text may stop in the middle. Such an answer is not charged: ask again with
a higher `MaxTokens`, or with `Detail: "brief"`.

## Stream an answer

```go
stream, err := client.Stream(ctx, vedika.Question{Text: "What is a nakshatra?", Language: "hi"})
if err != nil {
	log.Fatal(err)
}
defer stream.Close()
for stream.Next() {
	fmt.Print(stream.Event().Text) // empty for an event that carries no part of the answer
}
answer, err := stream.Answer() // the whole answer, or why the stream failed
```

`stream.Event().Name` and `.Data` give you every [event](https://vedika.io/developers/capabilities/streaming.html),
such as the steps the model takes and the charts it draws.

## Files, charts and your own tools

These need `Speed: "pro-ultra"`.

```go
reading, _ := os.ReadFile("reading-2024.pdf")
answer, err := client.Ask(ctx, vedika.Question{
	Text: "What did this reading say about my career, and does my chart agree?", Birth: birth, Speed: "pro-ultra",
	Attachments: []vedika.File{{Title: "reading-2024.pdf", MediaType: "application/pdf", Data: reading}},
	Show:        []string{"chart", "card"}, // what your app can show; then answer.Charts and answer.Cards
})
```

Add `"file"` to `Show` and a person who asks for a Word or Excel file gets its content in `answer.Files`, or in `file`
events on a stream; your app builds the file. While the model writes a call to your tool, `tool_use_delta` events carry
the input in pieces; run the call only from `tool_use`.

Name your own tools in `Tools`. When the answer needs one, the turn stops and the calls come back in
`answer.ToolCalls`. Run them, then send the same question again with the results:

```go
question.Tools = nil // the first request's tools stay in force
question.ToolTurnID = answer.ToolCalls.TurnID
question.ToolResults = []vedika.ToolResult{{ToolUseID: answer.ToolCalls.Calls[0].ID, Content: dates}}
answer, err = client.Ask(ctx, question)
```

Files are a PDF or plain text. A PDF on the web can go by its link:
`vedika.File{Title: "reading.pdf", URL: "https://..."}`. There is no limit on their number or pages beyond the 25 MB request body. A Pro
Ultra question takes up to 600 photos, 10 MB each as base64; photos and files sent as data share the 25 MB body. Tool names are 1 to 128 letters, digits, `_` or `-`,
and a tool's input schema can be any schema the model API takes. A tool call's input is what the model wrote: check
it before you use it. To say which tool the model may or must call, set `ToolChoice`, such as `&vedika.ToolChoice{Type: "any"}`. A tool type the
model API has of its own takes its `Type`, its `Name` and its other keys in `Extra`, with no schema. The model API's `computer_toolset_20260801` and `browser_toolset_20260801` take no name, their calls carry `ToolsetName`, and a tool type can start `bash_`, `text_editor_`, `computer_`, `browser_`, `memory_` or `wait_`. On Pro Ultra every new request gets a new answer; only a repeat of the same
request with the same `Idempotency-Key` within 6 hours returns the same answer, free. The max tokens setting goes up
to 128,000 there and covers the written answer; thinking is extra and billed as output, and the two together never
pass 128,000.

## Memory for each of your users

Send your own id for the end user as `MemoryUserID`. With memory across chats on for the key (dashboard, AI
defaults), the next chat can use what was saved for that id.

```go
saved, err := client.Memory(ctx, "user_42") // saved.Text
saved, err = client.ReplaceMemory(ctx, "user_42", "Prefers short answers in Hindi.")
deleted, err := client.DeleteMemory(ctx, "user_42")
```

## Show the support card

Some answers come with a short text that points the reader to help. It is in `answer.SupportCard`, and on a stream
already in `stream.Event().SupportCard`, before the first words of the answer. Show it as it is, before the answer,
and keep it on screen. A failed call can carry one too, in `e.SupportCard`.

Pro Ultra (`pro-ultra`) does not send this card: the model answers the message itself.

## When a call fails

Every failed call returns a `*vedika.Error`:

```go
var e *vedika.Error
if errors.As(err, &e) {
	switch e.Kind {
	case vedika.KindPaymentRequired:
		// add credit
	case vedika.KindRateLimit:
		// try again after e.RetryAfter
	case vedika.KindStreamInterrupted:
		fmt.Println(e.PartialAnswer)
	}
	log.Printf("vedika request %s: %v", e.RequestID, e)
}
```

The client already tries again, twice, after a lost connection, a server error or a short rate limit. Every call
sends a key that lets the API recognise the repeat, so a retry is charged once (the Vastu scan operations send
none: they name a repeat in the body). Pass `vedika.WithIdempotencyKey("…")` to set that key yourself, for example
to repeat a question safely after your program restarts.

A stream that breaks off is not asked again by itself.

## Everything else

```go
results, err := client.Batch(ctx, []vedika.BatchQuestion{{Text: "…"}, {Text: "…"}}) // up to 25
page, err := client.Conversations(ctx, 20, "")                                      // then page.NextCursor
chat, err := client.Conversation(ctx, answer.ConversationID)
err = client.ExtendConversation(ctx, answer.ConversationID) // keep it for another 24 hours
err = client.DeleteConversation(ctx, answer.ConversationID)
models, err := client.Models(ctx)
tokens, err := client.CountTokens(ctx, vedika.Question{Text: "…", Speed: "pro-ultra"})
wallet, err := client.Wallet(ctx)
```

`Do` calls [any other operation](https://vedika.io/developers/reference/endpoints.html):

```go
var chart struct {
	Data struct {
		Ascendant struct {
			Sign string `json:"sign"`
		} `json:"ascendant"`
	} `json:"data"`
}
err := client.Do(ctx, "POST", "/v2/astrology/kundli", nil, birth, &chart)
```

## Settings

```go
client, err := vedika.New(key,
	vedika.WithTimeout(3*time.Minute),       // one try, or the longest silence in a stream; 2 minutes
	vedika.WithMaxRetries(4),                // 2
	vedika.WithMaxRetryWait(10*time.Second), // 1 minute
	vedika.WithTransport(transport),         // a proxy, or tracing
)
```

A client is safe for use by many goroutines. Make one and keep it.

## Licence

MIT
