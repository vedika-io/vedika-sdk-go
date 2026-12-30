package vedika

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// BatchQuestion is one question of a batch.
type BatchQuestion struct {
	Text         string        `json:"question"`
	Birth        *BirthDetails `json:"birthDetails,omitempty"`
	PartnerBirth *BirthDetails `json:"partnerBirthDetails,omitempty"`
	Language     string        `json:"language,omitempty"`
}

// BatchResult is the outcome of a batch.
type BatchResult struct {
	ID        string      `json:"batchId"`
	Status    string      `json:"status"` // "completed", "partial_failure" or "failed"
	Succeeded int         `json:"succeeded"`
	Failed    int         `json:"failed"`
	Results   []BatchItem `json:"results"`
}

// BatchItem is the outcome of one question; Index is its place in the list you sent.
type BatchItem struct {
	Index   int            `json:"index"`
	Success bool           `json:"success"`
	Data    map[string]any `json:"data"`  // the answer, when it succeeded
	Error   string         `json:"error"` // why not, when it failed
}

// MaxBatch is the most questions one batch may hold.
const MaxBatch = 25

// Batch asks up to 25 questions in one call and waits for all of them. One question that fails
// does not fail the call: look at each item.
func (c *Client) Batch(ctx context.Context, questions []BatchQuestion, options ...CallOption) (*BatchResult, error) {
	if len(questions) == 0 || len(questions) > MaxBatch {
		return nil, invalidInput("a batch holds 1 to 25 questions")
	}
	call, err := c.newCall(http.MethodPost, "/api/v1/batch", nil, map[string]any{"queries": questions}, options)
	if err != nil {
		return nil, err
	}
	var out struct {
		Data BatchResult `json:"data"`
	}
	if _, err := c.fetch(ctx, call, &out); err != nil {
		return nil, err
	}
	return &out.Data, nil
}

// Conversation is one saved chat. Messages is filled only by Client.Conversation.
type Conversation struct {
	ID              string
	Title           string // the start of the first question; only in the list
	Status          string
	MessageCount    int
	HasBirthDetails bool
	// Summarized says that older messages were made into a summary, so Messages is not all of them.
	Summarized     bool
	CreatedAt      string
	LastActivityAt string
	ExpiresAt      string
	Messages       []Message
}

// Compaction is what became of a call to CompactConversation.
type Compaction struct {
	ConversationID string `json:"conversationId"`
	Compacted      bool   `json:"compacted"`
	Reason         string `json:"reason"`       // "compacted", "nothing_to_compact", "not_available" or "failed"
	TokensBefore   *int   `json:"tokensBefore"` // nil unless the chat was compacted
	TokensAfter    *int   `json:"tokensAfter"`  // nil unless the chat was compacted
}

// Message is one message of a Conversation. Role is "user" or "assistant".
type Message struct {
	Role      string `json:"role"`
	Content   string `json:"content"`
	Timestamp string `json:"timestamp"`
}

// ConversationPage is one page of chats, the latest first. NextCursor is empty on the last page.
type ConversationPage struct {
	Conversations []Conversation
	NextCursor    string
}

type conversationJSON struct {
	ID              string    `json:"id"`
	ConversationID  string    `json:"conversationId"`
	Title           string    `json:"title"`
	Status          string    `json:"status"`
	MessageCount    int       `json:"messageCount"`
	HasBirthDetails bool      `json:"hasBirthDetails"`
	Summarized      bool      `json:"hasSummarizedContext"`
	BirthDetails    any       `json:"birthDetails"`
	CreatedAt       string    `json:"createdAt"`
	LastActivityAt  string    `json:"lastActivityAt"`
	ExpiresAt       string    `json:"expiresAt"`
	Messages        []Message `json:"messages"`
}

func (j conversationJSON) conversation() Conversation {
	id := j.ID
	if id == "" {
		id = j.ConversationID // the list names it so
	}
	return Conversation{
		ID: id, Title: j.Title, Status: j.Status, MessageCount: j.MessageCount,
		HasBirthDetails: j.HasBirthDetails || j.BirthDetails != nil, Summarized: j.Summarized,
		CreatedAt: j.CreatedAt, LastActivityAt: j.LastActivityAt, ExpiresAt: j.ExpiresAt, Messages: j.Messages,
	}
}

// Conversations lists the chats that are still open. A limit of 0 takes the API's default (10);
// the most is 100. For the next page pass the NextCursor of the last one.
func (c *Client) Conversations(ctx context.Context, limit int, cursor string) (*ConversationPage, error) {
	query := url.Values{}
	if limit != 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	var body struct {
		Data struct {
			Conversations []conversationJSON `json:"conversations"`
			NextCursor    string             `json:"nextCursor"`
		} `json:"data"`
	}
	if err := c.Do(ctx, http.MethodGet, "/api/v1/conversations", query, nil, &body); err != nil {
		return nil, err
	}
	page := &ConversationPage{NextCursor: body.Data.NextCursor}
	for _, row := range body.Data.Conversations {
		page.Conversations = append(page.Conversations, row.conversation())
	}
	return page, nil
}

