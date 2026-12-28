-- +goose Up
-- Sessions made before effort existed ran at the model's own default.
update events
set data = cast(json_insert(cast(data as text), '$.effort', 'default') as blob)
where type = 'session-created.v1'
  and json_type(cast(data as text), '$.effort') is null;
