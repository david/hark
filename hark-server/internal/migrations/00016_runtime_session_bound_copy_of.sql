-- +goose Up
-- runtime-session-bound.v1 gains copyOf: the runtime session that the turn copied to make this one. No past turn copied
-- one: a compacted copy was made by its compaction.
update events
set data = cast(json_insert(cast(data as text), '$.copyOf', 'none') as blob)
where type = 'runtime-session-bound.v1';
