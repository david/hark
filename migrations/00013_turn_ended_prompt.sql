-- +goose Up
-- turn-ended.v1 gains prompt: whether the runtime is known to have received the turn's messages. That was never
-- recorded for a past turn, and one that ended without an answer may or may not have reached it.
update events
set data = cast(json_insert(cast(data as text), '$.prompt', 'unknown') as blob)
where type = 'turn-ended.v1';
