-- コーチの価格申請を運営が却下できるようにする（本体 #1551、運営者決定 2026-12-10）。
-- 000194 は「却下はしない方針（承認は確認・記録の場）」で rejected を置かなかったが、方針を変えて
-- 承認待ち（pending）の申請だけを却下（rejected）にできるようにする。遷移は pending → rejected のみ。
-- 却下しても有効価格（coach_prices）・受付状態・切り替え待ちの承認済み申請には影響しない。
-- 却下のあとはすぐに申請し直せる（承認待ちの部分ユニークインデックスは rejected 行に当たらない）。
-- 既存の行は書き換えない（滞留している承認待ちは、デプロイ後に運営が管理画面から却下する）。

ALTER TABLE coach_price_applications
    ADD COLUMN rejected_at timestamptz,
    ADD COLUMN rejected_by uuid REFERENCES profiles (id) ON DELETE SET NULL,
    -- 却下の理由（任意。コーチの価格画面に出る）。却下以外の状態では NULL。
    ADD COLUMN rejection_reason text;

ALTER TABLE coach_price_applications
    DROP CONSTRAINT coach_price_applications_status_check,
    DROP CONSTRAINT coach_price_applications_check,
    ADD CONSTRAINT coach_price_applications_status_check
        CHECK (status IN ('pending', 'approved', 'applied', 'withdrawn', 'superseded', 'rejected')),
    ADD CONSTRAINT coach_price_applications_check
        CHECK ((status IN ('pending', 'withdrawn', 'rejected')) = (approved_at IS NULL)),
    ADD CONSTRAINT coach_price_applications_rejected_at_check
        CHECK ((status = 'rejected') = (rejected_at IS NOT NULL)),
    ADD CONSTRAINT coach_price_applications_rejection_reason_check
        CHECK (status = 'rejected' OR rejection_reason IS NULL);
