-- 000206 で作ったトリガーと関数だけを消す。列（wise_identity_verified_at）とデータには触れない。
DROP TRIGGER IF EXISTS expire_coach_wise_identity ON public.profiles;
DROP TRIGGER IF EXISTS expire_wise_identity ON public.coach_profiles;
DROP FUNCTION IF EXISTS public.expire_coach_wise_identity_on_nickname();
DROP FUNCTION IF EXISTS public.expire_coach_wise_identity();
