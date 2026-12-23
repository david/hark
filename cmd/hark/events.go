package main

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"hark/client"
	"hark/events"
)

var eventsAppendCommand = command{
	name:    "events append",
	args:    "--session ID --type client:NAME --payload JSON",
	summary: `→ {"position"}. Record a fact of your own about a session, as a client:NAME event, for a policy or tool to read back with hark events.`,
	about:   `Append an event of a type of your own to session ID's log and print {"position":N}, the event's position. hark stores it without interpreting it: its type is client:NAME, NAME 1-63 characters of kebab-case (a-z, 0-9 and single '-', starting with a letter), with no version; its data is {"sessionId","payload"}, tagged session:ID, with the caller as actor and HARK_CLIENT as client in its metadata, as every event; the payload is any JSON object of at most 65536 bytes without its whitespace, stored without whitespace. Any caller may append to any session that exists, killed or archived too. A type without the client: prefix, a payload that isn't a JSON object or is too big, or a missing session fails with error: ..., and nothing is recorded. hark events ID --type client:NAME reads them back, exactly by name. Client events never reach a session's agent: they are not messages, and session subscribe can't name them.`,
	run:     eventsAppend,
}

func eventsAppend(fs *flag.FlagSet, args []string, out io.Writer) error {
	session := fs.String("session", "", "the session the event is about")
	eventType := fs.String("type", "", "the event's type, client:NAME")
	payload := fs.String("payload", "", "the event's payload, a JSON object")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	if *session == "" || *eventType == "" || *payload == "" {
		return usageError{errors.New("--session, --type and --payload are required")}
	}
	value := jsontext.Value(*payload)
	if !value.IsValid() {
		return events.ErrPayloadNotJSON
	}
	path := "/sessions/" + url.PathEscape(*session) + "/events"
	return call(out, http.MethodPost, path, map[string]any{"type": *eventType, "payload": value})
}

var eventsCommand = command{
	name:           "events",
	inSystemPrompt: true,
	args:           "ID [--history]|--all [--follow] [--since N] [--type a,b]",
	summary:        `→ one JSON event per line. Read a session's whole log, or every session's with --all; --history adds what a fork inherited; --follow keeps it live.`,
	about:          `Print a session's events, or every session's with --all, one JSON object per line: {"position","type","tags","data","metadata","recordedAt"}. With --follow it keeps printing new events until the server stops. rate-limit-observed, how much of each subscription limit is used, is live only: hark never stores it, so it needs --follow, which prints the latest since the server started, if there is one, then each new one, without "position"; a reader too slow for them gets only the latest. A fork's events (hark session fork) are only its own, from its session-created on, whose forkedFrom {"sessionId","position"} names the session it was forked from and the last position of that session's log that the fork shares. With --history they come after those it inherited: the original's up to that position, and so on back for a fork of a fork, each with the position and sessionId it was recorded with, and without the messages that waited for the original's next turn. --since, --type and --follow work on these as on any others. For a session that isn't a fork, --history changes nothing; it can't go with --all. A --type name without a version, such as session-created, matches every version; a client:NAME type (see hark events append --help) matches exactly that name.`,
	run:            eventsRun,
}

func eventsRun(fs *flag.FlagSet, args []string, out io.Writer) error {
	all := fs.Bool("all", false, "every session's events")
	history := fs.Bool("history", false, "also the events a fork inherited, before its own")
	follow := fs.Bool("follow", false, "keep printing new events as they are appended")
	since := fs.Int64("since", 0, "only events after this position")
	types := fs.String("type", "", "only these comma-separated event types")
	positional, err := parse(fs, args, -1)
	if err != nil {
		return err
	}
	if *all != (len(positional) == 0) || len(positional) > 1 {
		return usageError{errors.New("give either one session ID or --all")}
	}
	if *all && *history {
		return usageError{errors.New("--history is of one session: --all has every session's events already")}
	}
	path := "/events"
	if !*all {
		path = "/sessions/" + url.PathEscape(positional[0]) + "/events"
	}
	query := url.Values{}
	if *since > 0 {
		query.Set("since", strconv.FormatInt(*since, 10))
	}
	if *history {
		query.Set("history", "1")
	}
	if *follow {
		query.Set("follow", "1")
	}
	if *types != "" {
		query.Set("type", *types)
	}
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	c, err := connect()
	if err != nil {
		return err
	}
	return c.Stream(context.Background(), path, func(frame client.Frame) error {
		_, err := fmt.Fprintln(out, frame.Data)
		return err
	})
}
