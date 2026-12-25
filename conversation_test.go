package vedika_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"

	vedika "github.com/vedika-io/vedika-sdk-go"
)

// The reply of GET /api/v1/conversations/{id}, as the API writes it.
const savedChat = `{"success":true,"data":{"conversationId":"conv_1","status":"active","messages":[
	{"role":"user","content":"When should I marry?","timestamp":"2026-12-24T10:00:00Z"},
	{"role":"user","content":"shadi kb hogi btaiye","timestamp":"2026-12-24T10:01:00Z"},
	{"role":"user","content":"मेरी शादी कब होगी?","timestamp":"2026-12-24T10:02:00Z"},
	{"role":"assistant","content":"உங்கள் திருமணம்","timestamp":"2026-12-24T10:03:00Z"}],
	"messageCount":4,"maxMessages":50,"hasBirthDetails":true,"hasSummarizedContext":true}}`

func TestAChatIsReadWithItsMessages(t *testing.T) {
	c := client(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, savedChat) })
	chat, err := c.Conversation(context.Background(), "conv_1")
	if err != nil {
		t.Fatal(err)
	}
	if chat.ID != "conv_1" || chat.MessageCount != 4 || !chat.HasBirthDetails || !chat.Summarized || len(chat.Messages) != 4 {
		t.Fatalf("got %+v", chat)
	}
	want := []string{"When should I marry?", "shadi kb hogi btaiye", "मेरी शादी कब होगी?", "உங்கள் திருமணம்"}
	for i, message := range chat.Messages {
		if message.Content != want[i] {
			t.Errorf("message %d is %q, want %q", i, message.Content, want[i])
		}
	}
}

func TestAChatIsKeptForTheHoursAsked(t *testing.T) {
	var sent []string
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent = append(sent, r.Method+" "+r.URL.Path+" "+string(body))
		fmt.Fprint(w, `{"success":true,"message":"ok","conversationId":"conv_1"}`)
	})
	if err := c.ExtendConversation(context.Background(), "conv_1"); err != nil {
		t.Fatal(err)
	}
	if err := c.ExtendConversationFor(context.Background(), "conv_1", 720); err != nil {
		t.Fatal(err)
	}
	path := "POST /api/v1/conversations/conv_1/extend "
	if len(sent) != 2 || sent[0] != path+`{"hours":24}` || sent[1] != path+`{"hours":720}` {
		t.Fatalf("sent %q", sent)
	}
}

func TestAChatIsCompacted(t *testing.T) {
	replies := []string{
		`{"conversationId":"conv_1","compacted":true,"reason":"compacted","tokensBefore":9000,"tokensAfter":600}`,
		`{"conversationId":"conv_1","compacted":false,"reason":"nothing_to_compact","tokensBefore":null,"tokensAfter":null}`,
	}
	var paths []string
	c := client(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		fmt.Fprint(w, replies[len(paths)-1])
	})
	var got []*vedika.Compaction
	for range replies {
		one, err := c.CompactConversation(context.Background(), "conv_1")
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, one)
	}
	if paths[0] != "POST /api/v1/conversations/conv_1/compact" {
		t.Fatalf("sent %q", paths[0])
	}
	if !got[0].Compacted || got[0].TokensBefore == nil || *got[0].TokensBefore != 9000 || *got[0].TokensAfter != 600 {
		t.Fatalf("got %+v", got[0])
	}
	if got[1].Compacted || got[1].Reason != "nothing_to_compact" || got[1].TokensBefore != nil {
		t.Fatalf("got %+v", got[1])
	}
}
