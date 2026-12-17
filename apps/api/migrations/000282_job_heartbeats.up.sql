-- 定期ジョブ（1分ごとの coaching tick・日次 storage cleanup）の実行記録（本体 #1979）。
-- 開始・全段成功・失敗の時刻と連続失敗回数、運営者へ知らせた時刻を1ジョブ1行で持つ。
-- 停止の判定は last_started_at から数える。初期行の開始時刻は投入時刻にし、
-- migration 直後（初回実行前）に停止と誤報しないようにする。
CREATE TABLE job_heartbeats (
    job text PRIMARY KEY CHECK (job IN ('coaching_tick', 'storage_cleanup')),
    last_started_at timestamptz NOT NULL DEFAULT now(),
    last_succeeded_at timestamptz,
    last_failed_at timestamptz,
    consecutive_failures integer NOT NULL DEFAULT 0 CHECK (consecutive_failures >= 0),
    last_failed_stages text[] NOT NULL DEFAULT '{}',
    last_alerted_at timestamptz,
    alert_active boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE job_heartbeats ENABLE ROW LEVEL SECURITY;
INSERT INTO job_heartbeats (job) VALUES ('coaching_tick'), ('storage_cleanup');
