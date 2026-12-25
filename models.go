package vedika

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
)

// ModelPrices holds the prices per million tokens, in US dollars, past AboveTokens.
type ModelPrices struct {
	AboveTokens              int64    `json:"aboveTokens,omitempty"`
	InputUSDPerMillion       *float64 `json:"inputUsdPerMillion,omitempty"`
	CachedInputUSDPerMillion *float64 `json:"cachedInputUsdPerMillion,omitempty"`
	CacheWriteUSDPerMillion  *float64 `json:"cacheWriteUsdPerMillion,omitempty"`
	OutputUSDPerMillion      *float64 `json:"outputUsdPerMillion,omitempty"`
}

// ModelSupports says which settings a model accepts.
type ModelSupports struct {
	Streaming bool     `json:"streaming"`
	Images    bool     `json:"images"`
	WebSearch bool     `json:"webSearch"`
	Effort    []string `json:"effort"`
	Stop      bool     `json:"stop"`
	Seed      bool     `json:"seed"`
}

// ModelInfo describes one public model, its rates and what it accepts.
type ModelInfo struct {
	ID                       string        `json:"id"`
	Name                     string        `json:"name"`
	Status                   string        `json:"status,omitempty"`
	Speed                    string        `json:"speed"`
	Available                bool          `json:"available"`
	InputUSDPerMillion       *float64      `json:"inputUsdPerMillion,omitempty"`
	CachedInputUSDPerMillion *float64      `json:"cachedInputUsdPerMillion,omitempty"`
	CacheWriteUSDPerMillion  *float64      `json:"cacheWriteUsdPerMillion,omitempty"`
	OutputUSDPerMillion      *float64      `json:"outputUsdPerMillion,omitempty"`
	MaxOutputTokens          *int          `json:"maxOutputTokens,omitempty"`
	DefaultOutputTokens      *int          `json:"defaultOutputTokens,omitempty"`
	LongPrompt               *ModelPrices  `json:"longPrompt,omitempty"`
	Supports                 ModelSupports `json:"supports"`
}

// ModelLimits holds the input limits that apply across models.
type ModelLimits struct {
	QuestionCharacters     int `json:"questionCharacters"`
	SystemPromptCharacters int `json:"systemPromptCharacters"`
	Images                 int `json:"images"`
}

// ModelList is the public model catalogue and input limits.
type ModelList struct {
	Models []ModelInfo `json:"models"`
	Limits ModelLimits `json:"limits"`
}

// TokenCount is the free token count of a question before it is sent.
type TokenCount struct {
	InputTokens       int64 `json:"inputTokens"`
	SavedChatMessages int   `json:"savedChatMessages"`
}

// Models lists every public model with its prices, limits and supported settings. It is free.
func (c *Client) Models(ctx context.Context) (*ModelList, error) {
	call, err := c.newCall(http.MethodGet, "/api/v1/models", nil, nil, nil)
	if err != nil {
		return nil, err
	}
	var top map[string]json.RawMessage
	rep, err := c.fetch(ctx, call, &top)
	if err != nil {
		return nil, err
	}
	bad := func() (*ModelList, error) {
		return nil, &Error{
			Kind:      KindAPI,
			Status:    rep.status,
			RequestID: rep.requestID,
			Message:   "the API sent an answer that is not the expected JSON",
		}
	}
	rawModelsText := strings.TrimSpace(string(top["models"]))
	rawLimitsText := strings.TrimSpace(string(top["limits"]))
	if !strings.HasPrefix(rawModelsText, "[") || !strings.HasPrefix(rawLimitsText, "{") {
		return bad()
	}
	var rawModels []json.RawMessage
	var rawLimits map[string]json.RawMessage
	if json.Unmarshal(top["models"], &rawModels) != nil || json.Unmarshal(top["limits"], &rawLimits) != nil {
		return bad()
	}
	qLimit, okQ := parseNonNegativeInt(rawLimits["questionCharacters"])
	sLimit, okS := parseNonNegativeInt(rawLimits["systemPromptCharacters"])
	imgLimit, okI := parseNonNegativeInt(rawLimits["images"])
	if !okQ || !okS || !okI || qLimit > math.MaxInt || sLimit > math.MaxInt || imgLimit > math.MaxInt {
		return bad()
	}
	models := make([]ModelInfo, 0, len(rawModels))
	for _, rawRow := range rawModels {
		if !strings.HasPrefix(strings.TrimSpace(string(rawRow)), "{") {
			return bad()
		}
		var item ModelInfo
		if json.Unmarshal(rawRow, &item) != nil {
			return bad()
		}
		if item.Supports.Effort == nil {
			item.Supports.Effort = []string{}
		}
		models = append(models, item)
	}
	return &ModelList{
		Models: models,
		Limits: ModelLimits{
			QuestionCharacters:     int(qLimit),
			SystemPromptCharacters: int(sLimit),
			Images:                 int(imgLimit),
		},
	}, nil
}

// CountTokens counts the input tokens of a question, its instructions, any saved chat and photos.
// It is free and stores nothing.
func (c *Client) CountTokens(ctx context.Context, q Question) (*TokenCount, error) {
	body, err := q.body()
	if err != nil {
		return nil, err
	}
	call, err := c.newCall(http.MethodPost, freeCountPath, nil, body, nil)
	if err != nil {
		return nil, err
	}
	var wire map[string]json.RawMessage
	rep, err := c.fetch(ctx, call, &wire)
	if err != nil {
		return nil, err
	}
	input, okInput := parseNonNegativeInt(wire["inputTokens"])
	saved, okSaved := parseNonNegativeInt(wire["savedChatMessages"])
	if !okInput || !okSaved || saved > math.MaxInt {
		return nil, &Error{
			Kind:      KindAPI,
			Status:    rep.status,
			RequestID: rep.requestID,
			Message:   "the API sent an answer that is not the expected JSON",
		}
	}
	return &TokenCount{
		InputTokens:       input,
		SavedChatMessages: int(saved),
	}, nil
}

func parseNonNegativeInt(raw json.RawMessage) (int64, bool) {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}
