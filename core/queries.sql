-- name: InsertEvent :one
insert into events (type, data, metadata, recorded_at)
values (@type, @data, @metadata, @recorded_at)
returning position;

-- name: InsertTag :exec
insert into event_tags (tag, position)
values (@tag, @position);

-- name: InsertRuntimeMessage :exec
insert into runtime_messages (session_id, turn_id, direction, recorded_at, data)
values (@session_id, @turn_id, @direction, @recorded_at, @data);

-- name: InsertImage :exec
insert into images (id, media_type, data)
values (@id, @media_type, @data)
on conflict (id) do nothing;

-- name: GetImage :one
select media_type, data from images where id = @id;
