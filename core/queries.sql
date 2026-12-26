-- name: InsertEvent :one
insert into events (type, data, metadata, recorded_at)
values (@type, @data, @metadata, @recorded_at)
returning position;

-- name: InsertTag :exec
insert into event_tags (tag, position)
values (@tag, @position);

-- name: InsertImage :exec
insert into images (id, media_type, data)
values (@id, @media_type, @data)
on conflict (id) do nothing;

-- name: GetImage :one
select media_type, data from images where id = @id;

-- name: InsertRunner :exec
insert into runners (id, session_id, secret_sum, boot, pid, started, leader, runtime_session)
values (@id, @session_id, @secret_sum, @boot, @pid, @started, @leader, @runtime_session);

-- name: ListRunners :many
select * from runners order by id;

-- name: DeleteRunner :exec
delete from runners where id = @id;

-- name: SetRunnerSeq :exec
update runners set last_seq = @last_seq where id = @id;

-- name: SetRunnerRuntimeSession :exec
update runners set runtime_session = @runtime_session where id = @id;

-- name: InsertProcessGroup :exec
insert or replace into process_groups (runner_id, tool_call_id, session_id, boot, pid, started, leader)
values (@runner_id, @tool_call_id, @session_id, @boot, @pid, @started, @leader);

-- name: ListProcessGroups :many
select * from process_groups;

-- name: EndProcessGroup :exec
update process_groups set ended = 1 where runner_id = @runner_id and tool_call_id = @tool_call_id;

-- name: DeleteProcessGroup :exec
delete from process_groups where runner_id = @runner_id and tool_call_id = @tool_call_id;

-- name: InsertSessionToken :exec
insert into session_tokens (sum, session_id) values (@sum, @session_id);

-- name: ListSessionTokens :many
select * from session_tokens;

-- name: DeleteSessionToken :exec
delete from session_tokens where sum = @sum;

-- name: InsertOpenTurn :exec
insert into open_turns (turn_id) values (@turn_id);

-- name: ListOpenTurns :many
select * from open_turns;

-- name: SetOpenTurnRunner :exec
update open_turns set runner_id = @runner_id where turn_id = @turn_id;

-- name: SetOpenTurnStopped :exec
update open_turns set stopped_by = @stopped_by where turn_id = @turn_id;

-- name: DeleteOpenTurn :exec
delete from open_turns where turn_id = @turn_id;

-- name: ServedFile :one
select cast(coalesce(max(file), '') as text) as file from served_file;

-- name: SetServedFile :exec
insert into served_file (only, file) values (1, @file) on conflict do update set file = excluded.file;

-- name: DeleteRunners :exec
delete from runners;

-- name: DeleteProcessGroups :exec
delete from process_groups;

-- name: DeleteOpenTurns :exec
delete from open_turns;

-- name: DeleteSessionTokens :exec
delete from session_tokens;
