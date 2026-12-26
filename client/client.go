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
	for began := time.Now(); ; {
		resp, err := c.request(ctx, method, path, body)
		if err != nil {
			return nil, err
		}
		answer, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err == nil || !c.goesOn(method, began) {
			return answer, err
		}
		if err := c.pause(ctx, minPause); err != nil {
			return nil, err
		}
	}
}

func (c *Client) request(ctx context.Context, method, path string, body any) (*http.Response, error) {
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
	return c.send(req)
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
	resp, err := c.do(req)
	if unreached(err) && c.sessionToken != "" {
		return nil, fmt.Errorf("no hark server at %s: none came back within %d seconds, and starting one is up to the user", c.server, int(sessionPatience.Seconds()))
	}
	if unreached(err) {
		return nil, fmt.Errorf("no hark server at %s (start one with: hark server run)", c.server)
	}
	if err != nil && req.Method != http.MethodGet && req.Context().Err() == nil {
		return nil, fmt.Errorf("the connection to the hark server broke, so this may have been done or not; look before you try again: %w", err)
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

// sessionPatience is how long an agent's command waits for a server: its turn goes on while that restarts.
const sessionPatience = time.Minute

const minPause = 20 * time.Millisecond

// goesOn says whether a request whose connection broke is made again: in a session, if it only reads.
func (c *Client) goesOn(method string, began time.Time) bool {
	return c.sessionToken != "" && method == http.MethodGet && time.Since(began) < sessionPatience
}

// do sends the request, in a session again and again while there is no server to get it.
func (c *Client) do(req *http.Request) (*http.Response, error) {
	began, delay := time.Now(), minPause
	for {
		resp, err := c.http.Do(req)
		again := c.goesOn(req.Method, began) || c.sessionToken != "" && unreached(err) && time.Since(began) < sessionPatience
		if err == nil || !again {
			return resp, err
		}
		if err := c.pause(req.Context(), delay); err != nil {
			return nil, err
		}
		delay = min(2*delay, time.Second)
		if req.GetBody != nil {
			if req.Body, err = req.GetBody(); err != nil {
				return nil, err
			}
		}
	}
}

func unreached(err error) bool {
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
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
	last := int64(0)
	for began := time.Now(); ; {
		resp, err := c.open(ctx, path, last)
		if err != nil {
			return err
		}
		body := &broken{r: resp.Body}
		err = readFrames(body, func(string) {}, func(f Frame) error {
			if err := frame(f); err != nil {
				return err
			}
			if id, err := strconv.ParseInt(f.ID, 10, 64); err == nil {
				last, began = id, time.Now()
			}
			return nil
		})
		resp.Body.Close()
		if err == nil || err != body.err || !c.goesOn(http.MethodGet, began) {
			return err
		}
		if err := c.pause(ctx, minPause); err != nil {
			return err
		}
	}
}

// broken tells a connection that broke from what else can go wrong with a stream.
type broken struct {
	r   io.Reader
	err error
}

func (b *broken) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.err = err
	return n, err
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
