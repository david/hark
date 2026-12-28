-- +goose Up
-- session-compacted.v1 gains the fork a compaction made. Every past one was Claude Code compacting its own context
-- during a turn, so none has a fork.
update events
set data = cast(json_insert(cast(data as text), '$.fork', 'none') as blob)
where type = 'session-compacted.v1';
