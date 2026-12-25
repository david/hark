# hark-android

An Android app for [hark](https://github.com/david/hark), a micro agent harness.
It talks to a running hark server over its HTTP API.

Nothing is built yet. The plan so far:

- The screens are in Kotlin, with Jetpack Compose.
- Connecting to the server and turning events into a conversation is done by
  hark's own Go packages, `client` and `client/conversation`, built for Android
  with gomobile. A Kotlin copy of them would drift from hark, whose event types
  change in place.
- A thin Go layer in this repository sits between the two and passes JSON.

The first step is a trial: one screen that shows a live session through the Go
client.
