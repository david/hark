// Package claudetest is a fake claude for tests. It replays lines a real claude wrote, from $FAKE_CLAUDE_DIR/script.jsonl,
// and records what each process received under $FAKE_CLAUDE_DIR/log/<n>. A session's transcript keeps every prompt it
// got and every reply, so a copy's shows what the copy contains. With $FAKE_CLAUDE_SAVE_LATE it saves the replies only as
// it exits. When two processes are on one session at once, which claude can't have, it says so in $FAKE_CLAUDE_DIR/shared.
package claudetest

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"uuid"
)

var loggedEnv = []string{
	"CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_DISABLE_CLAUDE_MDS", "CLAUDE_CODE_DISABLE_AUTO_MEMORY", "ENABLE_TOOL_SEARCH",
	"CLAUDE_CODE_DISABLE_ADVISOR_TOOL", "CLAUDE_CODE_ENABLE_AWAY_SUMMARY", "MAX_MCP_OUTPUT_TOKENS", "CLAUDE_CONFIG_DIR",
	"CLAUDE_CODE_SIMPLE", "CLAUDE_CODE_EFFORT_LEVEL", "MCP_TOOL_TIMEOUT", "DISABLE_AUTO_COMPACT", "DISABLE_COMPACT",
	"HARK_SESSION_ID", "HARK_SERVER", "HARK_SESSION_TOKEN", "HARK_SERVER_TOKEN",
	"PATH", "CREDENTIALS_DIRECTORY",
}

