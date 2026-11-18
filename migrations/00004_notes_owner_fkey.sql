-- +goose Up
-- +goose StatementBegin
SET lock_timeout = '5s';
SET statement_timeout = '30s';

-- Notes belong to users. This lives in its own migration so a project that
-- deletes the `notes` example removes this file together with 00002.
-- NOT VALID first, then VALIDATE. On a table that already holds data, run the
-- VALIDATE in a separate migration (or a NO TRANSACTION file) so reads are not
-- blocked while existing rows are checked. Here the table was created one
-- migration ago in the same release and is empty, so one transaction is safe.
ALTER TABLE notes
    ADD CONSTRAINT notes_owner_id_fkey FOREIGN KEY (owner_id) REFERENCES users (id) NOT VALID;
-- squawk-ignore constraint-missing-not-valid
ALTER TABLE notes VALIDATE CONSTRAINT notes_owner_id_fkey;
-- +goose StatementEnd

-- +goose Down
-- squawk-ignore ban-drop-constraint
ALTER TABLE notes DROP CONSTRAINT notes_owner_id_fkey;
