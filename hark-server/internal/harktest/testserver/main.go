// The program testserver runs a hark server for the tests of other programs, which start it with hark/client/clienttest
// and tell it there what to do.
package main

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/david/hark/hark-client/clienttest"
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/harktest/servertest"
)

func main() {
	// A server starts itself to run a session on the scripted runtime.
	if os.Args[0] == "hark-server" {
		servertest.HarkExec()
		return
	}
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: testserver DIR < requests")
		os.Exit(2)
	}
	// These would end it before it has stopped its server, whose runners would go on. The end of its input, which comes
	// with the end of the test, stops it instead. SIGPIPE comes when the test ends before it has its reply.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE)
	s := &testServer{Instance: servertest.NewInstance(os.Args[1], os.Stderr), open: map[string]*sql.DB{}}
	if err := s.serve(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

type testServer struct {
	*servertest.Instance
	open map[string]*sql.DB
}

// serve ends with its input, so also when the test that started it is killed.
func (s *testServer) serve(in io.Reader, out io.Writer) (err error) {
	defer func() {
		if s.Running() {
			err = errors.Join(err, s.Stop())
		}
	}()
	requests, replies := json.NewDecoder(bufio.NewReader(in)), json.NewEncoder(out)
	for {
		var request clienttest.Request
		if err := requests.Decode(&request); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		reply, err := s.answer(request)
		if err != nil {
			reply.Error = err.Error()
		}
		if err := replies.Encode(reply); err != nil {
			return err
		}
	}
}

func (s *testServer) answer(r clienttest.Request) (clienttest.Reply, error) {
	var reply clienttest.Reply
	switch {
	case r.Start != nil:
		cfg, err := s.Start(*r.Start)
		if err == nil && cfg.Listener != nil {
			reply.URL = "http://" + cfg.Listener.Addr().String()
		}
		reply.Hark = cfg.HarkPath
		return reply, err
	case r.Stop:
		return reply, s.Stop()
	case r.Advance != 0:
		s.Advance(r.Advance)
		return reply, nil
	case r.Query != nil:
		var err error
		reply.Rows, err = s.query(*r.Query)
		return reply, err
	case r.Notice != nil:
		var err error
		reply.Text, err = events.NoticeText(core.StoredEvent{Type: r.Notice.Type, Metadata: []byte(r.Notice.Metadata), Data: []byte(r.Notice.Data)})
		return reply, err
	}
	return reply, errors.New("an empty request")
}

func (s *testServer) query(q clienttest.Query) ([][]string, error) {
	db := s.open[q.DB]
	if db == nil {
		var err error
		if db, err = sql.Open("sqlite", q.DB); err != nil {
			return nil, err
		}
		if q.Keep {
			s.open[q.DB] = db
		} else {
			defer db.Close()
		}
	}
	args := make([]any, len(q.Args))
	for i, arg := range q.Args {
		args[i] = arg
	}
	if q.Exec {
		_, err := db.Exec(q.SQL, args...)
		return nil, err
	}
	return servertest.Rows(db, q.SQL, args...)
}
