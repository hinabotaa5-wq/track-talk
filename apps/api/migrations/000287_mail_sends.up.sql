-- 本体 #1998: メールの冪等キーを送信経路（Gmail SMTP／Resend）によらず DB の送信記録で守る。
-- キーを claim（claimed_at）してから送り、成功したら sent_at を付ける。失敗したら行を消して再送できるようにする。
-- 未送信の claim は10分で奪い直せる（送信中に落ちたプロセスの claim が残っても送れなくならないように）。
-- 行は7日で日次の storage cleanup が消す。
CREATE TABLE mail_sends (
    idempotency_key text PRIMARY KEY CHECK (length(idempotency_key) BETWEEN 1 AND 500),
    claimed_at timestamptz NOT NULL DEFAULT now(),
    sent_at timestamptz
);
ALTER TABLE mail_sends ENABLE ROW LEVEL SECURITY;
CREATE INDEX mail_sends_claimed_at ON mail_sends (claimed_at);
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE public.mail_sends TO track_talk_api;
    END IF;
END
$$;
