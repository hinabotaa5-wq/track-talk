-- 運営の状態変更操作の実行者と履歴（本体 #1379、防御監査 ACC-FULL-22）。
-- 運営が状態を変える操作（/admin 配下の書き込み系）を、誰が・何を・どれに・いつ・前後の状態で1件ずつ残す。
-- 追記専用。トグル（止める→戻す→止める）でも前の記録は消えない。形は coaching_access_logs（000058）に揃える:
--   実行者・対象に外部キーを張らない（退会などで元の行が消えても記録は残す。ON DELETE SET NULL は
--   更新になり下の変更禁止トリガーとぶつかるため使わない）。更新と削除はトリガーで止める。
-- source:
--   handler … 操作のトランザクションの中で書いた記録（前後の状態つき。履歴が書けなければ操作ごと取り消す）
--   request … 成功した運営の書き込みリクエストを、応答のあとに記録したもの（前後の状態なし。外部への
--             返金・送金などを巻き戻せない操作を含むため、書けなかったときは操作は成功のままログに警告を残す）
CREATE TABLE admin_actions (
    id uuid PRIMARY KEY,
    actor_id uuid NOT NULL,
    action text NOT NULL CHECK (char_length(action) BETWEEN 1 AND 200),
    target_type text CHECK (target_type IS NULL OR char_length(target_type) BETWEEN 1 AND 100),
    target_id text CHECK (target_id IS NULL OR char_length(target_id) BETWEEN 1 AND 200),
    params jsonb NOT NULL DEFAULT '{}'::jsonb,
    before_state jsonb,
    after_state jsonb,
    source text NOT NULL CHECK (source IN ('handler', 'request')),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX admin_actions_target_idx ON admin_actions (target_type, target_id, created_at DESC);
CREATE INDEX admin_actions_actor_idx ON admin_actions (actor_id, created_at DESC);

ALTER TABLE admin_actions ENABLE ROW LEVEL SECURITY;

CREATE FUNCTION admin_actions_immutable() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'admin_actions は変更・削除できません';
END;
$$ LANGUAGE plpgsql SET search_path = public;

CREATE TRIGGER admin_actions_immutable
    BEFORE UPDATE OR DELETE ON admin_actions
    FOR EACH ROW EXECUTE FUNCTION admin_actions_immutable();

-- 公開 API の実行ロール（本番で運営者が作成済み）には、書き込みと読み取りだけを与え、変更・削除は与えない。
-- 000200・000204 と同じく、ロールが無い環境（手元・CI）では何もしない。
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT SELECT, INSERT ON public.admin_actions TO track_talk_api;
        REVOKE UPDATE, DELETE, TRUNCATE ON public.admin_actions FROM track_talk_api;
    END IF;
END $$;
