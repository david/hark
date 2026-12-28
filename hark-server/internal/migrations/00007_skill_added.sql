-- +goose Up
-- skill-read.v1 becomes skill-added.v1 with hark skill read becoming hark skill
-- add; its data is unchanged.
update events
set type = 'skill-added.v1'
where type = 'skill-read.v1';
