-- +goose Up
-- hark no longer knows what a compaction is: a program compacts a copy of a session's runtime session, and the server
-- replaces the context with it. -> keeps each value as it is written, so no number changes.

-- A compacted fork that hark had made becomes what it did: it replaced the context, up to where its compaction said it
-- covers the log. The compaction's trigger, its size before and the fork's running cost total go: they are only in the
-- backup.
update events
set type = 'context-replaced.v1', data = cast(json_object(
    'sessionId', json_extract(cast(data as text), '$.sessionId'),
    'upTo', json((
        select cast(started.data as text) -> '$.coversTo'
        from events started
        where started.type = 'compaction-started.v1'
            and started.position < events.position
            and json_extract(cast(started.data as text), '$.sessionId') = json_extract(cast(events.data as text), '$.sessionId')
        order by started.position desc
        limit 1
    )),
    'content', json_object('runtimeSessionId', json_extract(cast(data as text), '$.fork.runtimeSessionId')),
    'usage', json(cast(data as text) -> '$.fork.usage'),
    'costUsd', json(cast(data as text) -> '$.fork.costUsd')
) as blob)
where type = 'session-compacted.v1' and json_type(cast(data as text), '$.fork') = 'object';

-- What ran on such a fork ran on a replacement.
update events
set data = cast(json_set(cast(data as text), '$.start', 'replacement') as blob)
where type = 'runtime-session-bound.v1' and json_extract(cast(data as text), '$.start') = 'compaction';

-- The rest of a compaction, and Claude Code compacting by itself in a turn, stay in the log as history that the server
-- doesn't read: client events, which are tagged with their session alone.
delete from event_tags
where tag like 'turn:%' and position in (select position from events where type = 'session-compacted.v1');
update events
set type = 'client:' || replace(type, '.v1', ''), data = cast(json_object(
    'sessionId', json_extract(cast(data as text), '$.sessionId'),
    'payload', json(json_remove(cast(data as text), '$.sessionId', '$.fork'))
) as blob)
where type in ('compaction-requested.v1', 'compaction-started.v1', 'compaction-failed.v1', 'session-compacted.v1');
