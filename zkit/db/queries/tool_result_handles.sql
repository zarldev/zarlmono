-- name: AttachToolResultHandle :execrows
-- Same transaction, immediately after appending the immutable capture.
INSERT INTO tool_result_handles (handle, history_id, identity, digest, expires_at)
SELECT sqlc.arg(handle), h.id, sqlc.arg(identity), sqlc.arg(digest), sqlc.arg(expires_at)
FROM tool_output_history h JOIN sessions s ON s.id = h.session_id
WHERE h.id = last_insert_rowid() AND s.workspace = sqlc.arg(workspace)
AND h.session_id = sqlc.arg(session_id) AND h.task_id = sqlc.arg(task_id);

-- name: ReadToolResultHandle :one
SELECT h.output, r.digest, h.tool_name, h.execution_id, h.tool_call_id, r.expires_at
FROM tool_result_handles r JOIN tool_output_history h ON h.id = r.history_id
JOIN sessions s ON s.id = h.session_id
WHERE r.handle = ? AND r.identity = ? AND r.expires_at > ?
AND s.workspace = ? AND h.session_id = ? AND h.task_id = ?
AND h.dispatched = 1 AND h.success = 1 AND length(CAST(h.output AS BLOB)) <= 1048576;

-- name: RevokeToolResultHandle :execrows
DELETE FROM tool_result_handles WHERE handle = ? AND identity = ? AND history_id IN (
 SELECT h.id FROM tool_output_history h JOIN sessions s ON s.id = h.session_id
 WHERE s.workspace = ? AND h.session_id = ? AND h.task_id = ?
);
