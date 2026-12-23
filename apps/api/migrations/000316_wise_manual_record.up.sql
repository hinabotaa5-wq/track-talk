-- 既存の自動送金は NULL。運営者の退会後も会計記録を保持する。
ALTER TABLE coach_remittances ADD COLUMN recorded_by uuid;
CREATE UNIQUE INDEX coach_remittances_usd_wise_ref
 ON coach_remittances (btrim(external_reference))
 WHERE currency='USD' AND route='wise' AND btrim(external_reference)<>'';
