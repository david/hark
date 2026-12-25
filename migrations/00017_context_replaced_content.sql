-- +goose Up
-- context-replaced.v1 holds what the context was replaced with in content: a text, or since now a runtime session.
-- Every past one was replaced with a text. -> keeps each value as it is written, so no number or text changes.
update events
set data = cast(json_object(
    'sessionId', json_extract(cast(data as text), '$.sessionId'),
    'upTo', json(cast(data as text) -> '$.upTo'),
    'content', json_object('text', json(cast(data as text) -> '$.text')),
    'usage', json(cast(data as text) -> '$.usage'),
    'costUsd', json(cast(data as text) -> '$.costUsd')
) as blob)
where type = 'context-replaced.v1';
