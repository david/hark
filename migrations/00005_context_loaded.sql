-- +goose Up
-- skills-cataloged.v1 becomes context-loaded.v1. The skill files' hashes were
-- never recorded, and neither were the instruction files.
update events
set type = 'context-loaded.v1',
    data = cast(json_object(
        'sessionId', json_extract(cast(data as text), '$.sessionId'),
        'files', 'unknown',
        'skills', json((
            select json_group_array(json_object(
                'name', json_extract(skill.value, '$.name'),
                'path', json_extract(skill.value, '$.path'),
                'sha256', 'unknown'))
            from json_each(cast(events.data as text), '$.skills') as skill
        ))
    ) as blob)
where type = 'skills-cataloged.v1';
