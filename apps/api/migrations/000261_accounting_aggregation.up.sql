-- Issue #1754 (US-12b / A26): 会計集計・管理出力の記録補完と保持強制。
-- 追加型のみ。金額確定ロジック（返金配分・報酬額・税額）は変更しない。
-- 前受配分基礎は現行台帳どおり P-C（units.allocation_minor）のまま集計し、
-- 正本 §7.1 の P 基礎との食い違いは運営者判断の残件として分離する。

-- 注文記録の網羅性補完（§4-3）。既存行は NULL 許容で遡及不能分は
-- 集計・証拠検出で「未判定」として区別する。is_test と billing_state は
-- 既存の正本（commerce_orders / commerce_us_checkouts）から写す。
ALTER TABLE order_records
    ADD COLUMN is_test boolean NOT NULL DEFAULT false,
    ADD COLUMN coupon_face_currency text
        CHECK (coupon_face_currency IN ('JPY', 'USD', 'GBP')),
    ADD COLUMN base_currency text
        CHECK (base_currency IN ('JPY', 'USD', 'GBP')),
    ADD COLUMN base_price_minor bigint CHECK (base_price_minor >= 0),
    ADD COLUMN display_rate_micros bigint CHECK (display_rate_micros > 0),
    ADD COLUMN display_rate_month text
        CHECK (display_rate_month ~ '^[0-9]{4}-[0-9]{2}$'),
    ADD COLUMN billing_state text CHECK (billing_state ~ '^[A-Z]{2}$');
UPDATE order_records r SET is_test = o.is_test
FROM commerce_orders o WHERE o.order_id = r.order_id;
UPDATE order_records r SET billing_state = c.billing_state
FROM commerce_us_checkouts c WHERE c.order_id = r.order_id;
CREATE INDEX order_records_contracted_idx ON order_records (contracted_at);

-- 単位の返金時刻。前受残高の期首・期末導出に必要（従来は refunded 状態
-- 自体が単位へ反映されていなかった）。
ALTER TABLE order_record_units ADD COLUMN refunded_at timestamptz;

-- イベント補完: 返金理由区分、為替差損益の符号（amount_minor は絶対値の
-- まま）、コーチ報酬の帰属・算定基礎・支払期限。kind は chargeback と
-- 付随仕訳（売主課税・Wise 手数料・税納付）を追加する。
ALTER TABLE order_record_events
    ADD COLUMN reason_code text,
    ADD COLUMN sign smallint NOT NULL DEFAULT 1 CHECK (sign IN (-1, 1)),
    ADD COLUMN coach_id uuid,
    ADD COLUMN basis_minor bigint CHECK (basis_minor >= 0),
    ADD COLUMN due_on date;
ALTER TABLE order_record_events
    DROP CONSTRAINT order_record_events_kind_check;
ALTER TABLE order_record_events
    ADD CONSTRAINT order_record_events_kind_check CHECK (kind IN (
        'payment', 'delivery', 'expiry', 'refund', 'coupon_return',
        'tax_adjustment', 'coach_reward', 'stripe_fee', 'fx_difference',
        'payout', 'chargeback', 'seller_tax', 'wise_fee', 'tax_payment'))
    NOT VALID;
ALTER TABLE order_record_events
    ADD CONSTRAINT order_record_events_chargeback_object_check
        CHECK (kind <> 'chargeback' OR stripe_object_id IS NOT NULL) NOT VALID;
CREATE INDEX order_record_events_occurred_idx
    ON order_record_events (occurred_at, kind);

-- 月次照合の実行記録。差異の中身（Stripe オブジェクトID等）は保存せず、
-- 期間・件数・分類別件数だけを残す（個人情報を含めない）。
CREATE TABLE accounting_reconciliation_runs (
    id bigserial PRIMARY KEY,
    period_label text NOT NULL,
    period_start timestamptz NOT NULL,
    period_end timestamptz NOT NULL,
    executed_by uuid,
    line_count bigint NOT NULL CHECK (line_count >= 0),
    matched_count bigint NOT NULL CHECK (matched_count >= 0),
    diff_count bigint NOT NULL CHECK (diff_count >= 0),
    summary jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE accounting_reconciliation_runs ENABLE ROW LEVEL SECURITY;

-- 7年保持の強制（§5-4）: retain_until 到来前の取引記録は、権利行使削除・
-- 退会・定期削除・管理削除のいずれの経路でも消えないよう DB で止める。
-- 保持期限の短縮更新も止める。期限到来後の削除は通常どおり可能。
-- tracktalk.retention_delete='on' はテスト後始末と期限到来後の運用削除
-- 専用の明示迂回で、本番コードは設定しない（docs/us-accounting-aggregation.md）。
CREATE FUNCTION guard_order_record_retention() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF current_setting('tracktalk.retention_delete', true) = 'on' THEN
        RETURN COALESCE(NEW, OLD);
    END IF;
    IF TG_OP = 'DELETE' THEN
        IF OLD.retain_until > (now() AT TIME ZONE 'Asia/Tokyo')::date THEN
            RAISE EXCEPTION 'order record retained until %', OLD.retain_until
                USING ERRCODE = '23514',
                      CONSTRAINT = 'order_records_retention_guard';
        END IF;
        RETURN OLD;
    END IF;
    IF NEW.retain_until < OLD.retain_until THEN
        RAISE EXCEPTION 'retain_until must not be shortened'
            USING ERRCODE = '23514',
                  CONSTRAINT = 'order_records_retention_guard';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER order_records_retention_guard
    BEFORE DELETE OR UPDATE OF retain_until ON order_records
    FOR EACH ROW EXECUTE FUNCTION guard_order_record_retention();

CREATE FUNCTION guard_order_record_child_retention() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    retained_until date;
BEGIN
    IF current_setting('tracktalk.retention_delete', true) = 'on' THEN
        RETURN OLD;
    END IF;
    SELECT retain_until INTO retained_until
    FROM order_records WHERE order_id = OLD.order_id;
    IF retained_until IS NOT NULL
        AND retained_until > (now() AT TIME ZONE 'Asia/Tokyo')::date THEN
        RAISE EXCEPTION 'order record retained until %', retained_until
            USING ERRCODE = '23514',
                  CONSTRAINT = 'order_record_children_retention_guard';
    END IF;
    RETURN OLD;
END;
$$;
CREATE TRIGGER order_record_units_retention_guard
    BEFORE DELETE ON order_record_units
    FOR EACH ROW EXECUTE FUNCTION guard_order_record_child_retention();
CREATE TRIGGER order_record_events_retention_guard
    BEFORE DELETE ON order_record_events
    FOR EACH ROW EXECUTE FUNCTION guard_order_record_child_retention();
