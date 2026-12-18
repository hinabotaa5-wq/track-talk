-- migration 000273 で NOT VALID のまま追加した5つの CHECK 制約を、既存行についても検証する（穴調査 2026-12-17 中・12-10）。
-- 制約の追加と検証は別の migration に分ける決まり（docs/cloud-run-deploy.md）の後半。
-- 既存行が満たさない場合でもデプロイを止めないよう、制約ごとに検証し、違反があれば WARNING を残して未検証のままにする
-- （db-migrate のログで分かる。違反行の扱いは運営判断で前進修正する）。
DO $$
DECLARE
    c record;
BEGIN
    FOR c IN
        SELECT * FROM (VALUES
            ('coaching_coupons', 'coaching_coupons_amount_yen_check'),
            ('coaching_coupons', 'coaching_coupons_terms_check'),
            ('commerce_coupon_pairs', 'commerce_coupon_pairs_terms_check'),
            ('commerce_coupons', 'commerce_coupons_terms_check')
        ) AS t(tbl, con)
    LOOP
        BEGIN
            EXECUTE format('ALTER TABLE %I VALIDATE CONSTRAINT %I', c.tbl, c.con);
        EXCEPTION WHEN check_violation THEN
            RAISE WARNING 'constraint %.% has existing violating rows; left NOT VALID', c.tbl, c.con;
        END;
    END LOOP;
END
$$;
