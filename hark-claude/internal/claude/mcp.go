package claude

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strings"

	"github.com/david/hark/hark-runner/protocol"
)

type toolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema jsontext.Value `json:"inputSchema"`
	Annotations struct {
		ReadOnlyHint bool `json:"readOnlyHint"`
	} `json:"annotations"`
	Meta struct {
		AlwaysLoad         bool  `json:"anthropic/alwaysLoad"`
		MaxResultSizeChars int64 `json:"anthropic/maxResultSizeChars"`
	} `json:"_meta"`
}

const inputSchema = `{"type":"object","additionalProperties":false,"required":["command","description"],"properties":{"command":{"type":"string"},"description":{"type":"string","description":"What the command does, in a few words, in the imperative. For rg \"some string\" src: Search for \"some string\""},"env":{"type":"object","additionalProperties":{"type":"string"}},"stdin":{"type":"string"}}}`

// tool is marshalled once, so every process gets the same bytes. readOnlyHint false makes claude run calls one at a time;
// alwaysLoad keeps it out of tool search; the size limit is above the largest result hark's own limit allows.
func tool(resultLimit int64) jsontext.Value {
	t := toolDefinition{
		Name:        "bash",
		Description: "Run a shell command with bash. The result is {exitCode, stdout, stderr}.",
		InputSchema: jsontext.Value(inputSchema),
	}
	t.Meta.AlwaysLoad = true
	t.Meta.MaxResultSizeChars = resultLimit
	data, err := json.Marshal(t)
	if err != nil {
		panic(err)
	}
	return data
}

type rpcMessage struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      jsontext.Value `json:"id,omitzero"`
	Method  string         `json:"method"`
	Params  jsontext.Value `json:"params,omitzero"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      jsontext.Value `json:"id"`
	Result  any            `json:"result,omitzero"`
	Error   *rpcError      `json:"error,omitzero"`
}

type toolResult struct {
	Content []textBlock `json:"content"`
	IsError bool        `json:"isError"`
}

func (s *session) controlRequest(p *proc, raw []byte, t *turn) {
	var request struct {
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype    string         `json:"subtype"`
			ServerName string         `json:"server_name"`
			Message    jsontext.Value `json:"message"`
		} `json:"request"`
	}
	if err := json.Unmarshal(raw, &request); err != nil {
		return
	}
	if request.Request.Subtype != "mcp_message" || request.Request.ServerName != "hark" {
		p.write(controlError(request.RequestID, "hark does not handle "+request.Request.Subtype+" "+request.Request.ServerName))
		return
	}
	var message rpcMessage
	if err := json.Unmarshal(request.Request.Message, &message); err != nil {
		p.write(controlError(request.RequestID, "hark could not read the MCP message: "+err.Error()))
		return
	}
	if t != nil && message.Method == "tools/call" {
		reached := make(chan struct{})
		t.inbox.push(line{barrier: reached})
		select {
		case <-reached:
		case <-t.done:
		}
	}
	response := s.mcp(p, request.RequestID, message)
	p.write(map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "success", "request_id": request.RequestID, "response": map[string]any{"mcp_response": response},
	}})
}

func (s *session) mcp(p *proc, requestID string, message rpcMessage) rpcResponse {
	if len(message.ID) == 0 {
		if message.Method == "notifications/cancelled" {
			var params struct {
				RequestID jsontext.Value `json:"requestId"`
			}
			json.Unmarshal(message.Params, &params)
			s.cancelCall(string(params.RequestID), "")
		}
		return rpcResponse{JSONRPC: "2.0", ID: jsontext.Value("0"), Result: struct{}{}}
	}
	response := rpcResponse{JSONRPC: "2.0", ID: message.ID}
	switch message.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(message.Params, &params)
		response.Result = map[string]any{
			"protocolVersion": params.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "hark", "version": "1"},
		}
	case "ping":
		response.Result = struct{}{}
	case "tools/list":
		response.Result = map[string]any{"tools": []jsontext.Value{s.rt.tool}}
	case "tools/call":
		response.Result = s.call(p, requestID, string(message.ID), message.Params)
	default:
		response.Error = &rpcError{Code: -32601, Message: "hark does not handle " + message.Method}
	}
	return response
}

func (s *session) call(p *proc, requestID, rpcID string, raw jsontext.Value) toolResult {
	var params struct {
		Name      string         `json:"name"`
		Arguments jsontext.Value `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return failed("hark could not read the call: " + err.Error())
	}
	if params.Name != "bash" {
		return failed("hark has no tool " + params.Name + "; its only tool is bash")
	}
	call, err := bashInput(params.Arguments)
	if err != nil {
		return failed("invalid bash input: " + err.Error())
	}
	ctx, done, ok := s.startCall(p, requestID, rpcID)
	if !ok {
		return failed("bash was called while its turn was ending or claude was stopping")
	}
	defer done()
	result, err := s.host.Bash(ctx, call)
	if err != nil {
		return failed("hark could not run bash: " + err.Error())
	}
	text, err := json.Marshal(struct {
		ExitCode int    `json:"exitCode"`
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
	}{result.ExitCode, result.Stdout, result.Stderr})
	if err != nil {
		return failed(err.Error())
	}
	return toolResult{Content: []textBlock{{"text", string(text)}}}
}

