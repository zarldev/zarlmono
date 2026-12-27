-- +goose Up
-- A reference owns no payload. Revocation or expiry must not delete audit history.
CREATE TABLE tool_result_handles (
    handle TEXT PRIMARY KEY NOT NULL,
    history_id INTEGER NOT NULL UNIQUE REFERENCES tool_output_history(id) ON DELETE CASCADE,
    identity BLOB NOT NULL CHECK (length(identity) = 32),
    digest BLOB NOT NULL CHECK (length(digest) = 32),
    expires_at INTEGER NOT NULL
);

-- +goose Down
DROP TABLE tool_result_handles;
