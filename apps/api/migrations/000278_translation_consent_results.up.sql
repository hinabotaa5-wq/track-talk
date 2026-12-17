-- 翻訳同意（#1955）: consent_logs に declined / withdrawn を記録できるようにする。
-- kind=translation の最新行が同意状態を表す（consented / declined / withdrawn）。
-- 制約追加と検証は分ける決まり（#1468）のため、ここでは NOT VALID で追加し、
-- 検証は 000279 で行う。
ALTER TABLE consent_logs DROP CONSTRAINT consent_logs_judgment_result_check;
ALTER TABLE consent_logs ADD CONSTRAINT consent_logs_judgment_result_check
    CHECK (judgment_result IN ('consented', 'declined', 'withdrawn', 'adult', 'underage')) NOT VALID;