func bashInput(raw jsontext.Value) (protocol.BashCall, error) {
	var call protocol.BashCall
	if len(raw) == 0 {
		return call, errors.New("no arguments")
	}
	if err := json.UnmarshalRead(bytes.NewReader(raw), &call, json.RejectUnknownMembers(true)); err != nil {
		return call, err
	}
	if strings.TrimSpace(call.Command) == "" {
		return call, errors.New("command is blank")
	}
	if strings.TrimSpace(call.Description) == "" {
		return call, errors.New("description is blank")
	}
	return call, nil
}

func failed(message string) toolResult {
	return toolResult{Content: []textBlock{{"text", message}}, IsError: true}
}

// inflight is the bash calls running for claude. A turn waits for them before it ends, so no result is lost.
type inflight struct {
	cancels map[string]context.CancelFunc
	n       int
	idle    chan struct{}
}

// startCall counts a call, unless its claude is gone or no turn is open: a turn's end checks the count under the same
// lock, so a call it didn't count never runs.
func (s *session) startCall(p *proc, requestID, rpcID string) (context.Context, func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proc != p || p.exited() || s.turn == nil {
		return nil, nil, false
	}
	if s.calls.cancels == nil {
		s.calls.cancels = map[string]context.CancelFunc{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	keys := []string{"request:" + requestID, "rpc:" + rpcID}
	for _, key := range keys {
		s.calls.cancels[key] = cancel
	}
	if s.calls.n == 0 {
		s.calls.idle = make(chan struct{})
	}
	s.calls.n++
	return ctx, func() {
		cancel()
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, key := range keys {
			delete(s.calls.cancels, key)
		}
		if s.calls.n--; s.calls.n == 0 {
			close(s.calls.idle)
		}
	}, true
}

func (s *session) cancelCall(rpcID, requestID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cancel := s.calls.cancels["rpc:"+rpcID]; rpcID != "" && cancel != nil {
		cancel()
	}
	if cancel := s.calls.cancels["request:"+requestID]; requestID != "" && cancel != nil {
		cancel()
	}
}

func (s *session) cancelRequest(raw []byte) {
	var request struct {
		RequestID string `json:"request_id"`
	}
	if json.Unmarshal(raw, &request) == nil {
		s.cancelCall("", request.RequestID)
	}
}

func (s *session) waitCalls(stop bool) {
	s.mu.Lock()
	if stop {
		for _, cancel := range s.calls.cancels {
			cancel()
		}
	}
	idle := s.calls.idle
	n := s.calls.n
	s.mu.Unlock()
	if n > 0 {
		<-idle
	}
}
