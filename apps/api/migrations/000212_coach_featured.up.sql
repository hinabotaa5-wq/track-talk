-- 特集コーチの指定を環境変数（COACHING_FEATURED_COACH_ID）から DB に移す（本体 #1193、運営者決定 2026-12-04）。
-- 特集の指定は coach_profiles の列で持ち、運営が管理画面から再デプロイなしで切り替えられるようにする。
-- is_featured が true の間は featured_order（1以上の並び順）が必須で、false の間は NULL に固定する（CHECK）。
-- 移行時点で本番の特集は松尾コーチ1名のみ。その行を特集に移し、移行前後で公開面の見え方を変えない。
-- 本番以外の環境では対象行が無いため backfill は0行でよい。
ALTER TABLE coach_profiles
    ADD COLUMN is_featured boolean NOT NULL DEFAULT false,
    ADD COLUMN featured_order integer,
    ADD CONSTRAINT coach_profiles_featured_order_positive CHECK (featured_order IS NULL OR featured_order > 0),
    ADD CONSTRAINT coach_profiles_featured_order_consistency CHECK (
        (is_featured AND featured_order IS NOT NULL) OR (NOT is_featured AND featured_order IS NULL)
    );

UPDATE coach_profiles
SET is_featured = true, featured_order = 1
WHERE profile_id = '15c6e322-d24e-45ee-85c9-3c332627b25f';
