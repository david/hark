-- +goose Up
-- A message's images are stored here, apart from the events, which hold only their references.
create table if not exists images (
    id text primary key,
    media_type text not null,
    data blob not null
) strict, without rowid;

-- Messages received before images existed had none.
update events
set data = cast(json_insert(cast(data as text), '$.images', json('[]')) as blob)
where type = 'message-received.v1'
  and json_type(cast(data as text), '$.images') is null;
