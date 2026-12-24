-- migration 000314 で NOT VALID のまま付け直した coach_payouts の2制約
-- （coach_payouts_method_check・coach_payouts_paid_check）を、既存行についても検証する（本体 #2407）。
-- 制約の追加と検証は別の migration に分ける決まり（docs/cloud-run-deploy.md）の後半。
-- 000314 の新しい制約は旧制約を広げただけ（manual の追加）なので既存行はすべて満たす見込み。
-- 違反行が1件でもあればこの migration は失敗し、デプロイが止まる。デプロイ前に本番で違反件数を
-- 読み取りで確かめ、0件でなければ流さない（データを直して通さない）。
ALTER TABLE coach_payouts VALIDATE CONSTRAINT coach_payouts_method_check;
ALTER TABLE coach_payouts VALIDATE CONSTRAINT coach_payouts_paid_check;
