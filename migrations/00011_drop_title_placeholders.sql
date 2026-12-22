-- +goose Up
-- session-titled.v1 loses its placeholder: the titles hark made up, "Untitled session N", are deleted, so a session
-- that never got a title has none, and a chosen title keeps its event, its metadata and its tags.
delete from event_tags
where position in (
    select position from events
    where type = 'session-titled.v1' and json_type(cast(data as text), '$.placeholder') = 'integer'
);
delete from events
where type = 'session-titled.v1' and json_type(cast(data as text), '$.placeholder') = 'integer';
update events
set data = cast(json_remove(cast(data as text), '$.placeholder') as blob)
where type = 'session-titled.v1';
