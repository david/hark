-- +goose NO TRANSACTION
-- +goose Up
-- Dropping a table doesn't shrink the file. VACUUM can't run in a transaction, so it is a migration of its own: one
-- that fails or is cut off runs again at the next start. The checkpoint then empties the WAL, which VACUUM filled.
vacuum;
pragma wal_checkpoint(truncate);
