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
)

var eventsAppendCommand = command{
	name:    "events append",
	args:    "--session ID --type client:NAME --payload JSON [--window ID]",
	summary: `→ {"position"}. Record a fact of your own about a session, as a client:NAME event, for a policy or tool to read back with hark events. With --window → {"delivered"}: send it to one window of a client instead, stored nowhere.`,
	about: `Append an event of a type of your own to session ID's log and print {"position":N}, the event's position. hark stores it without interpreting it: its type is client:NAME, NAME 1-63 characters of kebab-case (a-z, 0-9 and single '-', starting with a letter), with no version; its data is {"sessionId","payload"}, tagged session:ID, with the caller as actor and HARK_CLIENT as client in its metadata, as every event; the payload is any JSON object of at most 65536 bytes without its whitespace, stored without whitespace. Any caller may append to any session that exists, killed or archived too. A type without the client: prefix, a payload that isn't a JSON object or is too big, or a missing session fails with error: ..., and nothing is recorded. hark events ID --type client:NAME reads them back, exactly by name. Client events never reach a session's agent: they are not messages, and session subscribe can't name them.

With --window W the event is sent to that window only and stored nowhere, so hark events never prints it, and it prints {"delivered":true}. W is the window's ID: $HARK_WINDOW_ID, set in a turn when the client that sent its message named its window. Not every client does, and a turn started by anything else, such as a subagent's notice, has none, so note it if you need it in a later turn. What a type and its payload mean is up to the client. The window must be showing session ID, and a session may send only to a window that shows the session itself. It fails at once with error: ... when the window was closed, shows another session or is reconnecting; only the last is worth trying again, after a few seconds. It also fails when too many events already wait for the window (isn't taking events). delivered means the window's connection took the event, not that the window acted on it, and a machine that just went to sleep may still count as connected. The envelope is a stored event's, without "position".

For a client's author: make a UUID for each window and send it as the header Hark-Window: UUID on POST /sessions/ID/messages, whose body is {"text":"..."}, so that the turn the message starts gets it as HARK_WINDOW_ID, and on GET /sessions/ID/events?follow=1, with or without history=1, for the session the window shows, also when it reconnects. The event arrives on that stream as an SSE frame with event: client:NAME, no id:, and as data {"type","tags","data":{"sessionId","payload"},"metadata","recordedAt"}. If the stream has type=, name client:NAME in it. An event is never sent again, so one sent while the window isn't connected fails for the sender. The header is ignored on a request with a session's token.`,
	run: eventsAppend,
}

func eventsAppend(fs *flag.FlagSet, args []string, out io.Writer) error {
	session := fs.String("session", "", "the session the event is about")
	eventType := fs.String("type", "", "the event's type, client:NAME")
	payload := fs.String("payload", "", "the event's payload, a JSON object")
	window := fs.String("window", "", "send the event to this window only, and don't store it")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	toWindow := false
	fs.Visit(func(f *flag.Flag) { toWindow = toWindow || f.Name == "window" })
	// An unset variable mustn't turn into storing the event.
	if toWindow && *window == "" {
		return errors.New("--window is empty: HARK_WINDOW_ID is set only in a turn whose message came from a client that named its window")
	}
	if *session == "" || *eventType == "" || *payload == "" {
		return usageError{errors.New("--session, --type and --payload are required")}
	}
	value := jsontext.Value(*payload)
	if !value.IsValid() {
		return errors.New("a payload must be JSON: UTF-8, with no duplicate names")
	}
	path := "/sessions/" + url.PathEscape(*session) + "/events"
	body := map[string]any{"type": *eventType, "payload": value}
	if toWindow {
		body["window"] = *window
	}
	return call(out, http.MethodPost, path, body)
}

var eventsCommand = command{
	name:           "events",
	inSystemPrompt: true,
	args:           "ID [--history]|--all [--follow] [--since N] [--type a,b]",
	summary:        `→ one JSON event per line. Read a session's whole log, or every session's with --all; --history adds what a fork inherited; --follow keeps it live.`,
	about:          `Print a session's events, or every session's with --all, one JSON object per line: {"position","type","tags","data","metadata","recordedAt"}. With --follow it keeps printing new events until it is stopped itself: when the server goes away, it waits for the next one and goes on after the last event it printed. rate-limit-observed, how much of each subscription limit is used, is live only: hark never stores it, so it needs --follow, which prints the latest since the server started, if there is one, then each new one, without "position"; a reader too slow for them gets only the latest. A fork's events (hark session fork) are only its own, from its session-created on, whose forkedFrom {"sessionId","position"} names the session it was forked from and the last position of that session's log that the fork shares. With --history they come after those it inherited: the original's up to that position, and so on back for a fork of a fork, each with the position and sessionId it was recorded with, and without the messages that waited for the original's next turn. --since, --type and --follow work on these as on any others. For a session that isn't a fork, --history changes nothing; it can't go with --all. A --type name without a version, such as session-created, matches every version; a client:NAME type (see hark events append --help) matches exactly that name.`,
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
	if *follow {
		return followEvents(c, path, *since, out)
	}
	return c.Stream(context.Background(), path, func(frame client.Frame) error {
		_, err := fmt.Fprintln(out, frame.Data)
		return err
	})
}

// followEvents waits for a server that went away, but not for one that was never there.
func followEvents(c *client.Client, path string, since int64, out io.Writer) error {
	ctx, giveUp := context.WithCancelCause(context.Background())
	defer giveUp(nil)
	lived := false
	err := c.Follow(ctx, path, since, func(e client.Event) error {
		_, err := fmt.Fprintln(out, e.Raw)
		return err
	}, func(state client.State, err error) {
		if lived = lived || state == client.Live; !lived {
			giveUp(err)
		}
	})
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}
