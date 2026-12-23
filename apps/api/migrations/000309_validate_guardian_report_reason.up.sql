-- 000308 で広げた通報理由の制約を、既存行に対して検証する。
ALTER TABLE reports VALIDATE CONSTRAINT reports_reason_check;
