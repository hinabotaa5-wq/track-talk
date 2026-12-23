-- 000312 を戻す：追加した DELETE のポリシーだけを外す。
-- DELETE 権限は、本番では migration 外の付与で元からある可能性があるため外さない（000310 と同じ扱い）。
-- 掃除で消した行は戻らない（期限切れのコードと、実体が消えた動画の検査状態なので戻す必要もない）。
DROP POLICY IF EXISTS coach_email_login_codes_api_delete ON public.coach_email_login_codes;
