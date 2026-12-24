package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	server       string
	tcp          bool
	label        string
	sessionToken string
	serverToken  string
	window       string
	schedule     string
	http         *http.Client
	dial         Dial
	idle         time.Duration
	pause        func(context.Context, time.Duration) error
}

type Dial func(ctx context.Context, network, address string) (net.Conn, error)

type Option func(*Client)

func WithDial(dial Dial) Option {
	return func(c *Client) { c.dial = dial }
}

// Keepalives count as activity, so only a dead or silent link hits the idle timeout.
func WithIdleTimeout(d time.Duration) Option {
	return func(c *Client) { c.idle = d }
}

// WithWindow names the window that every request comes from, streams included, by a UUID. The turn that a message from it
// starts can then act on that window.
func WithWindow(id string) Option {
	return func(c *Client) { c.window = id }
}

// WithSchedule sends messages as from a schedule, given as NAME:WHY. An older server ignores it, and the message is then
// from the user, rather than refused and lost.
func WithSchedule(schedule string) Option {
	return func(c *Client) { c.schedule = schedule }
}

func New(server, label, sessionToken, serverToken string, options ...Option) (*Client, error) {
	network, address, err := Address(server)
	if err != nil {
		return nil, err
	}
	c := &Client{
		server:       server,
		tcp:          network == "tcp",
		label:        label,
		sessionToken: sessionToken,
		serverToken:  serverToken,
		dial:         (&net.Dialer{}).DialContext,
		idle:         idleTimeout,
		pause:        pause,
	}
	for _, option := range options {
		option(c)
	}
	c.http = dialer(network, address, c.dial)
	return c, nil
}

func IsURL(server string) bool {
	return strings.HasPrefix(server, "http://") || strings.HasPrefix(server, "https://")
}

func Address(server string) (network, address string, err error) {
	if !IsURL(server) {
		return "unix", server, nil
	}
	if strings.HasPrefix(server, "https://") {
		return "", "", fmt.Errorf("HARK_SERVER %s: hark speaks plain HTTP; use http:// over Tailscale", server)
	}
	u, err := url.Parse(server)
	if err != nil {
		return "", "", fmt.Errorf("HARK_SERVER: %w", err)
	}
	if u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", "", fmt.Errorf("HARK_SERVER %s: want http://host:port, with no path", server)
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	return "tcp", net.JoinHostPort(u.Hostname(), port), nil
}

func HTTP(socket string) *http.Client {
	return dialer("unix", socket, (&net.Dialer{}).DialContext)
}

func dialer(network, address string, dial Dial) *http.Client {
	return &http.Client{Transport: &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dial(ctx, network, address)
		},
	}}
}

func (c *Client) Call(ctx context.Context, method, path string, body any) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://hark"+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.send(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

func (c *Client) send(req *http.Request) (*http.Response, error) {
	if c.label != "" {
		req.Header.Set("Hark-Client", c.label)
	}
	if c.sessionToken != "" {
		req.Header.Set("Hark-Session-Token", c.sessionToken)
	}
	if c.window != "" {
		req.Header.Set("Hark-Window", c.window)
	}
	if c.schedule != "" {
		req.Header.Set("Hark-Schedule", c.schedule)
	}
	if c.tcp && c.serverToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.serverToken)
	}
	resp, err := c.http.Do(req)
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return nil, fmt.Errorf("no hark server at %s (start one with: hark server run)", c.server)
	}
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		var failure struct {
			Error string `json:"error"`
		}
		if err := json.UnmarshalRead(resp.Body, &failure); err != nil || failure.Error == "" {
			return nil, &StatusError{resp.StatusCode, "server answered " + resp.Status}
		}
		return nil, &StatusError{resp.StatusCode, failure.Error}
	}
	return resp, nil
}

type StatusError struct {
	Code    int
	Message string
}

func (e *StatusError) Error() string { return e.Message }

type Frame struct {
	ID    string
	Event string
	Data  string
}

func (c *Client) Stream(ctx context.Context, path string, frame func(Frame) error) error {
	resp, err := c.open(ctx, path, 0)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return readFrames(resp.Body, func(string) {}, frame)
}

func (c *Client) open(ctx context.Context, path string, after int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://hark"+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if after > 0 {
		req.Header.Set("Last-Event-ID", strconv.FormatInt(after, 10))
	}
	return c.send(req)
}

func readFrames(r io.Reader, active func(line string), frame func(Frame) error) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(nil, 64<<20)
	var current Frame
	var data []string
	for scanner.Scan() {
		line := scanner.Text()
		active(line)
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch {
		case line == "":
			if data != nil {
				current.Data = strings.Join(data, "\n")
				if current.Event == "error" {
					return streamError(current.Data)
				}
				if err := frame(current); err != nil {
					return err
				}
			}
			current, data = Frame{}, nil
		case field == "id":
			current.ID = value
		case field == "event":
			current.Event = value
		case field == "data":
			data = append(data, value)
		}
	}
	return scanner.Err()
}

func streamError(data string) error {
	var failure struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(data), &failure); err != nil || failure.Error == "" {
		return fmt.Errorf("the server ended the stream with an error: %s", data)
	}
	return errors.New(failure.Error)
}
