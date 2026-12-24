-- 帰属キーとスナップショットを外す。報酬・送金の金額・status・payout_id は変えない。
-- UPDATE 権限は、本番では migration 外の付与で元からあるため外さない（000310・000312 と同じ扱い）。
DROP TRIGGER coach_payouts_remember_former_coach ON coach_payouts;
DROP TRIGGER coach_earnings_remember_former_coach ON coach_earnings;
DROP FUNCTION remember_former_coach_id();
DROP INDEX coach_payouts_former_coach_idx;
DROP INDEX coach_earnings_former_coach_idx;
ALTER TABLE coach_payouts
    DROP COLUMN former_coach_country,
    DROP COLUMN former_coach_name,
    DROP COLUMN former_coach_id;
ALTER TABLE coach_earnings
    DROP COLUMN former_coach_country,
    DROP COLUMN former_coach_name,
    DROP COLUMN former_coach_id;
