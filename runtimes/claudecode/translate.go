package claudecode

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"hark/runtimes"
)

// Claude's lines are decoded leniently: each release adds members, and unknown ones are ignored.

type apiUsage struct {
	Input         int64 `json:"input_tokens"`
	Output        int64 `json:"output_tokens"`
	CacheRead     int64 `json:"cache_read_input_tokens"`
	CacheCreation int64 `json:"cache_creation_input_tokens"`
}

// merge keeps the largest of each counter: message_start and message_delta each report some of them.
func (u apiUsage) merge(other apiUsage) apiUsage {
	return apiUsage{max(u.Input, other.Input), max(u.Output, other.Output), max(u.CacheRead, other.CacheRead), max(u.CacheCreation, other.CacheCreation)}
}

func (u apiUsage) usage() runtimes.Usage {
	return runtimes.Usage{InputTokens: u.Input, OutputTokens: u.Output, CacheReadTokens: u.CacheRead, CacheCreationTokens: u.CacheCreation}
}

type streamEventLine struct {
	ParentToolUseID *string `json:"parent_tool_use_id"`
	Event           struct {
		Type    string `json:"type"`
		Message struct {
			ID    string   `json:"id"`
			Model string   `json:"model"`
			Usage apiUsage `json:"usage"`
		} `json:"message"`
		Delta struct {
			Type       string `json:"type"`
			Text       string `json:"text"`
			Thinking   string `json:"thinking"`
			StopReason string `json:"stop_reason"`
		} `json:"delta"`
		Usage apiUsage `json:"usage"`
	} `json:"event"`
}

