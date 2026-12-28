package send_message

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

const (
	// MaxImageBase64Bytes is the most one image may take in base64, as Anthropic's API counts it: it refuses more.
	MaxImageBase64Bytes = 5 << 20
	// MaxMessageImageBytes is how many bytes of images one message may carry, counted before any encoding.
	MaxMessageImageBytes = 5 << 20
)

// Upload is an image sent with a message: its bytes and n in its [image n] tag.
type Upload struct {
	Number int
	Data   []byte
}

type Command struct {
	sessionID events.SessionID
	messageID events.MessageID
	text      events.MessageText
	images    events.ImageList
	schedule  events.Sender
	stored    []core.Image
}

func Parse(sessionID events.SessionID, messageID, text string, uploads []Upload) (Command, error) {
	command := Command{sessionID: sessionID}
	var err error
	if command.messageID, err = events.ParseMessageID(messageID); err != nil {
		return Command{}, err
	}
	if command.text, err = events.ParseMessageText(text); err != nil {
		return Command{}, err
	}
	var refs []events.Image
	total := 0
	for _, upload := range uploads {
		total += len(upload.Data)
		ref, err := parseUpload(upload)
		if err != nil {
			return Command{}, err
		}
		refs = append(refs, ref)
		command.stored = append(command.stored, core.Image{ID: ref.ID.String(), MediaType: ref.MediaType.String(), Data: upload.Data})
	}
	if total > MaxMessageImageBytes {
		return Command{}, fmt.Errorf("the images are %d bytes in all; a message may carry at most %d (5 MB)", total, MaxMessageImageBytes)
	}
	if command.images, err = events.NewImageList(refs); err != nil {
		return Command{}, err
	}
	return command, nil
}

// FromSchedule makes the message a schedule's, NAME:WHY, rather than its actor's.
func (c Command) FromSchedule(raw string) (Command, error) {
	var err error
	c.schedule, err = events.ParseSchedule(raw)
	return c, err
}

func parseUpload(upload Upload) (events.Image, error) {
	number, err := events.NewImageNumber(upload.Number)
	if err != nil {
		return events.Image{}, err
	}
	size, err := events.NewImageSize(int64(len(upload.Data)))
	if err != nil {
		return events.Image{}, fmt.Errorf("image %d is empty", upload.Number)
	}
	if encoded := base64.StdEncoding.EncodedLen(len(upload.Data)); encoded > MaxImageBase64Bytes {
		return events.Image{}, fmt.Errorf("image %d is %d bytes, %d in base64; an image may be at most %d bytes (5 MB) in base64", upload.Number, len(upload.Data), encoded, MaxImageBase64Bytes)
	}
	mediaType, err := events.SniffImageMediaType(upload.Data)
	if err != nil {
		return events.Image{}, fmt.Errorf("image %d is %w", upload.Number, err)
	}
	return events.Image{Number: number, ID: events.ImageIDOf(upload.Data), MediaType: mediaType, Size: size, Dimensions: events.ReadImageDimensions(upload.Data)}, nil
}

// Handle records the message. A message with images reads every message of its session, to refuse a number already
// used, so another message recorded meanwhile makes it read them again.
func Handle(ctx context.Context, store *core.EventStore, actor core.Actor, client core.ClientLabel, command Command) error {
	var state facts
	facts := []core.Fact{
		sessionState(command.sessionID, &state.session),
		messageExists(command.messageID, &state.messageExists),
	}
	if len(command.images.Images()) > 0 {
		var err error
		if state.inherited, err = inheritedImages(ctx, store, command.sessionID); err != nil {
			return err
		}
		facts = append(facts, imagesUsed([]core.Tag{command.sessionID.Tag()}, &state.images))
	}
	for {
		err := core.ExecuteWithImages(ctx, store, actor, client, command.stored,
			func() ([]core.Event, error) { return Decide(actor, command, state) },
			facts...,
		)
		if !errors.Is(err, core.ErrConflict) || len(command.images.Images()) == 0 {
			return err
		}
	}
}

// NextImage is the number the session's next image takes: one past the highest its messages used.
func NextImage(ctx context.Context, store *core.EventStore, id events.SessionID) (int, error) {
	history, err := sessions.HistoryOf(ctx, store, id)
	if err != nil {
		return 0, err
	}
	var used []int
	err = history.Load(ctx, store, imagesUsed(nil, &used))
	return nextImage(used), err
}
