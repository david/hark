---
name: event-modeling
description: How to define, name and tag events and their property types in hark.
metadata:
  internal: true
---

# Event modeling

The user's database is never deleted. Events on `main` change in place, always
(`doc/overview.md`, Event sourcing):

- Change an event type, or a type it uses, in place, only when the change
  belongs to that event's own fact: a property it always should have had, or a
  wrong type. Never to make a reader or projection easier. Don't add a `.v2`.
  The commit message says why the change belongs to that event. The same
  commit adds a migration that rewrites the stored events to match, for
  example adding the new property with its value to every past event. Never
  edit a migration that's on `main`.
- A migration that rewrites events is a goose SQL migration in `hark-server/internal/migrations/`
  that updates the `data` JSON of one event type with SQLite's JSON functions:

      -- +goose Up
      update events
      set data = cast(json_insert(cast(data as text), '$.effort', 'none') as blob)
      where type = 'session-created.v1';

  `data` is a blob in a strict table, so cast it to text for the JSON function
  and back to blob. Use `json_set` to change a value and `json_remove` to
  drop one. Test the migration on events written by the old code.
  The migration may only write a value that is true for every past event,
  worked out from stored data or known for certain, such as the explicit
  `none`. Never fill in a plausible guess: it would be stored as if recorded.
- Before applying pending migrations the server backs up the database next to
  it as `<db>.bak-<version>-<time>`, and a failed backup stops it. After the
  migrations succeed it keeps the 3 newest backups and removes older ones, so
  a bad migration can be undone from the backup. To restore, stop the server,
  delete `<db>-wal` and `<db>-shm`, then copy the backup over the database.
- Stored type names are hand-written and kebab-case, ending in `.v1`, independent of
  the Go name. JSON members are camelCase.
- An event's data goes to clients as it is stored, so changing an event changes the
  API. A new type gets its name in `hark-api/events.go`, its fields there only once a
  client reads them, and an event in `writeLog` of
  `hark-server/internal/server/recorded_test.go`. The same
  commit writes the recordings anew:
  `./check hark-server ./internal/server -run AsRecorded -update`, then the same with
  `hark-client .` and `hark-cli ./cmd/hark`.
- Name events for what happened, in the past tense, never a generic "updated".
- An event of which only the latest matters may be transient: published to
  followers, never stored (`doc/overview.md`, Event sourcing). It needs no
  migration when it changes.
- Each event records one fact, and no two events carry the same fact. A new
  kind of fact gets its own event, not a new property on an existing one.
- Properties are parsed types that can only hold valid values, and all are
  required. Data that's sometimes absent goes in its own event, except
  for the explicit-absent convention and the tag rules in `doc/overview.md`, Event sourcing.
  Add any new exception there.
