package events

import (
	"strings"
	"testing"
)

const (
	messageID       = "00000000-0000-7000-8000-000000000003"
	messageFromUser = `{"sessionId":"` + sessionID + `","messageId":"` + messageID + `","from":"user","text":"hi\nthere","images":[]}`
	messageFromPeer = `{"sessionId":"` + sessionID + `","messageId":"` + messageID + `","from":"session:` + parentID + `","text":"done","images":[]}`
	messageFromHark = `{"sessionId":"` + sessionID + `","messageId":"` + messageID + `","from":"system","text":"File /w/AGENTS.md changed.","images":[]}`
)

func TestMessageReceivedRoundTrips(t *testing.T) {
	assertRoundTrip[MessageReceived](t, messageFromUser, messageFromPeer, messageFromHark)
}

func TestMessageReceivedIsTaggedWithItsSessionAndMessage(t *testing.T) {
	assertTags[MessageReceived](t, messageFromUser, "session:"+sessionID, "message:"+messageID)
}

func TestMessageReceivedRefusesMalformedProperties(t *testing.T) {
	assertLoadingRefused[MessageReceived](t, messageFromUser,
		`"text":"hi\nthere"`, `"text":" \n"`,
		`"from":"user"`, `"from":"hark"`,
		`"from":"user"`, `"from":"session:x"`,
		`"messageId":"`+messageID+`"`, `"messageId":"00000000-0000-0000-0000-000000000000"`,
		`,"text":"hi\nthere"`, ``,
	)
}

const messageWithImages = `{"sessionId":"` + sessionID + `","messageId":"` + messageID + `","from":"user","text":"see [image 2]","images":[{"number":2,"id":"2cb922ecae93d405c9b9631a154ff097e354a411d5444196a182a0ffcbe63071","mediaType":"image/png","size":11,"dimensions":{"width":40,"height":30}}]}`

func TestMessageReceivedCarriesImageReferences(t *testing.T) {
	assertRoundTrip[MessageReceived](t, messageWithImages, strings.Replace(messageWithImages, `{"width":40,"height":30}`, `"unknown"`, 1))
	assertLoadingRefused[MessageReceived](t, messageWithImages,
		`"number":2`, `"number":0`,
		`"mediaType":"image/png"`, `"mediaType":"image/tiff"`,
		`"size":11`, `"size":0`,
		`"id":"2cb922ecae93d405c9b9631a154ff097e354a411d5444196a182a0ffcbe63071"`, `"id":"2CB922ECAE93D405C9B9631A154FF097E354A411D5444196A182A0FFCBE63071"`,
		`,"size":11`, ``,
		`"height":30}}`, `"height":30},"data":"aGk="}`,
		`}]}`, `},{"number":2,"id":"2cb922ecae93d405c9b9631a154ff097e354a411d5444196a182a0ffcbe63071","mediaType":"image/png","size":11,"dimensions":{"width":40,"height":30}}]}`,
		`"images":[{`, `"images":{`,
		`,"dimensions":{"width":40,"height":30}`, ``,
		`{"width":40,"height":30}`, `"none"`,
		`{"width":40,"height":30}`, `null`,
		`"width":40`, `"width":0`,
		`,"height":30`, ``,
		`"height":30`, `"height":30,"depth":8`,
	)
}
