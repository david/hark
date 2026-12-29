package claudetest_test

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/david/hark/hark-claude/internal/claude/claudetest"
	"github.com/david/hark/hark-client/clienttest"
)

// TestRestartsAtRandomMomentsLoseAndDoubleNothing runs busy sessions while their server is killed and restarted, and
// compares their logs with those of the same sessions on a server that is left alone. HARK_RESTARTS is how many times to
// kill or restart it, at least, and HARK_RESTARTS_SEED the seed of the first round.
func TestRestartsAtRandomMomentsLoseAndDoubleNothing(t *testing.T) {
	want, workers, turns := 25, 2, 3
	if n := os.Getenv("HARK_RESTARTS"); n != "" {
		var err error
		if want, err = strconv.Atoi(n); err != nil {
			t.Fatal(err)
		}
		workers, turns = 4, 8
	}
	seed := rand.Uint64N(1 << 32)
	if s := os.Getenv("HARK_RESTARTS_SEED"); s != "" {
		var err error
		if seed, err = strconv.ParseUint(s, 10, 64); err != nil {
			t.Fatal(err)
		}
	}
	for total := (hits{}); total.killed+total.restarted < want && !t.Failed(); seed++ {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			p := newPlan(seed, workers, turns)
			alone, _ := p.run(t, false)
			if t.Failed() {
				return
			}
			disturbed, got := p.run(t, true)
			total.killed += got.killed
			total.restarted += got.restarted
			t.Logf("%d kills, %d restarts; in all %d and %d", got.killed, got.restarted, total.killed, total.restarted)
			if disturbed == nil {
				return
			}
			for name, want := range alone {
				if got := disturbed[name]; !slices.Equal(got, want) {
					t.Errorf("the log of %s differs\n%s", name, firstDifference(got, want))
				}
			}
		})
	}
}

type hits struct{ killed, restarted int }

func firstDifference(got, want []string) string {
	i := 0
	for i < len(got) && i < len(want) && got[i] == want[i] {
		i++
	}
	part := func(lines []string) string {
		return strings.Join(lines[min(max(0, i-3), len(lines)):min(i+4, len(lines))], "\n    ")
	}
	return fmt.Sprintf("got\n    %s\nwant\n    %s", part(got), part(want))
}

// plan is what the sessions do. Each command appends its tool call's ID and its own key to the file trace, so that one that
// runs twice shows.
type plan struct {
	seed  uint64
	names []string
	turns int
	// script is a scripted session's script, or the fake claude's.
	script map[string]string
	// hangs has the key of the command that each session's interrupted turn hangs in.
	hangs map[string]string
	keys  []string
}

const mailbox, onClaude = "mailbox", "claude"

// hang is longer than any test, so what ends it is never the time.
const hang = "sleep 1d"

func newPlan(seed uint64, workers, turns int) *plan {
	r := rand.New(rand.NewPCG(seed, 0))
	p := &plan{seed: seed, turns: turns, script: map[string]string{}, hangs: map[string]string{}}
	for i := range workers {
		name := fmt.Sprintf("worker%d", i+1)
		p.names = append(p.names, name)
		hangs := r.IntN(turns)
		var script []string
		for turn := range turns {
			key := func(n int) string { return fmt.Sprintf("%s-turn%d-%d", name, turn+1, n) }
			var steps []string
			for n := range 2 + r.IntN(3) {
				switch r.IntN(3) {
				case 0:
					steps = append(steps, "stream "+strings.Repeat(key(n)+" ", 10+r.IntN(40)))
				case 1:
					steps = append(steps, "bash "+encode(p.call(r, key(n))))
				case 2:
					var calls []bashCall
					for c := range 2 + r.IntN(3) {
						calls = append(calls, p.call(r, fmt.Sprintf("%s-%d", key(n), c)))
					}
					steps = append(steps, "bash "+encode(calls))
				}
			}
			if turn == hangs {
				p.hangs[name] = key(9)
				steps = append(steps, "bash "+encode(p.traced(key(9), hang+"; echo never")), "reply never")
			}
			script = append(script, strings.Join(append(steps, "reply end of "+key(0)), "\n"))
		}
		p.script[name] = strings.Join(script, "\n---\n")
	}

	recorded, err := claudetest.Fixture("echo")
	if err != nil {
		panic(err)
	}
	p.names = append(p.names, onClaude)
	hangs := r.IntN(turns)
	for turn := range turns {
		key := fmt.Sprintf("claude-turn%d", turn+1)
		call := p.call(r, key)
		if turn == hangs {
			p.hangs[onClaude] = key
			p.keys = slices.DeleteFunc(p.keys, func(k string) bool { return k == key })
			call = p.traced(key, hang+"; echo never")
		}
		command := encode(call.Command)
		p.script[onClaude] += "# sleep 2ms\n" + strings.ReplaceAll(string(recorded), `"command":"echo hi"`, `"command":`+command)
	}
	return p
}

