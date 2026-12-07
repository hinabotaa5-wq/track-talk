-- name: InsertAdminAction :exec
-- 運営の状態変更操作の記録（本体 #1379）。追記専用。
INSERT INTO admin_actions (id, actor_id, action, target_type, target_id, params, before_state, after_state, source)
VALUES (
    sqlc.arg(id), sqlc.arg(actor_id), sqlc.arg(action), sqlc.narg(target_type), sqlc.narg(target_id),
    sqlc.arg(params), sqlc.narg(before_state), sqlc.narg(after_state), sqlc.arg(source)
);
