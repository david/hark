-- +goose Up
create table runtime_messages (
    id integer primary key autoincrement,
    session_id text not null,
    turn_id text,
    direction text not null check (direction in ('in', 'out')),
    recorded_at text not null,
    data blob not null
) strict;

create index runtime_messages_session on runtime_messages (session_id, id);
