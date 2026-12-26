-- +goose Up
-- What a server that starts must know of the processes that the last one left running. None of it is history, so it isn't
-- in the events. A process is named by its boot, PID and start time, as a PID alone may since belong to another.

-- A runner's row is there before the runner does anything, until its process is gone. last_seq is its last record that
-- became an event, written with that event.
create table if not exists runners (
    id text primary key,
    session_id text not null,
    secret_sum blob not null,
    boot text not null,
    pid integer not null,
    started integer not null,
    leader integer not null,
    runtime_session text not null,
    last_seq integer not null default 0
) strict, without rowid;

-- A session's process groups: its runner's runtime, whose tool_call_id is empty, and its commands. One whose command has
-- ended is there for what that left running.
create table if not exists process_groups (
    runner_id text not null,
    tool_call_id text not null,
    session_id text not null,
    boot text not null,
    pid integer not null,
    started integer not null,
    leader integer not null,
    ended integer not null default 0,
    primary key (runner_id, tool_call_id)
) strict, without rowid;

-- The tokens of the sessions' commands, as their sha256.
create table if not exists session_tokens (
    sum blob primary key,
    session_id text not null
) strict, without rowid;

-- The turns that go on, from their start's event to their end's. runner_id is empty while no runner was given it, so that
-- another server can still give it to one, and stopped_by is who interrupted it, as in an event's metadata.
create table if not exists open_turns (
    turn_id text primary key,
    runner_id text not null default '',
    stopped_by text not null default ''
) strict, without rowid;

-- The database file that the rows above were written in. A copy of it has them too, and its server must leave the
-- processes alone, which are another server's.
create table if not exists served_file (
    only integer primary key check (only = 1),
    file text not null
) strict;
