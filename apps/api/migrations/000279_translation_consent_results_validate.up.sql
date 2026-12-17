-- 000278 で NOT VALID 追加した制約の検証（#1468 の分割決まり）。
ALTER TABLE consent_logs VALIDATE CONSTRAINT consent_logs_judgment_result_check;
