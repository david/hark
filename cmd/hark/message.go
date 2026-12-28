package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"

	"hark/api"
	"hark/client"
)

var messageSendCommand = command{
	name:           "message send",
	inSystemPrompt: true,
	args:           "--session ID [--image FILE]... [TEXT | --stdin]",
	summary:        `→ {"messageId"}, at once, with "images" given --image. Give a session a message; a busy session queues it for its next turn.`,
	about:          `Send a message to a session and print {"messageId":"..."} at once, without waiting for the session to act on it. A busy session queues the message for its next turn. If that turn fails or is interrupted before Claude is known to have received the message (its turn-ended has "prompt":"unconfirmed"), don't resend it: Claude is told it again with the session's next message, marked as still standing after a failure, or as stopped after an interrupt. Nothing is sent again until there is a next message. The text comes from TEXT or, with --stdin, exactly as read from standard input. Each --image FILE (PNG, JPEG, GIF or WebP; repeatable) goes with the message, and the text has one bare [image] for each file, in the files' order. Image tags are numbered per session and never reused, so the files take the session's next free numbers, the i-th [image] becomes the i-th file's [image N], and the output adds "images":[{"file","number"}], each file with the number it took. With 3 images sent before, --image a.png --image b.png 'compare [image] with [image]' sends 'compare [image 4] with [image 5]'. A numbered [image n] is never rewritten: it is the session's image n. Different counts of [image] and files are refused, and nothing is sent; without --image, [image] is plain text. A PNG, JPEG or GIF is first made what Claude sees: scaled down to 1568 pixels on its long side, and made a JPEG if it is still over 3.75 MB (5 MB in base64, the most one image may be); a GIF that changes becomes a PNG of its first frame. Other formats are sent as they are. A message's images may be at most 5 MB in all. hark schedule sends its messages with --schedule NAME:WHY, WHY being check-passed, gave-up or set-for:TIME, and the message is then recorded as "from":"schedule:NAME:WHY" rather than from the user. A session can't: with its HARK_SESSION_TOKEN, --schedule is refused.`,
	run:            messageSend,
}

var messageReadCommand = command{
	name:           "message read",
	inSystemPrompt: true,
	args:           "--session ID [--last]",
	summary:        `→ [{"role","text",...}], oldest first. Read what a session said; --last for only its latest reply, or its error.`,
	about:          `Print a session's messages as a JSON array, oldest first: the ones it received and its replies, each {"messageId","inheritedFrom" (a fork's messages from before the fork only: the session they were in),"role":"user"|"assistant","from" (received only: "user", "system" for hark itself, "session:ID", or "schedule:NAME:WHY", where WHY is why that hark schedule fired: check-passed, gave-up or set-for:TIME),"text","images" (received ones with images only: each {"number","id","mediaType","size","dimensions"}, "dimensions" being {"width","height"} in pixels, or "unknown" for a WebP or an image whose header can't be read; never the bytes),"stopReason" (replies only; "none" for a reply cut off before it finished),"recordedAt"}, and its failed turns, each {"role":"error","inheritedFrom" (as above),"text" (the turn's errors, one per line),"recordedAt"}. A fork (hark session fork) has the whole conversation: first what it inherited, then its own messages. A reply's text is everything it streamed, so a cut-off reply shows what arrived. With --last, print only its latest reply, or the error if its latest turn failed. For a fork, --last looks only at its own turns, so it fails until the fork has a reply or a failed turn of its own, and never prints the original's answer.`,
	run:            messageRead,
}

func messageRead(fs *flag.FlagSet, args []string, out io.Writer) error {
	session := fs.String("session", "", "the session to read")
	last := fs.Bool("last", false, "only the latest reply, or the latest turn's error")
	if _, err := parse(fs, args, 0); err != nil {
		return err
	}
	if *session == "" {
		return usageError{errors.New("--session is required")}
	}
	path := "/sessions/" + url.PathEscape(*session) + "/messages"
	if *last {
		path += "?last=1"
	}
	return call(out, http.MethodGet, path, nil)
}

func messageSend(fs *flag.FlagSet, args []string, out io.Writer) error {
	session := fs.String("session", "", "the session to send to")
	stdin := fs.Bool("stdin", false, "read the text from standard input")
	schedule := fs.String("schedule", "", "for hark schedule: send as the schedule `NAME:WHY`")
	var images []string
	fs.Func("image", "an image file to send with the message; repeatable", func(path string) error {
		images = append(images, path)
		return nil
	})
	positional, err := parse(fs, args, -1)
	if err != nil {
		return err
	}
	if *session == "" {
		return usageError{errors.New("--session is required")}
	}
	if *stdin == (len(positional) == 1) || len(positional) > 1 {
		return usageError{errors.New("give the text either as one argument or with --stdin")}
	}
	var text string
	if *stdin {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		text = string(data)
	} else {
		text = positional[0]
	}
	if strings.TrimSpace(text) == "" {
		return usageError{errors.New("the message text is blank")}
	}
	if len(images) == 0 {
		return call(out, http.MethodPost, "/sessions/"+url.PathEscape(*session)+"/messages", api.SendMessage{Text: text}, client.WithSchedule(*schedule))
	}
	return sendImages(out, *schedule, *session, text, images)
}

var placeholder = regexp.MustCompile(`\[image\]`)

// sendImages numbers the files from the session's next free image number, since tags are numbered per session, and
// gives the text's i-th [image] the i-th file's number.
func sendImages(out io.Writer, schedule, session, text string, paths []string) error {
	if n := len(placeholder.FindAllStringIndex(text, -1)); n != len(paths) {
		return fmt.Errorf("the text has %d [image] for %d --image files; give one [image] for each file, in order", n, len(paths))
	}
	c, err := connect(client.WithSchedule(schedule))
	if err != nil {
		return err
	}
	ctx := context.Background()
	next, err := c.NextImage(ctx, session)
	if err != nil {
		return err
	}
	type sent struct {
		File   string `json:"file"`
		Number int    `json:"number"`
	}
	var uploads []api.Image
	var numbers []sent
	for i, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if data, err = client.PrepareImage(data); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		uploads = append(uploads, api.Image{Number: next + i, Data: data})
		numbers = append(numbers, sent{path, next + i})
	}
	i := 0
	text = placeholder.ReplaceAllStringFunc(text, func(string) string {
		i++
		return fmt.Sprintf("[image %d]", next+i-1)
	})
	id, err := c.Send(ctx, session, text, uploads...)
	if err != nil {
		return err
	}
	data, err := json.Marshal(struct {
		MessageID string `json:"messageId"`
		Images    []sent `json:"images"`
	}{id, numbers})
	if err != nil {
		return err
	}
	_, err = out.Write(append(data, '\n'))
	return err
}
