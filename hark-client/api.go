package client

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/url"
	"strconv"

	api "github.com/david/hark/hark-api"
)

// Sessions lists every session, children and archived ones included.
func (c *Client) Sessions(ctx context.Context) ([]api.ListedSession, error) {
	var list []api.ListedSession
	err := c.callJSON(ctx, http.MethodGet, "/sessions?archived=all&children=true", nil, &list)
	return list, err
}

func (c *Client) NewSession(ctx context.Context, s api.NewSession) (string, error) {
	var created api.CreatedSession
	err := c.callJSON(ctx, http.MethodPost, "/sessions", s, &created)
	return created.SessionID, err
}

// CheckNewSession fails if the server can't be reached or would refuse s for its title, runtime, model, effort, cwd or
// system prompt template, else it returns the cwd s would get. It creates nothing, and an older server checks only the
// runtime and the template.
func (c *Client) CheckNewSession(ctx context.Context, s api.NewSession) (string, error) {
	query := url.Values{}
	for key, value := range map[string]string{"title": s.Title, "cwd": s.Cwd, "runtime": s.Runtime, "model": s.Model, "effort": s.Effort} {
		if value != "" {
			query.Set(key, value)
		}
	}
	var checked api.Context
	err := c.callJSON(ctx, http.MethodGet, "/context?"+query.Encode(), nil, &checked)
	return checked.Cwd, err
}

func (c *Client) Session(ctx context.Context, id string) (api.Session, error) {
	var session api.Session
	err := c.callJSON(ctx, http.MethodGet, "/sessions/"+url.PathEscape(id), nil, &session)
	return session, err
}

func (c *Client) Send(ctx context.Context, id, text string, images ...api.Image) (string, error) {
	var sent api.SentMessage
	err := c.callJSON(ctx, http.MethodPost, "/sessions/"+url.PathEscape(id)+"/messages", api.SendMessage{Text: text, Images: images}, &sent)
	return sent.MessageID, err
}

// NextImage is the number the session's next image takes, n in its [image n] tag: tags are numbered per session.
func (c *Client) NextImage(ctx context.Context, id string) (int, error) {
	var next api.NextImage
	err := c.callJSON(ctx, http.MethodGet, "/sessions/"+url.PathEscape(id)+"/next-image", nil, &next)
	return next.NextImage, err
}

// Image fetches the bytes of an image a message carries, by its ID.
func (c *Client) Image(ctx context.Context, id string) ([]byte, error) {
	return c.Call(ctx, http.MethodGet, "/images/"+url.PathEscape(id), nil)
}

func (c *Client) Interrupt(ctx context.Context, id string) (bool, error) {
	var result api.Interrupted
	err := c.callJSON(ctx, http.MethodPost, "/sessions/"+url.PathEscape(id)+"/interrupt", nil, &result)
	return result.Interrupted, err
}

// Archive archives a session and all that it spawned.
func (c *Client) Archive(ctx context.Context, id string) (api.ArchivedSession, error) {
	var archived api.ArchivedSession
	err := c.callJSON(ctx, http.MethodPost, "/sessions/"+url.PathEscape(id)+"/archive", nil, &archived)
	return archived, err
}

// AppendEvent records an event of the caller's own about a session. Its type starts with "client:", and its payload is
// a JSON object.
func (c *Client) AppendEvent(ctx context.Context, id, eventType string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = c.Call(ctx, http.MethodPost, "/sessions/"+url.PathEscape(id)+"/events", api.AppendEvent{Type: eventType, Payload: data})
	return err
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
