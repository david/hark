-- +goose Up
-- rate-limit-observed.v1 is no longer stored: only the latest report matters, and it reaches followers live. The stored
-- ones would be replayed to them as if they were current.
delete from event_tags
where position in (select position from events where type = 'rate-limit-observed.v1');
delete from events
where type = 'rate-limit-observed.v1';
