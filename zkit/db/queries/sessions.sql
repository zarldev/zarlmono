-- name: GetSession :one
SELECT id, workspace, label, agent_name, provider, model, context_json, pending_json, last_usage_json, diff_bodies_json, created_at, updated_at, plan_json, message_count, pinned, pinned_at, changed_file_count, plan_completed_count, plan_total_count, label_manual, mcp_activations_json
FROM sessions WHERE id = ?;

-- name: ListSessionsByWorkspace :many
SELECT id, workspace, label, agent_name, provider, model, context_json, pending_json, last_usage_json, diff_bodies_json, created_at, updated_at, plan_json, message_count, pinned, pinned_at, changed_file_count, plan_completed_count, plan_total_count, label_manual, mcp_activations_json
FROM sessions
WHERE workspace = ?
ORDER BY updated_at DESC;

-- name: ListSessionSummariesByWorkspace :many
SELECT id, workspace, label, label_manual, agent_name, provider, model, created_at, updated_at, message_count,
       pinned, pinned_at, changed_file_count, plan_completed_count, plan_total_count,
       CASE WHEN pending_json IS NOT NULL AND TRIM(pending_json) NOT IN ('', '[]', 'null') THEN 1 ELSE 0 END AS has_draft,
       CASE WHEN EXISTS (SELECT 1 FROM session_transcripts st WHERE st.session_id = sessions.id) THEN 1 ELSE 0 END AS has_transcript
FROM sessions
WHERE workspace = ?
ORDER BY pinned DESC, pinned_at DESC, updated_at DESC;

-- name: ListAllSessionSummaries :many
SELECT id, workspace, label, label_manual, agent_name, provider, model, created_at, updated_at, message_count,
       pinned, pinned_at, changed_file_count, plan_completed_count, plan_total_count,
       CASE WHEN pending_json IS NOT NULL AND TRIM(pending_json) NOT IN ('', '[]', 'null') THEN 1 ELSE 0 END AS has_draft,
       CASE WHEN EXISTS (SELECT 1 FROM session_transcripts st WHERE st.session_id = sessions.id) THEN 1 ELSE 0 END AS has_transcript
FROM sessions
ORDER BY pinned DESC, pinned_at DESC, updated_at DESC, id ASC;

-- name: UpsertSession :exec
INSERT INTO sessions (
    id, workspace, label, label_manual, agent_name, provider, model,
    context_json, pending_json, last_usage_json, diff_bodies_json, plan_json, message_count,
    created_at, updated_at, changed_file_count, plan_completed_count, plan_total_count,
    mcp_activations_json
) VALUES (
    ?, ?, ?, ?, ?, ?,
    ?, ?, ?, ?, ?, ?, ?,
    ?, ?, ?, ?, ?, ?
)
ON CONFLICT (id) DO UPDATE SET
    label            = excluded.label,
    label_manual     = excluded.label_manual,
    agent_name       = excluded.agent_name,
    provider         = excluded.provider,
    model            = excluded.model,
    context_json     = excluded.context_json,
    pending_json     = excluded.pending_json,
    last_usage_json  = excluded.last_usage_json,
    diff_bodies_json = excluded.diff_bodies_json,
    plan_json        = excluded.plan_json,
    message_count    = excluded.message_count,
    updated_at           = excluded.updated_at,
    changed_file_count   = excluded.changed_file_count,
    plan_completed_count = excluded.plan_completed_count,
    plan_total_count     = excluded.plan_total_count,
    mcp_activations_json = excluded.mcp_activations_json;
-- name: SaveSessionDraft :exec
INSERT INTO sessions (
    id, workspace, label, label_manual, agent_name, provider, model,
    context_json, pending_json, last_usage_json, diff_bodies_json, plan_json,
    message_count, created_at, updated_at
) VALUES (
    ?, ?, ?, ?, ?, ?, ?,
    '[]', ?, '{}', '{}', '{}',
    0, ?, ?
)
ON CONFLICT(id) DO UPDATE SET
    pending_json = excluded.pending_json;

-- name: ClearSessionDraft :exec
UPDATE sessions SET pending_json = '[]' WHERE id = ?;

-- name: RenameSession :exec
UPDATE sessions
SET label = ?, label_manual = 1
WHERE id = ?;

-- name: SetSessionPinned :exec
UPDATE sessions
SET pinned = ?, pinned_at = ?
WHERE id = ?;


-- name: DeleteSession :exec
DELETE FROM sessions WHERE id = ?;

-- name: ClearMatchingSessionSelection :exec
DELETE FROM settings
WHERE key = sqlc.arg(setting_key) AND value = sqlc.arg(session_id)
  AND workspace = sqlc.arg(workspace) AND workspace <> '';

-- name: DeleteWorkspaceSession :execrows
DELETE FROM sessions WHERE id = ? AND workspace = ? AND workspace <> '';

-- name: RenameSessionIfUnchanged :execrows
UPDATE sessions SET label = sqlc.arg(new_label), label_manual = 1
WHERE id = sqlc.arg(id) AND workspace = sqlc.arg(workspace) AND workspace <> ''
  AND label = sqlc.arg(old_label) AND label_manual = sqlc.arg(old_manual);

-- name: SetSessionPinIfUnchanged :execrows
UPDATE sessions SET pinned = sqlc.arg(new_pin), pinned_at = sqlc.narg(new_time)
WHERE id = sqlc.arg(id) AND workspace = sqlc.arg(workspace) AND workspace <> ''
  AND pinned = sqlc.arg(old_pin) AND COALESCE(pinned_at, 0) = CAST(sqlc.arg(old_time) AS INTEGER);

-- name: DeleteEmptySession :exec
-- Empty == default context/pending. Used to clean up a draft-only session
-- whose composer content was cleared before any canonical turn was persisted.
DELETE FROM sessions
WHERE id = ? AND context_json = '[]' AND pending_json = '[]'
  AND mcp_activations_json = ''
  AND NOT EXISTS (SELECT 1 FROM session_transcripts WHERE session_id = sessions.id)
  AND NOT EXISTS (SELECT 1 FROM session_checkpoints WHERE session_id = sessions.id)
  AND NOT EXISTS (SELECT 1 FROM session_branches WHERE session_id = sessions.id);

-- name: UpsertSessionTranscriptMetadata :exec
-- A transcript-only save may create the parent row, but on conflict it updates
-- only metadata derived from the canonical human thread. Context, draft,
-- workspace state, pinning, and terminal context metadata are preserved.
INSERT INTO sessions (
    id, workspace, label, label_manual, agent_name, provider, model,
    context_json, pending_json, last_usage_json, diff_bodies_json, plan_json,
    message_count, created_at, updated_at
) VALUES (
    ?, ?, ?, ?, ?, ?, ?,
    '[]', '[]', 'null', '{}', 'null',
    ?, ?, ?
)
ON CONFLICT(id) DO UPDATE SET
    label         = excluded.label,
    label_manual  = excluded.label_manual,
    agent_name    = excluded.agent_name,
    provider      = excluded.provider,
    model         = excluded.model,
    message_count = excluded.message_count,
    updated_at    = excluded.updated_at;
