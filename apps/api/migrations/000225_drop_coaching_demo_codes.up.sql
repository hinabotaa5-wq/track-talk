-- 添削デモの招待コードとデモ参加フラグを撤去する（本体 #1546、運営者決定 2026-12-10）。
-- 開業前の決済なしデモ用（000050 で追加）。スタンダードは決済で誰でも申し込めるようになり、
-- パーソナル指導は全員一律で閉じたため、どちらも参照するコードがなくなった。
-- 発行の運営履歴（admin_actions の demo_code.create 行）は別の表なので消えない。
DROP TABLE public.coaching_demo_codes;
ALTER TABLE public.profiles DROP COLUMN coaching_demo;
