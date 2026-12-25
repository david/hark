-- +goose Up
-- The raw stream between hark and claude, which nothing read. The index goes with the table.
drop table if exists runtime_messages;
