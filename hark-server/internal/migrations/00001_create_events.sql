-- +goose Up
create table events (
    position integer primary key autoincrement,
    type text not null,
    data blob not null,
    metadata blob not null,
    recorded_at text not null
) strict;

create index events_type_position on events (type, position);

create table event_tags (
    tag text not null,
    position integer not null references events (position),
    primary key (tag, position)
) strict, without rowid;

create index event_tags_position on event_tags (position, tag);
