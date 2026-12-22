-- +goose Up
-- notify-subscribed.v1 becomes subscribed.v1: notifies is the subscriber, now
-- also tagged by its role, and notify is the list of events.
insert into event_tags (tag, position)
select 'subscriber:' || json_extract(cast(data as text), '$.notifies'), position
from events
where type = 'notify-subscribed.v1';

update events
set type = 'subscribed.v1',
    data = cast(json_object(
        'sessionId', json_extract(cast(data as text), '$.sessionId'),
        'subscriber', json_extract(cast(data as text), '$.notifies'),
        'events', json(json_extract(cast(data as text), '$.notify'))
    ) as blob)
where type = 'notify-subscribed.v1';
