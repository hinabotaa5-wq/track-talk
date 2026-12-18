-- migration 000292 で NOT VALID のまま付け直した cloudinary_retirements_purge_kind を、既存行についても検証する（本体 #2052）。
-- 制約の追加と検証は別の migration に分ける決まり（docs/cloud-run-deploy.md）の後半。
-- 新しい制約は旧制約に 'image/authenticated' を1つ足しただけで、旧制約を満たす既存行はすべて満たす。
-- それでも違反行があったときにデプロイを止めないよう、違反なら WARNING を残して未検証のままにする。
DO $$
BEGIN
    ALTER TABLE cloudinary_retirements VALIDATE CONSTRAINT cloudinary_retirements_purge_kind;
EXCEPTION WHEN check_violation THEN
    RAISE WARNING 'constraint cloudinary_retirements.cloudinary_retirements_purge_kind has existing violating rows; left NOT VALID';
END
$$;