func Main() {
	os.Exit(Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

type fake struct {
	dir, log   string
	sessionID  string
	transcript string
	unsaved    [][]byte
	totals     totals
	stdout     io.Writer
	stderr     io.Writer
	wmu        sync.Mutex

	mu      sync.Mutex
	next    int
	waiting map[string]chan []byte

	users      chan []byte
	initialize chan []byte
	interrupts chan struct{}
	eof        chan struct{}
}

func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	dir := os.Getenv("FAKE_CLAUDE_DIR")
	if dir == "" {
		fmt.Fprintln(stderr, "fake claude: FAKE_CLAUDE_DIR is not set")
		return 2
	}
	f := &fake{
		dir:        dir,
		stdout:     stdout,
		stderr:     stderr,
		waiting:    map[string]chan []byte{},
		users:      make(chan []byte, 16),
		initialize: make(chan []byte, 1),
		interrupts: make(chan struct{}, 1),
		eof:        make(chan struct{}),
	}
	if err := f.startLog(args); err != nil {
		fmt.Fprintln(stderr, "fake claude:", err)
		return 2
	}
	var resumed string
	fork := false
	for i, arg := range args {
		switch {
		case arg == "--fork-session":
			fork = true
		case arg == "--session-id" && i+1 < len(args):
			f.sessionID = args[i+1]
		case arg == "--resume" && i+1 < len(args):
			resumed = args[i+1]
		}
	}
	projects := filepath.Join(configDir(dir), "projects", "w")
	if resumed != "" {
		if !fork {
			f.sessionID = resumed
		} else if f.sessionID == "" {
			f.sessionID = uuid.NewV4().String()
		}
		sessionID, transcript := resumed, filepath.Join(projects, resumed+".jsonl")
		if info, err := os.Stat(transcript); err != nil || info.Size() == 0 || os.Getenv("FAKE_CLAUDE_REFUSE_RESUME") != "" {
			message := "No conversation found with session ID: " + sessionID
			f.emit([]byte(`{"type":"result","subtype":"error_during_execution","duration_ms":0,"duration_api_ms":0,"is_error":true,"num_turns":0,"stop_reason":null,"session_id":"` + sessionID + `","total_cost_usd":0,"usage":{"input_tokens":0,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":0},"modelUsage":{},"permission_denials":[],"uuid":"00000000-0000-4000-8000-000000000000","errors":["` + message + `"],"result_index":0}`))
			fmt.Fprintln(stderr, message)
			return 1
		}
		f.loadTotals(filepath.Join(projects, resumed+".totals"))
		if fork {
			data, _ := os.ReadFile(transcript)
			os.WriteFile(filepath.Join(projects, f.sessionID+".jsonl"), data, 0o600)
			f.totals.Forked = true
		}
	} else if f.sessionID != "" {
		os.MkdirAll(projects, 0o700)
		os.WriteFile(filepath.Join(projects, f.sessionID+".jsonl"), []byte("{}\n"), 0o600)
	}
	f.transcript = filepath.Join(projects, f.sessionID+".jsonl")
	if held, err := os.OpenFile(f.transcript+".lock", os.O_CREATE|os.O_RDWR|syscall.O_CLOEXEC, 0o600); err == nil {
		defer held.Close()
		if syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			os.WriteFile(filepath.Join(dir, "shared"), []byte(f.sessionID+"\n"), 0o600)
		}
	}
	defer func() { f.keep(f.unsaved...) }()
	defer f.saveTotals(filepath.Join(projects, f.sessionID+".totals"))
	go f.read(stdin)
	var request []byte
	select {
	case request = <-f.initialize:
	case <-f.eof:
		return 0
	}
	if wait := os.Getenv("FAKE_CLAUDE_START_AFTER"); wait != "" {
		for {
			if _, err := os.Stat(wait); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if err := f.answerInitialize(request); err != nil {
		fmt.Fprintln(stderr, "fake claude:", err)
		return 2
	}
	for {
		select {
		case raw := <-f.users:
			f.keep(raw)
			if compact, runs := compactCommand(raw); compact && !runs {
				f.out([]byte(notACommand))
				continue
			}
			if code, exit := f.replayNext(); exit {
				return code
			}
		case <-f.eof:
			return 0
		}
	}
}

// keep adds lines to the session's transcript, unless a test removed that.
func (f *fake) keep(lines ...[]byte) {
	file, err := os.OpenFile(f.transcript, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	for _, line := range lines {
		file.Write(append(bytes.Clone(line), '\n'))
	}
}

// totals are a session's running cost and API time. Claude saves them as it exits, and a fork starts from the ones its
// original last saved, so from zero while the original never exited.
type totals struct {
	CostUSD float64 `json:"costUsd"`
	APIMs   float64 `json:"apiMs"`
	Forked  bool    `json:"forked"`
}

func (f *fake) loadTotals(path string) {
	if data, err := os.ReadFile(path); err == nil {
		json.Unmarshal(data, &f.totals)
	}
}

func (f *fake) saveTotals(path string) {
	data, _ := json.Marshal(f.totals)
	os.WriteFile(path, data, 0o600)
}

// counted keeps the totals of a session's results. A recorded result has the totals of the session it was recorded in,
// so in a fork they are replaced by the fork's own; the result of /compact gives no API time, which the next one adds.
func (f *fake) counted(line []byte) []byte {
	var result map[string]any
	if json.Unmarshal(line, &result) != nil || result["type"] != "result" {
		return line
	}
	number := func(value any) float64 { n, _ := value.(float64); return n }
	if !f.totals.Forked {
		f.totals.CostUSD, f.totals.APIMs = number(result["total_cost_usd"]), number(result["duration_api_ms"])
		return line
	}
	models, _ := result["model_usage_since_last_result"].(map[string]any)
	for _, m := range models {
		model, _ := m.(map[string]any)
		f.totals.CostUSD += number(model["costUSD"])
	}
	f.totals.APIMs += number(result["duration_ms"])
	result["total_cost_usd"] = f.totals.CostUSD
	if result["local_command"] == nil {
		result["duration_api_ms"] = f.totals.APIMs
	}
	out, err := json.Marshal(result, json.Deterministic(true))
	if err != nil {
		return line
	}
	return out
}

// compactCommand says whether a user line is /compact, and whether claude runs it: only when it is marked as not
// composed by a client. Otherwise the model gets it as text, which needs no turn of the script.
func compactCommand(raw []byte) (compact, runs bool) {
	var user struct {
		Message struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"message"`
		ClientComposed *bool `json:"client_composed"`
	}
	if json.Unmarshal(raw, &user) != nil || len(user.Message.Content) != 1 || user.Message.Content[0].Text != "/compact" {
		return false, false
	}
	return true, user.ClientComposed != nil && !*user.ClientComposed
}

const notACommand = `{"type":"result","subtype":"success","is_error":false,"duration_ms":1413,"duration_api_ms":1386,"num_turns":1,"result":"I can't run /compact from here.","stop_reason":"end_turn","session_id":"","total_cost_usd":0.00041076,"usage":{"input_tokens":4,"cache_creation_input_tokens":140,"cache_read_input_tokens":31386,"output_tokens":137},"modelUsage":{},"permission_denials":[]}`

func configDir(dir string) string {
	if config := os.Getenv("CLAUDE_CONFIG_DIR"); config != "" {
		return config
	}
	return filepath.Join(dir, "claude-config")
}

func (f *fake) startLog(args []string) error {
	for n := 1; ; n++ {
		f.log = filepath.Join(f.dir, "log", strconv.Itoa(n))
		err := os.MkdirAll(filepath.Dir(f.log), 0o700)
		if err == nil {
			err = os.Mkdir(f.log, 0o700)
		}
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		break
	}
	// Of the rest only the names are logged and one sum of it all, as a developer's environment may hold secrets.
	var env, names []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		names = append(names, name)
	}
	slices.Sort(names)
	entries := slices.Sorted(slices.Values(os.Environ()))
	for _, name := range loggedEnv {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	slices.Sort(env)
	return errors.Join(
		os.WriteFile(filepath.Join(f.log, "argv"), []byte(strings.Join(args, "\n")+"\n"), 0o600),
		os.WriteFile(filepath.Join(f.log, "env"), []byte(strings.Join(env, "\n")+"\n"), 0o600),
		os.WriteFile(filepath.Join(f.log, "env-sum"), fmt.Appendf(nil, "%x\n", sha256.Sum256([]byte(strings.Join(entries, "\x00")))), 0o600),
		os.WriteFile(filepath.Join(f.log, "env-names"), []byte(strings.Join(names, "\n")+"\n"), 0o600),
		os.WriteFile(filepath.Join(f.log, "pid"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600),
	)
}

type incoming struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Request   struct {
		Subtype string `json:"subtype"`
	} `json:"request"`
	Response struct {
		RequestID string `json:"request_id"`
	} `json:"response"`
}

func (f *fake) read(stdin io.Reader) {
	defer close(f.eof)
	log, _ := os.OpenFile(filepath.Join(f.log, "stdin.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	defer log.Close()
	reader := bufio.NewReader(stdin)
	for {
		raw, err := reader.ReadBytes('\n')
		if raw = bytes.TrimSpace(raw); len(raw) > 0 {
			log.Write(append(bytes.Clone(raw), '\n'))
			f.received(raw)
		}
		if err != nil {
			return
		}
	}
}

func (f *fake) received(raw []byte) {
	var in incoming
	if json.Unmarshal(raw, &in) != nil {
		return
	}
	switch {
	case in.Type == "control_request" && in.Request.Subtype == "initialize":
		f.initialize <- raw
	case in.Type == "control_request" && in.Request.Subtype == "interrupt":
		f.emit([]byte(`{"type":"control_response","response":{"subtype":"success","request_id":"` + in.RequestID + `","response":{"still_queued":[]}}}`))
		select {
		case f.interrupts <- struct{}{}:
		default:
		}
	case in.Type == "control_response":
		f.mu.Lock()
		waiter := f.waiting[in.Response.RequestID]
		delete(f.waiting, in.Response.RequestID)
		f.mu.Unlock()
		if waiter != nil {
			waiter <- raw
		}
	case in.Type == "user":
		f.users <- raw
	}
}

func (f *fake) emit(line []byte) {
	f.wmu.Lock()
	defer f.wmu.Unlock()
	f.stdout.Write(append(bytes.Clone(line), '\n'))
}

func (f *fake) call(request string, interruptible bool) []byte {
	f.mu.Lock()
	f.next++
	id := fmt.Sprintf("fake-%d", f.next)
	reply := make(chan []byte, 1)
	f.waiting[id] = reply
	f.mu.Unlock()
	f.emit([]byte(`{"type":"control_request","request_id":"` + id + `","request":` + request + `}`))
	interrupts := f.interrupts
	if !interruptible {
		interrupts = nil
	}
	select {
	case raw := <-reply:
		return raw
	case <-interrupts:
		return nil
	case <-f.eof:
		return nil
	}
}

func (f *fake) answerInitialize(raw []byte) error {
	var request struct {
		RequestID string `json:"request_id"`
		Request   struct {
			SystemPrompt       []string       `json:"systemPrompt"`
			AppendSystemPrompt string         `json:"appendSystemPrompt"`
			SDKMcpServers      []string       `json:"sdkMcpServers"`
			Rest               jsontext.Value `json:",unknown"`
		} `json:"request"`
	}
	if err := json.Unmarshal(raw, &request); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(f.log, "initialize.json"), raw, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(f.log, "system-prompt"), []byte(strings.Join(request.Request.SystemPrompt, "\n")+request.Request.AppendSystemPrompt), 0o600); err != nil {
		return err
	}
	version := os.Getenv("FAKE_CLAUDE_VERSION")
	if version == "" {
		version = "2.1.332"
	}
	versionMember := `,"claude_code_version":"` + version + `"`
	if version == "none" {
		versionMember = ""
	}
	f.emit([]byte(`{"type":"control_response","response":{"subtype":"success","request_id":"` + request.RequestID + `","response":{"commands":[],"agents":[],"output_style":"default","available_output_styles":[],"models":[],"account":{}` + versionMember + `}}}`))
	if !slices.Contains(request.Request.SDKMcpServers, "hark") {
		return nil
	}
	return f.handshake()
}

func (f *fake) handshake() error {
	if f.call(`{"subtype":"mcp_message","server_name":"hark","message":{"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"claude-code","version":"2.1.332"}},"jsonrpc":"2.0","id":0}}`, false) == nil {
		return errors.New("no answer to the MCP initialize")
	}
	if f.call(`{"subtype":"mcp_message","server_name":"hark","message":{"jsonrpc":"2.0","method":"notifications/initialized"}}`, false) == nil {
		return errors.New("no answer to notifications/initialized")
	}
	raw := f.call(`{"subtype":"mcp_message","server_name":"hark","message":{"method":"tools/list","jsonrpc":"2.0","id":1}}`, false)
	var reply struct {
		Response struct {
			Response struct {
				MCP struct {
					Result struct {
						Tools jsontext.Value `json:"tools"`
					} `json:"result"`
				} `json:"mcp_response"`
			} `json:"response"`
		} `json:"response"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return fmt.Errorf("the tools/list answer: %w", err)
	}
	return os.WriteFile(filepath.Join(f.log, "tools.json"), reply.Response.Response.MCP.Result.Tools, 0o600)
}

var sessionMember = regexp.MustCompile(`"session_id":"[^"]*"`)

func (f *fake) out(line []byte) {
	switch {
	case !bytes.HasPrefix(line, []byte(`{"type":"assistant"`)):
	case os.Getenv("FAKE_CLAUDE_SAVE_LATE") != "":
		f.unsaved = append(f.unsaved, line)
	default:
		f.keep(line)
	}
	f.emit(sessionMember.ReplaceAll(f.counted(line), []byte(`"session_id":"`+f.sessionID+`"`)))
}

func (f *fake) replayNext() (int, bool) {
	script, err := os.ReadFile(filepath.Join(f.dir, "script.jsonl"))
	if err != nil {
		fmt.Fprintln(f.stderr, "fake claude:", err)
		return 2, true
	}
	blocks, err := parse(script)
	if err != nil {
		fmt.Fprintln(f.stderr, "fake claude: script.jsonl:", err)
		return 2, true
	}
	cursorFile := filepath.Join(f.dir, "cursor")
	data, _ := os.ReadFile(cursorFile)
	n, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	os.WriteFile(cursorFile, []byte(strconv.Itoa(n+1)), 0o600)
	if n >= len(blocks) {
		f.out([]byte(`{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["fake claude: the script has no block ` + strconv.Itoa(n+1) + `"],"stop_reason":null,"session_id":"","total_cost_usd":0}`))
		return 0, false
	}
	return f.replay(blocks[n])
}

func (f *fake) interrupted() bool {
	select {
	case <-f.interrupts:
		return true
	default:
		return false
	}
}

func (f *fake) replay(b block) (int, bool) {
	var pace time.Duration
	exitAfter, exitCode := -1, 0
	var toolResult jsontext.Value
	for _, e := range b.lines {
		if !b.ignoreInterrupt && f.interrupted() {
			return f.replayTail(b, nil)
		}
		switch e.directive {
		case "sleep":
			pace = e.duration
			continue
		case "exit":
			exitAfter, exitCode = e.count, e.code
			continue
		case "stderr":
			f.stderr.Write(e.raw)
			continue
		case "wait-for":
			for {
				if _, err := os.Stat(e.file); err == nil {
					break
				}
				select {
				case <-f.eof:
					return 0, true
				case <-time.After(10 * time.Millisecond):
				}
			}
			continue
		case "wait-interrupt":
			select {
			case <-f.interrupts:
				if !b.ignoreInterrupt {
					return f.replayTail(b, nil)
				}
				<-f.eof
				return 0, true
			case <-f.eof:
				return 0, true
			}
		}
		var in struct {
			Type    string `json:"type"`
			Request struct {
				Subtype string `json:"subtype"`
				Message struct {
					Method string         `json:"method"`
					ID     jsontext.Value `json:"id"`
					Params jsontext.Value `json:"params"`
				} `json:"message"`
			} `json:"request"`
		}
		json.Unmarshal(e.raw, &in)
		line := e.raw
		switch {
		case in.Type == "control_request" && in.Request.Subtype == "mcp_message":
			if in.Request.Message.Method != "tools/call" {
				continue
			}
			request := `{"subtype":"mcp_message","server_name":"hark","message":{"method":"tools/call","params":` + string(in.Request.Message.Params) + `,"jsonrpc":"2.0","id":` + string(in.Request.Message.ID) + `}}`
			raw := f.call(request, !b.ignoreInterrupt)
			if raw == nil {
				return f.replayTail(b, in.Request.Message.ID)
			}
			toolResult = mcpContent(raw)
			continue
		case in.Type == "user" && toolResult != nil:
			line = withToolResult(line, toolResult)
			toolResult = nil
		}
		f.out(line)
		if exitAfter > 0 {
			if exitAfter--; exitAfter == 0 {
				fmt.Fprintf(f.stderr, "fake claude: exiting with status %d as the script says\n", exitCode)
				return exitCode, true
			}
		}
		if pace > 0 {
			time.Sleep(pace)
		}
	}
	return 0, false
}

// replayTail is what claude writes after an interrupt: it cancels an outstanding tool call, then ends the turn.
func (f *fake) replayTail(b block, call jsontext.Value) (int, bool) {
	if call != nil {
		f.call(`{"subtype":"mcp_message","server_name":"hark","message":{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":`+string(call)+`,"reason":"AbortError: remote-cancel"}}}`, false)
	}
	tail := b.tail
	if tail == nil {
		tail = []entry{{raw: []byte(`{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["[ede_diagnostic] result_type=user last_content_type=n/a stop_reason=null"],"stop_reason":null,"terminal_reason":"aborted_streaming","session_id":"","total_cost_usd":0,"duration_api_ms":0}`)}}
	}
	for _, e := range tail {
		if e.raw != nil {
			f.out(e.raw)
		}
	}
	return 0, false
}

func mcpContent(raw []byte) jsontext.Value {
	var reply struct {
		Response struct {
			Response struct {
				MCP struct {
					Result struct {
						Content jsontext.Value `json:"content"`
					} `json:"result"`
					Error jsontext.Value `json:"error"`
				} `json:"mcp_response"`
			} `json:"response"`
			Error string `json:"error"`
		} `json:"response"`
	}
	json.Unmarshal(raw, &reply)
	if content := reply.Response.Response.MCP.Result.Content; len(content) > 0 {
		return content
	}
	text, _ := json.Marshal(string(reply.Response.Response.MCP.Error) + reply.Response.Error)
	return jsontext.Value(`[{"type":"text","text":` + string(text) + `}]`)
}

func withToolResult(line []byte, content jsontext.Value) []byte {
	var message map[string]any
	if json.Unmarshal(line, &message) != nil {
		return line
	}
	var decoded any
	json.Unmarshal(content, &decoded)
	if inner, ok := message["message"].(map[string]any); ok {
		if blocks, ok := inner["content"].([]any); ok && len(blocks) > 0 {
			if block, ok := blocks[0].(map[string]any); ok && block["type"] == "tool_result" {
				block["content"] = decoded
			}
		}
	}
	delete(message, "tool_use_result")
	out, err := json.Marshal(message, json.Deterministic(true))
	if err != nil {
		return line
	}
	return out
}
