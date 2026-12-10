-- 000050 と同じ形で表とカラムを作り直す。
-- 注意：データは戻らない。コードの行は空になり、全員の coaching_demo は false に戻る。
-- 000050 以外の場所（ダッシュボード等）で付けた権限も戻らない。
ALTER TABLE public.profiles
    ADD COLUMN coaching_demo boolean NOT NULL DEFAULT false;

CREATE TABLE public.coaching_demo_codes (
    code text PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now(),
    used_by uuid REFERENCES public.profiles (id) ON DELETE SET NULL,
    used_at timestamptz,
    CHECK (code ~ '^[A-Z0-9]{8}$'),
    -- 使った人が退会しても、コードは使用済みのまま残す。
    CHECK (used_by IS NULL OR used_at IS NOT NULL)
);

ALTER TABLE public.coaching_demo_codes ENABLE ROW LEVEL SECURITY;
