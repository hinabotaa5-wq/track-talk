-- 円のカード払いの仮押さえ（manual capture）の期限を見張る（本体 B-1）。
-- capture_before: Stripe が返す仮押さえの期限（charge.payment_method_details.card.capture_before）。
--   日本のアカウントの円は多くのブランドで30日、American Express などは7日と、カードで違うので Stripe の値を使う。
--   読めなければ authorized_at + 7日 を入れる（短い方に倒す）。tick が返却前の仮押さえについて後から埋める。
-- auth_expiry_noticed_at: 期限が近いことを運営者へ知らせた印（1回だけ送る）。
ALTER TABLE review_payments
    ADD COLUMN capture_before timestamptz,
    ADD COLUMN auth_expiry_noticed_at timestamptz;

-- tick が毎分見る「返却前の仮押さえ」を引くための部分索引。
CREATE INDEX review_payments_authorized_idx ON review_payments (authorized_at) WHERE status = 'authorized';