type bashCall struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

func encode(v any) string {
	data, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		panic(err)
	}
	return string(data)
}

func (p *plan) traced(key, command string) bashCall {
	p.keys = append(p.keys, key)
	return bashCall{fmt.Sprintf(`echo "$HARK_TOOL_CALL_ID %s" >> "$WORK/trace"; %s`, key, command), "Run " + key}
}

func (p *plan) call(r *rand.Rand, key string) bashCall {
	pause := fmt.Sprintf("sleep 0.%03d; ", r.IntN(400))
	switch r.IntN(5) {
	case 0:
		return p.traced(key, pause+`hark message send --session $(cat "$WORK/mailbox") `+key+` > /dev/null 2>&1 && echo sent || echo unsure`)
	case 1:
		return p.traced(key, pause+`hark events $HARK_SESSION_ID --type tool-call-requested | grep -c $HARK_TOOL_CALL_ID`)
	case 2:
		return p.traced(key, hang+` > /dev/null 2>&1 & `+pause+`echo started`)
	}
	return p.traced(key, pause+"echo done; echo failed >&2; exit 3")
}

// round is one run of a plan.
type round struct {
	*plan
	t    *testing.T
	dir  string
	env  []string
	db   *clienttest.Server
	hits hits
}

func (p *plan) run(t *testing.T, disturb bool) (map[string][]string, hits) {
	// Not t.TempDir, whose path may be too long for a socket.
	dir, err := os.MkdirTemp("", "hark-restarts-")
	if err != nil {
		t.Fatal(err)
	}
	bin := clienttest.Bin(t)
	r := &round{plan: p, t: t, dir: dir, env: []string{
		"PATH=" + clienttest.Path(bin),
		// Built with -race, a program sleeps a second as it exits.
		"GORACE=atexit_sleep_ms=0",
		"HOME=" + dir,
		"TMPDIR=" + os.TempDir(),
		"WORK=" + dir,
		"HARK_SERVER=" + filepath.Join(dir, "hark.sock"),
		"FAKE_CLAUDE_DIR=" + filepath.Join(dir, "fake-claude"),
		"CLAUDE_CONFIG_DIR=" + filepath.Join(dir, "claude-config"),
	}}
	if err := os.Mkdir(filepath.Join(dir, "fake-claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	r.write("fake-claude/script.jsonl", p.script[onClaude])
	r.write("claude.toml", fmt.Sprintf("path = %q\n", filepath.Join(bin, "claude")))
	r.write("hark.toml", "[server]\nidle-timeout = \"200ms\"\n[stream]\ntext-flush = \"20ms\"\n")
	// It only reads the database of the servers here, which are the real hark.
	if r.db, err = clienttest.Open(dir); err != nil {
		t.Fatal(err)
	}
	defer r.db.Close()
	defer func() {
		if t.Failed() {
			t.Logf("see %s\n%s", dir, r.lastWords())
		} else {
			os.RemoveAll(dir)
		}
	}()
	return r.run(disturb), r.hits
}

// lastWords tell what happened last, as the directory is lost when the test fails on another machine.
func (r *round) lastWords() string {
	cut := func(line string) string { return line[:min(len(line), 300)] }
	var words []string
	for what, query := range map[string]string{
		"runners":    `select id, session_id, pid, last_seq from runners`,
		"open turns": `select turn_id, runner_id, stopped_by from open_turns`,
		"events":     `select * from (select position, recorded_at, type, data from events order by position desc limit 100) order by position`,
	} {
		rows, err := r.query(clienttest.Query{SQL: query})
		words = append(words, fmt.Sprintf("the last %s: %d, error %v", what, len(rows), err))
		for _, row := range rows {
			words = append(words, cut(strings.Join(row, " ")))
		}
	}
	log := strings.Split(strings.TrimSpace(r.read("server.log")), "\n")
	words = append(words, "the end of the server's log:")
	for _, line := range log[max(0, len(log)-40):] {
		words = append(words, cut(line))
	}
	return strings.Join(words, "\n")
}

func (r *round) write(name, text string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *round) read(name string) string {
	data, _ := os.ReadFile(filepath.Join(r.dir, name))
	return string(data)
}

func (r *round) hark(args ...string) (string, error) {
	cmd := exec.Command(filepath.Join(clienttest.Bin(r.t), "hark"), args...)
	cmd.Env, cmd.Dir = r.env, r.dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		err = fmt.Errorf("hark %s: %w: %s", args[0], err, stderr.String())
	}
	return strings.TrimSpace(string(out)), err
}

func (r *round) until(what string, done func() bool) bool {
	return r.within(3*time.Minute, what, done)
}

// within tries again and again, as the server may be away. It gives up only when the log has not grown for as long as limit,
// however slow the machine is.
func (r *round) within(limit time.Duration, what string, done func() bool) bool {
	if r.t.Failed() {
		// What failed is known, and is to be told before go test's own limit.
		limit = 10 * time.Second
	}
	newest, stop := r.newest(), time.Now().Add(limit)
	for !done() {
		if time.Now().After(stop) {
			now := r.newest()
			if now == newest {
				r.t.Errorf("in vain: %s", what)
				return false
			}
			newest, stop = now, time.Now().Add(limit)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return true
}

type server struct {
	*exec.Cmd
	// exited is closed once it is gone, and err is then what it ended with.
	exited chan struct{}
	err    error
}

func (s *server) gone() bool {
	select {
	case <-s.exited:
		return true
	default:
		return false
	}
}

func (r *round) startServer() *server {
	log, err := os.OpenFile(filepath.Join(r.dir, "server.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		r.t.Fatal(err)
	}
	defer log.Close()
	cmd := exec.Command(filepath.Join(clienttest.Bin(r.t), "hark-server"), "run", "--config", filepath.Join(r.dir, "hark.toml"), "--db", filepath.Join(r.dir, "hark.db"))
	cmd.Env, cmd.Dir, cmd.Stderr = r.env, r.dir, log
	if err := cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	s := &server{Cmd: cmd, exited: make(chan struct{})}
	go func() {
		s.err = cmd.Wait()
		close(s.exited)
	}()
	return s
}

// The backup before a migration is named by the second, so a server refuses when that was undone and made again within one.
var refused = regexp.MustCompile(`(?m)^error: back up database before migrating to .*: file already exists$`)

// serve returns a server once it answers, or once one failed to start.
func (r *round) serve() *server {
	for {
		before := len(r.read("server.log"))
		s := r.startServer()
		r.until("a server", func() bool { return r.answers(s.exited) || s.gone() })
		if !s.gone() {
			return s
		}
		if log := r.read("server.log")[before:]; !refused.MatchString(log) {
			r.t.Errorf("a server ended by itself with %v:\n%s", s.err, log)
			return s
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (r *round) answers(stopped <-chan struct{}) bool {
	return clienttest.WaitReady(filepath.Join(r.dir, "hark.sock"), stopped) == nil
}

// settle returns once a request that failed has either been done or never will be: the server that answers then isn't the
// one that broke off, which no longer listens, and starts only when that is gone.
func (r *round) settle() {
	r.until("the next server", func() bool { return r.answers(nil) })
}

// disturb kills or restarts the server until done is closed: as it starts, as it serves and as it stops.
func (r *round) disturb(random *rand.Rand, done <-chan struct{}) {
	pause := func(most time.Duration) { time.Sleep(time.Duration(random.Int64N(int64(most)))) }
	isDone := func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	}
	for !isDone() {
		var s *server
		if random.IntN(3) == 0 {
			s = r.startServer()
			pause(150 * time.Millisecond)
		} else {
			newest := r.newest()
			s = r.serve()
			pause(time.Second)
			// However slow the machine is, or the sessions might never get on.
			r.until("the sessions to get on", func() bool { return isDone() || r.newest() != newest })
		}
		if !s.gone() {
			if random.IntN(2) == 0 {
				r.hits.killed++
				s.Process.Kill()
			} else {
				r.hits.restarted++
				s.Process.Signal(syscall.SIGUSR1)
				if random.IntN(2) == 0 {
					pause(100 * time.Millisecond)
					s.Process.Kill()
				}
			}
		}
		// Before it listens for signals, SIGUSR1 is lost. Once it does, it heeds only the first.
		for !s.gone() {
			select {
			case <-s.exited:
			case <-time.After(100 * time.Millisecond):
				s.Process.Signal(syscall.SIGUSR1)
			}
		}
		if random.IntN(4) == 0 {
			// The next server migrates again.
			r.query(clienttest.Query{SQL: "delete from goose_db_version where version_id = 21", Exec: true})
		}
		if random.IntN(2) == 0 {
			pause(200 * time.Millisecond)
		}
	}
}

func (r *round) run(disturb bool) map[string][]string {
	var s *server
	done, disturbed := make(chan struct{}), make(chan struct{})
	if disturb {
		go func() {
			defer close(disturbed)
			r.disturb(rand.New(rand.NewPCG(r.seed, 1)), done)
		}()
	} else {
		close(disturbed)
		s = r.serve()
	}
	ids := r.work()
	close(done)
	<-disturbed
	if s == nil {
		s = r.serve()
	}
	var stopped []string
	defer func() {
		s.Process.Signal(syscall.SIGTERM)
		if <-s.exited; s.err != nil {
			r.t.Errorf("the server ended with %v", s.err)
		}
		r.checkNothingIsLeft()
		for _, id := range stopped {
			r.checkStoppedOnce(id)
		}
	}()
	if ids == nil {
		return nil
	}
	logs := r.logs(ids)
	if disturb {
		s, stopped = r.killWhileItStops(s)
	}
	return logs
}

// killWhileItStops stops the server for good, so that it ends its turns, and kills it before it is done. It returns the
// next server, and the sessions whose turns that has to end when it is stopped too, if they haven't ended yet.
func (r *round) killWhileItStops(s *server) (*server, []string) {
	call := bashCall{hang + ` > /dev/null 2>&1 & echo "$HARK_SESSION_ID $$" >> "$WORK/last"; exec ` + hang, "Run on"}
	r.write("last.txt", "stream "+strings.Repeat("word ", 20)+"\nbash "+encode(call)+"\nreply never")
	const sessions = 4
	var ids []string
	for range sessions {
		out, err := r.hark("session", "new", "--runtime", "scripted", "--script", "last.txt")
		if err != nil {
			r.t.Fatal(err)
		}
		_, id, _ := strings.Cut(out, `"sessionId":"`)
		id, _, _ = strings.Cut(id, `"`)
		ids = append(ids, id)
		r.send(id, "go "+id)
	}
	// running are the sessions whose command runs.
	running := func() map[string]bool {
		sessions, processes := map[string]bool{}, r.processes()
		for line := range strings.Lines(r.read("last")) {
			id, pid, _ := strings.Cut(strings.TrimSpace(line), " ")
			sessions[id] = processes[pid] != ""
		}
		return sessions
	}
	r.until("the last commands", func() bool {
		sessions := running()
		return !slices.ContainsFunc(ids, func(id string) bool { return !sessions[id] })
	})
	s.Process.Signal(syscall.SIGTERM)
	// Every other round at once, before it has told its runners.
	if r.seed%2 == 0 {
		time.Sleep(time.Duration(rand.New(rand.NewPCG(r.seed, 2)).Int64N(int64(80 * time.Millisecond))))
	}
	s.Process.Kill()
	<-s.exited
	s = r.serve()
	// To the turns that it hadn't stopped yet, this was a crash, so they go on, and so do their commands. The others end.
	r.until("the end of a stopped turn", func() bool {
		sessions := running()
		return !slices.ContainsFunc(ids, func(id string) bool { return !sessions[id] && r.count("turn-ended.v1", id) == 0 })
	})
	return s, ids
}

func (r *round) checkStoppedOnce(session string) {
	ends := 0
	for _, e := range r.events(session) {
		if e.Type != "turn-ended.v1" {
			continue
		}
		if ends++; e.text("reason") != "error" {
			r.t.Errorf("a turn whose server was stopped ended as %s", encode(e.Data))
		}
	}
	if ends != 1 {
		r.t.Errorf("a turn whose server was stopped ended %d times", ends)
	}
}

// work has the sessions run the plan to its end, and returns their IDs by their names.
func (r *round) work() map[string]string {
	ids := map[string]string{}
	create := func(name string, args ...string) bool {
		return r.until("creating "+name, func() bool {
			out, err := r.hark(append([]string{"session", "new", "--title", name}, args...)...)
			if err == nil {
				_, id, _ := strings.Cut(out, `"sessionId":"`)
				ids[name], _, _ = strings.Cut(id, `"`)
				return true
			}
			// It may exist, although its server died before it could say so.
			r.settle()
			rows := r.rows(`select json_extract(data, '$.sessionId') from events where type = 'session-titled.v1' and json_extract(data, '$.title') = ?`, name)
			if len(rows) == 0 {
				return false
			}
			ids[name] = rows[0][0]
			return true
		})
	}
	for name, script := range r.script {
		if name == onClaude {
			if !create(name) {
				return nil
			}
			continue
		}
		r.write(name+".txt", script)
		if !create(name, "--runtime", "scripted", "--script", name+".txt") {
			return nil
		}
	}
	subscribe := bashCall{"until hark session subscribe " + ids["worker1"] + "; do sleep 0.1; done", "Subscribe to a worker"}
	r.write("mailbox.txt", "bash "+encode(subscribe)+strings.Repeat("\n---\nreply-input", 500))
	if !create(mailbox, "--runtime", "scripted", "--script", "mailbox.txt") {
		return nil
	}
	r.write(mailbox, ids[mailbox])
	r.send(ids[mailbox], "subscribe")
	if !r.until("subscribing", func() bool { return r.count("turn-ended.v1", ids[mailbox]) > 0 }) {
		return nil
	}

	var working sync.WaitGroup
	for _, name := range r.names {
		id := ids[name]
		working.Go(func() {
			for turn := range r.turns {
				// Each message but the first is queued, as its session's last turn has just started.
				if !r.until(fmt.Sprintf("turn %d of %s", turn, name), func() bool { return r.count("turn-started.v1", id) >= turn }) {
					return
				}
				r.send(id, fmt.Sprintf("message %d to %s", turn+1, name))
			}
			r.until("the last turn of "+name, func() bool { return r.count("turn-ended.v1", id) >= r.turns })
		})
		working.Go(func() {
			key := r.hangs[name]
			if !r.until("the command to interrupt of "+name, func() bool { return strings.Contains(r.read("trace"), key+"\n") }) {
				return
			}
			r.until("interrupting "+name, func() bool {
				if out, err := r.hark("session", "interrupt", id); err == nil && strings.Contains(out, `"interrupted":true`) {
					return true
				}
				// It may have worked, although its server died before it could say so. A second one could stop the next turn.
				r.settle()
				return r.number(`select (select count(*) from open_turns o join events e on e.type = 'turn-started.v1' and json_extract(e.data, '$.turnId') = o.turn_id where o.stopped_by != '' and json_extract(e.data, '$.sessionId') = ?1)
					+ (select count(*) from events where type = 'turn-ended.v1' and json_extract(data, '$.sessionId') = ?1 and json_extract(data, '$.reason') = 'interrupted')`, id) > 0
			})
		})
	}
	working.Wait()
	// The notices of a worker's turns come after these have ended.
	settled := r.until("the mailbox to be read", func() bool {
		return r.number(`with
			mail as (select type, data from events where json_extract(data, '$.sessionId') = ?),
			received as (select json_extract(data, '$.text') as text from mail where type = 'message-received.v1'),
			started as (select json_array_length(data, '$.messageIds') as messages from mail where type = 'turn-started.v1')
			select (select count(*) from received where text like '{%') >= cast(? as integer)
				and (select count(*) from received) = (select sum(messages) from started)
				and (select count(*) from started) = (select count(*) from mail where type = 'turn-ended.v1')`, ids[mailbox], strconv.Itoa(r.turns)) == 1
	})
	if r.t.Failed() || !settled {
		return nil
	}
	return ids
}

func (r *round) query(q clienttest.Query) ([][]string, error) {
	db := filepath.Join(r.dir, "hark.db")
	// It would be made.
	if _, err := os.Stat(db); err != nil {
		return nil, err
	}
	q.DB, q.Keep = db+"?_pragma=busy_timeout(5000)", true
	return r.db.Query(q)
}

// rows asks until it is answered, as a server that starts may lock the database: no answer doesn't say that there is nothing.
func (r *round) rows(query string, args ...string) [][]string {
	var rows [][]string
	var err error
	if !r.until("reading the database", func() bool {
		rows, err = r.query(clienttest.Query{SQL: query, Args: args})
		return err == nil
	}) {
		r.t.Error(err)
	}
	return rows
}

func (r *round) number(query string, args ...string) int {
	rows := r.rows(query, args...)
	if len(rows) == 0 {
		return -1
	}
	n, err := strconv.Atoi(rows[0][0])
	if err != nil {
		r.t.Error(err)
	}
	return n
}

func (r *round) count(kind, session string) int {
	return r.number(`select count(*) from events where type = ? and json_extract(data, '$.sessionId') = ?`, kind, session)
}

// newest is the log's last position, or "" before there is one.
func (r *round) newest() string {
	rows, err := r.query(clienttest.Query{SQL: "select coalesce(max(position), '') from events"})
	if err != nil {
		return ""
	}
	return rows[0][0]
}

// send sends a message once, also when a server died before it could say that it has it.
func (r *round) send(session, text string) {
	r.until("sending "+text, func() bool {
		if _, err := r.hark("message", "send", "--session", session, text); err == nil {
			return true
		}
		r.settle()
		return r.number(`select count(*) from events where type = 'message-received.v1' and json_extract(data, '$.text') = ?`, text) > 0
	})
}

type loggedEvent struct {
	Type string
	Data map[string]any
	// Meta is who did it.
	Meta string
}

func (e loggedEvent) text(field string) string {
	s, ok := e.Data[field].(string)
	if !ok {
		return encode(e.Data[field])
	}
	return s
}

func (r *round) events(session string) []loggedEvent {
	var all []loggedEvent
	for _, row := range r.rows(`select type, data, metadata from events where json_extract(data, '$.sessionId') = ? order by position`, session) {
		e := loggedEvent{Type: row[0], Meta: row[2]}
		if err := json.Unmarshal([]byte(row[1]), &e.Data); err != nil {
			r.t.Fatal(err)
		}
		all = append(all, e)
	}
	return all
}

// logs returns what each session's log says, without what differs from run to run, and checks what must hold in any.
func (r *round) logs(ids map[string]string) map[string][]string {
	logs := map[string][]string{}
	requested, sent := map[string]string{}, map[string]string{}
	for _, name := range r.names {
		logs[name] = r.log(name, r.events(ids[name]), requested, sent)
	}

	ran := map[string]int{}
	for line := range strings.Lines(r.read("trace")) {
		id, key, _ := strings.Cut(strings.TrimSpace(line), " ")
		ran[key]++
		if !strings.Contains(requested[id], " "+key+`"`) {
			r.t.Errorf("the command %s ran, but the log has %q as the call %s", key, requested[id], id)
		}
	}
	for _, key := range append(slices.Clone(r.keys), slices.Collect(maps.Values(r.hangs))...) {
		if ran[key] != 1 {
			r.t.Errorf("the command %s ran %d times", key, ran[key])
		}
	}

	got, notices := map[string]int{}, 0
	for _, e := range r.events(ids[mailbox]) {
		if e.Type != "message-received.v1" {
			continue
		}
		if strings.HasPrefix(e.text("text"), "{") {
			notices++
		} else {
			got[e.text("text")]++
		}
	}
	if notices != r.turns {
		r.t.Errorf("%d notices of %d turns", notices, r.turns)
	}
	for key, said := range sent {
		if n := got[key]; n > 1 || n == 0 && said == "sent" {
			r.t.Errorf("a command said %q, and its message %s was received %d times", said, key, n)
		}
	}
	if shared := r.read("fake-claude/shared"); shared != "" {
		r.t.Errorf("two claude processes were on the session %s", shared)
	}
	return logs
}

func (r *round) log(name string, all []loggedEvent, requested, sent map[string]string) []string {
	var lines, messages, calls []string
	texts, commands := map[string]string{}, map[string]string{}
	var last loggedEvent
	flushCalls := func() {
		// Commands that ran at the same time come in any order.
		slices.Sort(calls)
		lines, calls = append(lines, calls...), nil
	}
	open := ""
	for _, e := range all {
		if turn, ok := e.Data["turnId"].(string); ok && e.Type != "turn-started.v1" && turn != open {
			r.t.Errorf("%s: %s of the turn %s during %q", name, e.Type, turn, open)
		}
		switch e.Type {
		case "message-received.v1":
			texts[e.text("messageId")] = e.text("text")
			messages = append(messages, "message "+e.text("text"))
			continue
		case "tool-call-requested.v1":
			id, command := e.text("toolCallId"), e.text("command")
			if requested[id] != "" {
				r.t.Errorf("%s: the call %s was requested twice", name, id)
			}
			requested[id], commands[id] = command, command
			calls = append(calls, command)
			last = e
			continue
		case "tool-call-completed.v1":
			id := e.text("toolCallId")
			command, ok := commands[id]
			if !ok {
				r.t.Errorf("%s: the call %s completed before it was requested, or twice", name, id)
			}
			delete(commands, id)
			stdout := strings.TrimSpace(e.text("stdout"))
			if strings.Contains(command, "hark message send") {
				_, key, _ := strings.Cut(command, `ID `)
				key, _, _ = strings.Cut(key, `"`)
				sent[key] = stdout
				stdout = strings.Replace(stdout, "unsure", "sent", 1)
			}
			calls = append(calls, fmt.Sprintf("%s -> %s %q %q", command, e.text("exitCode"), stdout, e.text("stderr")))
			last = e
			continue
		}
		flushCalls()
		switch e.Type {
		case "turn-started.v1":
			if open != "" {
				r.t.Errorf("%s: the turn %s started during %s", name, e.text("turnId"), open)
			}
			open = e.text("turnId")
			line := "turn"
			ids, _ := e.Data["messageIds"].([]any)
			for _, id := range ids {
				line += " " + texts[id.(string)]
			}
			lines = append(lines, line)
		case "assistant-text-appended.v1", "assistant-thinking-appended.v1":
			if last.Type == e.Type && last.text("messageId") == e.text("messageId") {
				lines[len(lines)-1] += e.text("text")
			} else {
				lines = append(lines, e.Type+" "+e.text("text"))
			}
		case "assistant-message-completed.v1":
			lines = append(lines, "completed "+encode(e.Data["usage"])+e.text("stopReason"))
		case "turn-ended.v1":
			open = ""
			lines = append(lines, fmt.Sprintf("ended %s %s %s %s %s %s", e.text("reason"), e.text("errors"), e.text("stopReason"), encode(e.Data["usage"]), e.text("prompt"), e.Meta))
		case "runtime-session-bound.v1", "context-window-reported.v1":
			// A new claude reports them again, and when an idle one ends is a matter of time.
		default:
			lines = append(lines, e.Type)
		}
		last = e
	}
	if len(commands) > 0 {
		r.t.Errorf("%s: %d calls never completed", name, len(commands))
	}
	return append(lines, messages...)
}

func (r *round) checkNothingIsLeft() {
	if n := r.number(`select (select count(*) from runners) + (select count(*) from open_turns)`); n != 0 {
		r.t.Errorf("the stopped server left %d runners and turns", n)
	}
	// Nothing ends them now, but one that was killed may still be about to go.
	if !r.within(10*time.Second, "the end of every process", func() bool { return len(r.processes()) == 0 }) {
		for pid, process := range r.processes() {
			r.t.Errorf("the process %s is left: %s", pid, process)
			if id, _ := strconv.Atoi(pid); id > 1 {
				syscall.Kill(id, syscall.SIGKILL)
			}
		}
	}
}

// processes are all that run of this round, by their PID, and what they are. A zombie has ended, and only waits for its
// parent.
func (r *round) processes() map[string]string {
	found := map[string]string{}
	dirs, _ := filepath.Glob("/proc/[0-9]*")
	for _, dir := range dirs {
		read := func(dir, name string) string {
			data, _ := os.ReadFile(filepath.Join(dir, name))
			return strings.TrimRight(strings.ReplaceAll(string(data), "\x00", " "), " \n")
		}
		if !slices.Contains(strings.Fields(read(dir, "environ")), "WORK="+r.dir) {
			continue
		}
		stat := read(dir, "stat")
		fields := strings.Fields(stat[strings.LastIndex(stat, ")")+1:])
		if len(fields) < 2 || fields[0] == "Z" || fields[0] == "X" {
			continue
		}
		found[filepath.Base(dir)] = fmt.Sprintf("%s, state %s, parent %s (%s)", read(dir, "cmdline"), fields[0], fields[1], read("/proc/"+fields[1], "cmdline"))
	}
	return found
}