// Conversation gives one chat with its messages.
func (c *Client) Conversation(ctx context.Context, id string) (*Conversation, error) {
	path, err := conversationPath(id)
	if err != nil {
		return nil, err
	}
	var body struct {
		Data conversationJSON `json:"data"`
	}
	if err := c.Do(ctx, http.MethodGet, path, nil, nil, &body); err != nil {
		return nil, err
	}
	out := body.Data.conversation()
	return &out, nil
}

// ExtendConversation keeps a chat for another 24 hours. It is free.
func (c *Client) ExtendConversation(ctx context.Context, id string) error {
	return c.ExtendConversationFor(ctx, id, 24)
}

// ExtendConversationFor keeps a chat for that many hours more, from 1 to 8760. A chat that has
// already expired is not opened again: the error has the Code "CONVERSATION_EXPIRED". It is free.
func (c *Client) ExtendConversationFor(ctx context.Context, id string, hours int) error {
	path, err := conversationPath(id)
	if err != nil {
		return err
	}
	return c.Do(ctx, http.MethodPost, path+"/extend", nil, map[string]int{"hours": hours}, nil)
}

// CompactConversation makes the older messages of a long chat into a summary now. The API does it
// by itself when a chat needs it. Look at Reason to see what happened. It is free.
func (c *Client) CompactConversation(ctx context.Context, id string) (*Compaction, error) {
	path, err := conversationPath(id)
	if err != nil {
		return nil, err
	}
	out := &Compaction{}
	if err := c.Do(ctx, http.MethodPost, path+"/compact", nil, nil, out); err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteConversation deletes a chat.
func (c *Client) DeleteConversation(ctx context.Context, id string) error {
	path, err := conversationPath(id)
	if err != nil {
		return err
	}
	return c.Do(ctx, http.MethodDelete, path, nil, nil, nil)
}

func conversationPath(id string) (string, error) {
	return idPath("/api/v1/conversations/", "conversation", id)
}

func idPath(root, what, id string) (string, error) {
	if strings.TrimSpace(id) == "" || id == "." || id == ".." {
		return "", invalidInput("the " + what + " id is empty or not an id")
	}
	return root + url.PathEscape(id), nil
}

// DownloadFile reads the bytes of a file an answer made, by its AnswerFile.ID.
func (c *Client) DownloadFile(ctx context.Context, fileID string, options ...CallOption) ([]byte, error) {
	path, err := idPath("/v1/files/", "file", fileID)
	if err != nil {
		return nil, err
	}
	call, err := c.newCall(http.MethodGet, path+"/content", nil, nil, options)
	if err != nil {
		return nil, err
	}
	reply, err := c.send(ctx, call)
	if err != nil {
		return nil, err
	}
	return reply.body, nil
}

// Memory is what is saved for one of your end users.
type Memory struct {
	UserID    string `json:"memoryUserId"`
	Text      string `json:"text"`
	UpdatedAt string `json:"updatedAt"`
}

// Memory reads what is saved for one of your end users, by the MemoryUserID you send with their
// questions. An error with Code "MEMORY_NOT_FOUND" means that nothing is saved. It is free.
func (c *Client) Memory(ctx context.Context, userID string) (*Memory, error) {
	return c.memory(ctx, http.MethodGet, userID, nil)
}

// ReplaceMemory replaces what is saved for one of your end users, up to 6,000 characters. Memory
// across chats must be on for the key (dashboard, AI defaults). It is free.
func (c *Client) ReplaceMemory(ctx context.Context, userID, text string) (*Memory, error) {
	return c.memory(ctx, http.MethodPut, userID, map[string]string{"text": text})
}

func (c *Client) memory(ctx context.Context, method, userID string, body any) (*Memory, error) {
	path, err := idPath("/api/v1/memory/", "end user's", userID)
	if err != nil {
		return nil, err
	}
	out := &Memory{}
	if err := c.Do(ctx, method, path, nil, body, out); err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteMemory deletes what is saved for one of your end users, and says whether there was
// anything. It is free, and works with memory off too.
func (c *Client) DeleteMemory(ctx context.Context, userID string) (bool, error) {
	path, err := idPath("/api/v1/memory/", "end user's", userID)
	if err != nil {
		return false, err
	}
	var out struct {
		Deleted bool `json:"deleted"`
	}
	err = c.Do(ctx, http.MethodDelete, path, nil, nil, &out)
	return out.Deleted, err
}

// Wallet is the account's balance.
type Wallet struct {
	BalanceCents int64  `json:"balance"`
	BalanceUSD   string `json:"balanceUsd"` // the same amount in dollars, "22.00"
	Currency     string `json:"currency"`
}

// Wallet gives the account's balance. It is free.
func (c *Client) Wallet(ctx context.Context) (*Wallet, error) {
	out := &Wallet{}
	if err := c.Do(ctx, http.MethodGet, "/api/v1/usage/wallet", nil, nil, out); err != nil {
		return nil, err
	}
	return out, nil
}
