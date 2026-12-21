-- migration 000299 で NOT VALID のまま付けた order_records_coupon_source_check を、既存行についても検証する（#2160）。
-- 制約の追加と検証は別の migration に分ける決まり（docs/cloud-run-deploy.md）の後半。
-- 新しい制約は旧制約を広げるだけで、旧制約を満たす既存行はすべて満たす。それでも違反行があったときに
-- デプロイを止めないよう、違反があれば WARNING を残して未検証のままにする（000296 と同じ形）。
DO $$
BEGIN
    BEGIN
        ALTER TABLE order_records VALIDATE CONSTRAINT order_records_coupon_source_check;
    EXCEPTION WHEN check_violation THEN
        RAISE WARNING 'constraint order_records.order_records_coupon_source_check has existing violating rows; left NOT VALID';
    END;
END
$$;
