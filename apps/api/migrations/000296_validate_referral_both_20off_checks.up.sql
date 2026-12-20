-- migration 000295 で NOT VALID のまま付け直した5つの CHECK 制約を、既存行についても検証する（#2088）。
-- 制約の追加と検証は別の migration に分ける決まり（docs/cloud-run-deploy.md）の後半。
-- 新しい制約はいずれも旧制約を広げるだけ（20%・pending・granted の追加）で、
-- 旧制約を満たす既存行はすべて満たす。それでも違反行があったときにデプロイを
-- 止めないよう、制約ごとに検証し、違反があれば WARNING を残して未検証のままにする
-- （000290・000293 と同じ形）。
DO $$
DECLARE
    c record;
BEGIN
    FOR c IN
        SELECT * FROM (VALUES
            ('coaching_coupons', 'coaching_coupons_terms_check'),
            ('commerce_coupon_pairs', 'commerce_coupon_pairs_terms_check'),
            ('commerce_coupons', 'commerce_coupons_terms_check'),
            ('coaching_coupons', 'coaching_coupons_status_check'),
            ('commerce_referral_counts', 'commerce_referral_counts_status_check')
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
