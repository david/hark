package client

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"net/url"
	"strconv"
)

type NewSession struct {
	Title        string `json:"title"`
	Runtime      string `json:"runtime"`
	Model        string `json:"model"`
	Effort       string `json:"effort"`
	Cwd          string `json:"cwd"`
	SystemPrompt string `json:"systemPrompt"`
	Script       string `json:"script"`
}

type Session struct {
	SessionID      string         `json:"sessionId"`
	Title          string         `json:"title"`
	Runtime        string         `json:"runtime"`
	Model          string         `json:"model"`
	Effort         string         `json:"effort"`
	Cwd            string         `json:"cwd"`
	SystemPrompt   string         `json:"systemPrompt"`
	SpawnedBy      string         `json:"spawnedBy"`
	Status         string         `json:"status"`
	RuntimeSession RuntimeSession `json:"runtimeSession"`
	Home           string         `json:"home"`
}

// RuntimeSession is the runtime session that holds a session's conversation, up to a position of the log. It is zero
// when the server gives none, "none".
type RuntimeSession struct {
	ID   string `json:"id"`
	UpTo int64  `json:"upTo"`
}

func (r *RuntimeSession) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	*r = RuntimeSession{}
	if dec.PeekKind() != '{' {
		return dec.SkipValue()
	}
	type plain RuntimeSession
	return json.UnmarshalDecode(dec, (*plain)(r))
}

// Listed is one row of the session list. Position is where the list was read in the event log, the same on every row.
type Listed struct {
	SessionID string `json:"sessionId"`
	SpawnedBy string `json:"spawnedBy"`
	Status    string `json:"status"`
	Archived  bool   `json:"archived"`
	Waiting   int    `json:"waiting"`
	Position  int64  `json:"position"`
}

// Sessions lists every session, children and archived ones included.
func (c *Client) Sessions(ctx context.Context) ([]Listed, error) {
	var list []Listed
	err := c.callJSON(ctx, http.MethodGet, "/sessions?archived=all&children=true", nil, &list)
	return list, err
}

func (c *Client) NewSession(ctx context.Context, s NewSession) (string, error) {
	var created struct {
		SessionID string `json:"sessionId"`
	}
	err := c.callJSON(ctx, http.MethodPost, "/sessions", s, &created)
	return created.SessionID, err
}

// CheckNewSession fails if the server can't be reached or would refuse s for its title, runtime, model, effort, cwd or
// system prompt template, else it returns the cwd s would get. It creates nothing, and an older server checks only the
// runtime and the template.
func (c *Client) CheckNewSession(ctx context.Context, s NewSession) (string, error) {
	query := url.Values{}
	for key, value := range map[string]string{"title": s.Title, "cwd": s.Cwd, "runtime": s.Runtime, "model": s.Model, "effort": s.Effort} {
		if value != "" {
			query.Set(key, value)
		}
	}
	var checked struct {
		Cwd string `json:"cwd"`
	}
	err := c.callJSON(ctx, http.MethodGet, "/context?"+query.Encode(), nil, &checked)
	return checked.Cwd, err
}

func (c *Client) Session(ctx context.Context, id string) (Session, error) {
	var session Session
	err := c.callJSON(ctx, http.MethodGet, "/sessions/"+url.PathEscape(id), nil, &session)
	return session, err
}

// Image is an image sent with a message: n in its [image n] tag, and its bytes.
type Image struct {
	Number int    `json:"number"`
	Data   []byte `json:"data"`
}

func (c *Client) Send(ctx context.Context, id, text string, images ...Image) (string, error) {
	var sent struct {
		MessageID string `json:"messageId"`
	}
	body := struct {
		Text   string  `json:"text"`
		Images []Image `json:"images,omitempty"`
	}{text, images}
	err := c.callJSON(ctx, http.MethodPost, "/sessions/"+url.PathEscape(id)+"/messages", body, &sent)
	return sent.MessageID, err
}

// NextImage is the number the session's next image takes, n in its [image n] tag: tags are numbered per session.
func (c *Client) NextImage(ctx context.Context, id string) (int, error) {
	var next struct {
		NextImage int `json:"nextImage"`
	}
	err := c.callJSON(ctx, http.MethodGet, "/sessions/"+url.PathEscape(id)+"/next-image", nil, &next)
	return next.NextImage, err
}

// Image fetches the bytes of an image a message carries, by its ID.
func (c *Client) Image(ctx context.Context, id string) ([]byte, error) {
	return c.Call(ctx, http.MethodGet, "/images/"+url.PathEscape(id), nil)
}

func (c *Client) Interrupt(ctx context.Context, id string) (bool, error) {
	var result struct {
		Interrupted bool `json:"interrupted"`
	}
	err := c.callJSON(ctx, http.MethodPost, "/sessions/"+url.PathEscape(id)+"/interrupt", nil, &result)
	return result.Interrupted, err
}

func (c *Client) Head(ctx context.Context, path string, since int64) (int64, error) {
	head := since
	err := c.Stream(ctx, path+"?since="+strconv.FormatInt(since, 10), func(frame Frame) error {
		if position, err := strconv.ParseInt(frame.ID, 10, 64); err == nil {
			head = max(head, position)
		}
		return nil
	})
	return head, err
}

func (c *Client) callJSON(ctx context.Context, method, path string, body, out any) error {
	data, err := c.Call(ctx, method, path, body)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