type assistantLine struct {
	UUID            string         `json:"uuid"`
	ParentToolUseID *string        `json:"parent_tool_use_id"`
	Error           jsontext.Value `json:"error"`
	Message         struct {
		ID         string   `json:"id"`
		Model      string   `json:"model"`
		StopReason string   `json:"stop_reason"`
		Usage      apiUsage `json:"usage"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
}

type resultLine struct {
	Subtype        string   `json:"subtype"`
	IsError        bool     `json:"is_error"`
	Result         string   `json:"result"`
	Errors         []string `json:"errors"`
	StopReason     string   `json:"stop_reason"`
	TotalCostUSD   *float64 `json:"total_cost_usd"`
	DurationAPIMs  *float64 `json:"duration_api_ms"`
	APIErrorStatus *int     `json:"api_error_status"`
	ModelUsage     map[string]struct {
		ContextWindow  int64  `json:"contextWindow"`
		CanonicalModel string `json:"canonicalModel"`
	} `json:"modelUsage"`
}

// sinceLastResult is what a result line says was used since the result before it, over all models, and its cost, nil
// when the line doesn't say. A copy's first turn is known only from this: its total_cost_usd starts from what the
// original's claude saved when it last exited, or from zero, and nothing says which.
func sinceLastResult(raw []byte) (runtimes.Usage, *float64, error) {
	var r struct {
		Models map[string]struct {
			Input         int64   `json:"inputTokens"`
			Output        int64   `json:"outputTokens"`
			CacheRead     int64   `json:"cacheReadInputTokens"`
			CacheCreation int64   `json:"cacheCreationInputTokens"`
			CostUSD       float64 `json:"costUSD"`
		} `json:"model_usage_since_last_result"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Models == nil {
		return runtimes.Usage{}, nil, err
	}
	var used runtimes.Usage
	var cost float64
	for _, m := range r.Models {
		used = used.Plus(runtimes.Usage{InputTokens: m.Input, OutputTokens: m.Output, CacheReadTokens: m.CacheRead, CacheCreationTokens: m.CacheCreation})
		cost += m.CostUSD
	}
	return used, &cost, nil
}

type rateLimitLine struct {
	Info struct {
		Status        string   `json:"status"`
		ResetsAt      *float64 `json:"resetsAt"`
		RateLimitType string   `json:"rateLimitType"`
		Windows       map[string]struct {
			Utilization *float64 `json:"utilization"`
			ResetsAt    *float64 `json:"resetsAt"`
		} `json:"unifiedWindows"`
	} `json:"rate_limit_info"`
}

// A rejection is the limit that refused a request, for the turn's error.
type rejection struct {
	limitType string
	resetsAt  *int64
}

type call struct {
	id, model, uuid, stop string
	usage                 apiUsage
	streamed, completed   bool
}

type translator struct {
	model    string
	calls    map[string]*call
	order    []string
	current  string
	rejected *rejection
	limited  bool
}

func newTranslator(model string) *translator {
	return &translator{model: model, calls: map[string]*call{}}
}

func (t *translator) call(id string) *call {
	c := t.calls[id]
	if c == nil {
		c = &call{id: id, model: t.model}
		t.calls[id] = c
		t.order = append(t.order, id)
	}
	return c
}

func (t *translator) translate(l line) []runtimes.Event {
	switch l.Type {
	case "stream_event":
		return t.streamEvent(l.raw)
	case "assistant":
		return t.assistant(l.raw)
	case "rate_limit_event":
		return t.rateLimit(l.raw)
	case "system":
		if l.Subtype == "compact_boundary" {
			return t.compacted(l.raw)
		}
	}
	return nil
}

// compacted is Claude's own compaction; post_tokens is optional and stays in the raw table.
func (t *translator) compacted(raw []byte) []runtimes.Event {
	var c struct {
		Metadata struct {
			Trigger   string  `json:"trigger"`
			PreTokens float64 `json:"pre_tokens"`
		} `json:"compact_metadata"`
	}
	if json.Unmarshal(raw, &c) != nil {
		return nil
	}
	return []runtimes.Event{{Type: runtimes.Compacted, Trigger: c.Metadata.Trigger, PreTokens: int64(c.Metadata.PreTokens)}}
}

// rateLimit reports every window Claude Code listed. A report with no list, such as some rejections, says nothing about
// the other limits, so it only words the turn's error; an empty list says there are none.
func (t *translator) rateLimit(raw []byte) []runtimes.Event {
	var r rateLimitLine
	if json.Unmarshal(raw, &r) != nil || r.Info.Status == "" {
		return nil
	}
	t.rejected = nil
	if r.Info.Status == "rejected" {
		t.rejected = &rejection{limitType: r.Info.RateLimitType, resetsAt: seconds(r.Info.ResetsAt)}
	}
	if r.Info.Windows == nil {
		return nil
	}
	windows := []runtimes.RateLimitWindow{}
	for _, name := range slices.Sorted(maps.Keys(r.Info.Windows)) {
		w := r.Info.Windows[name]
		windows = append(windows, runtimes.RateLimitWindow{Name: name, Utilization: w.Utilization, ResetsAt: seconds(w.ResetsAt)})
	}
	return []runtimes.Event{{Type: runtimes.RateLimit, RateLimits: windows}}
}

func seconds(at *float64) *int64 {
	if at == nil {
		return nil
	}
	return new(int64(*at))
}

func (t *translator) streamEvent(raw []byte) []runtimes.Event {
	var e streamEventLine
	if json.Unmarshal(raw, &e) != nil || e.ParentToolUseID != nil {
		return nil
	}
	switch e.Event.Type {
	case "message_start":
		c := t.call(e.Event.Message.ID)
		c.streamed = true
		if e.Event.Message.Model != "" {
			c.model = e.Event.Message.Model
		}
		c.usage = c.usage.merge(e.Event.Message.Usage)
		t.current = c.id
	case "content_block_delta":
		if t.current == "" {
			return nil
		}
		switch e.Event.Delta.Type {
		case "text_delta":
			return []runtimes.Event{{Type: runtimes.TextDelta, CallID: t.current, Kind: runtimes.KindText, Text: e.Event.Delta.Text}}
		case "thinking_delta":
			return []runtimes.Event{{Type: runtimes.TextDelta, CallID: t.current, Kind: runtimes.KindThinking, Text: e.Event.Delta.Thinking}}
		}
	case "content_block_stop":
		if t.current != "" {
			return []runtimes.Event{{Type: runtimes.BlockEnded, CallID: t.current}}
		}
	case "message_delta":
		if c := t.calls[t.current]; c != nil {
			c.usage = c.usage.merge(e.Event.Usage)
			if e.Event.Delta.StopReason != "" {
				c.stop = e.Event.Delta.StopReason
			}
		}
	case "message_stop":
		if c := t.calls[t.current]; c != nil {
			t.current = ""
			return t.complete(c)
		}
	}
	return nil
}

// assistant frames repeat what streamed, one per content block; hark keeps only the last frame's uuid, Claude's transcript id.
func (t *translator) assistant(raw []byte) []runtimes.Event {
	var a assistantLine
	if json.Unmarshal(raw, &a) != nil || a.ParentToolUseID != nil || a.Message.ID == "" {
		return nil
	}
	if len(a.Error) > 0 && string(a.Error) != "null" {
		t.limited = t.limited || string(a.Error) == `"rate_limit"`
		return nil
	}
	c := t.call(a.Message.ID)
	c.uuid = a.UUID
	if c.streamed {
		return nil
	}
	if a.Message.Model != "" {
		c.model = a.Message.Model
	}
	c.usage = c.usage.merge(a.Message.Usage)
	if a.Message.StopReason != "" {
		c.stop = a.Message.StopReason
	}
	var text strings.Builder
	for _, block := range a.Message.Content {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	if text.Len() == 0 {
		return nil
	}
	return []runtimes.Event{{Type: runtimes.TextDelta, CallID: c.id, Kind: runtimes.KindText, Text: text.String()}, {Type: runtimes.BlockEnded, CallID: c.id}}
}

func (t *translator) complete(c *call) []runtimes.Event {
	if c.completed {
		return nil
	}
	c.completed = true
	id := c.uuid
	if id == "" {
		id = c.id
	}
	stop := c.stop
	if stop == "" {
		stop = "none"
	}
	return []runtimes.Event{{Type: runtimes.MessageCompleted, CallID: c.id, RuntimeMessageID: id, Model: c.model, Usage: c.usage.usage(), StopReason: stop}}
}

// result ends the turn. Calls that never streamed are completed here, as no message_stop will.
func (t *translator) result(raw []byte) []runtimes.Event {
	var events []runtimes.Event
	for _, id := range t.order {
		if c := t.calls[id]; !c.streamed {
			events = append(events, t.complete(c)...)
		}
	}
	var r resultLine
	if err := json.Unmarshal(raw, &r); err != nil {
		return append(events, runtimes.Event{Type: runtimes.TurnResult, Received: true, StopReason: "none", Errors: []string{"claude's result could not be read: " + err.Error()}})
	}
	events = append(events, t.contextWindow(r)...)
	result := runtimes.Event{Type: runtimes.TurnResult, Received: true, StopReason: r.StopReason, Errors: resultErrors(r)}
	if result.Errors != nil && (t.limited || t.rejected != nil && r.APIErrorStatus != nil && *r.APIErrorStatus == 429) {
		result.Errors = []string{limitError(t.rejected, r.Result)}
	}
	if result.StopReason == "" {
		result.StopReason = "none"
	}
	if r.TotalCostUSD != nil {
		result.RuntimeCostUSD = r.TotalCostUSD
	}
	// Read apart, so that a change in its form can't fail a turn.
	_, result.TurnCostUSD, _ = sinceLastResult(raw)
	if r.DurationAPIMs != nil {
		ms := int64(*r.DurationAPIMs)
		result.RuntimeAPIDurationMs = &ms
	}
	return append(events, result)
}

// contextWindow reports the window of the model that made the turn's last completed request. modelUsage is keyed by
// the model as Claude Code was asked for it, which may differ from the model the API names, such as
// "claude-opus-4-7[1m]" for "claude-opus-4-7"; so a key matches exactly, by its canonicalModel, or once a bracketed
// suffix is cut, and otherwise a lone entry is taken as the model's.
func (t *translator) contextWindow(r resultLine) []runtimes.Event {
	var model string
	for _, id := range t.order {
		if c := t.calls[id]; c.completed {
			model = c.model
		}
	}
	if model == "" || len(r.ModelUsage) == 0 {
		return nil
	}
	window := int64(0)
	if u, ok := r.ModelUsage[model]; ok {
		window = u.ContextWindow
	} else {
		for _, key := range slices.Sorted(maps.Keys(r.ModelUsage)) {
			u := r.ModelUsage[key]
			base, _, _ := strings.Cut(key, "[")
			if u.CanonicalModel == model || base == model || len(r.ModelUsage) == 1 {
				window = u.ContextWindow
				break
			}
		}
	}
	if window <= 0 {
		return nil
	}
	return []runtimes.Event{{Type: runtimes.ContextWindow, Model: model, ContextWindow: window}}
}

// limitError names the window and when it resets, in UTC: hark can't know the reader's time zone.
func limitError(rejected *rejection, said string) string {
	message := "Claude Code subscription limit reached"
	if rejected != nil && rejected.limitType != "" {
		message += " (" + strings.ReplaceAll(rejected.limitType, "_", " ") + ")"
	}
	message += "."
	if rejected != nil && rejected.resetsAt != nil {
		message += " Resets at " + time.Unix(*rejected.resetsAt, 0).UTC().Format(time.RFC3339) + "."
	}
	if said = strings.TrimSpace(said); said != "" {
		message += " Claude Code said: " + said
	}
	return message
}

func resultErrors(r resultLine) []string {
	status := 0
	if r.Subtype == "success" && r.APIErrorStatus != nil {
		status = *r.APIErrorStatus
	}
	if r.Subtype == "success" && !r.IsError && status < 400 {
		return nil
	}
	text := r.Result
	if r.Subtype != "success" {
		text = strings.Join(r.Errors, "\n")
	}
	text = strings.ReplaceAll(text, "Please run /login", "Run `claude auth login` in a terminal")
	text = strings.ReplaceAll(text, "run /login", "run `claude auth login` in a terminal")
	switch {
	case status == 529:
		text = "Anthropic is overloaded (529). Claude Code exhausted its retries. Try again shortly."
	case status >= 500:
		text = fmt.Sprintf("Anthropic returned HTTP %d. Claude Code exhausted its retries. Try again shortly.", status)
	case strings.TrimSpace(text) == "" && status > 0:
		text = fmt.Sprintf("Claude Code could not finish its reply (HTTP %d)", status)
	case strings.TrimSpace(text) == "":
		text = "Claude Code could not finish its reply"
	}
	return []string{text}
}
