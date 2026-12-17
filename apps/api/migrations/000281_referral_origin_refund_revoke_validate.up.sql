-- 000280 で NOT VALID 追加した起点の制約の検証（#1468 の分割決まり）。
ALTER TABLE coaching_referral_codes VALIDATE CONSTRAINT coaching_referral_code_origin;
