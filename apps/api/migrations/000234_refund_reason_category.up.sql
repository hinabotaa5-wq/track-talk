-- 本体 #1594: 通常返金の報酬扱いを理由分類制にする。
-- reason_category: 'coach_or_undelivered'（コーチ起因または未提供）は従来どおり報酬を差し引く。
-- 'other'（運営者起因・利用者都合・未成年取消し等）は提供済み分の報酬を差し引かない。
-- NULL（既存行・Stripe ダッシュボード直接返金）は従来どおり差引き対象。
ALTER TABLE captured_payment_refunds ADD COLUMN reason_category text
 CHECK (reason_category IN ('coach_or_undelivered','other'));

-- 部分返金の按分減額は、差引き対象の返金（区分1または NULL）の成功累計だけで計算する。
CREATE OR REPLACE FUNCTION rebalance_captured_refund_earnings(p_source text, p_payment uuid, p_anchor uuid) RETURNS void LANGUAGE plpgsql SET search_path = 'public' AS $$
DECLARE
 total integer; cum integer; anchor uuid := p_anchor; e record; a record; target integer; net integer; delta integer; n integer;
BEGIN
 IF p_source = 'review' THEN
  SELECT amount_yen INTO total FROM review_payments WHERE id = p_payment;
 ELSIF p_source = 'consultation' THEN
  SELECT price_yen INTO total FROM coaching_consultations WHERE id = p_payment;
 END IF;
 IF total IS NULL OR total <= 0 THEN RETURN; END IF;
 IF EXISTS(SELECT 1 FROM captured_payment_refunds WHERE source = p_source AND payment_id = p_payment AND status = 'succeeded' AND amount_yen >= total) THEN
  RETURN;
 END IF;
 SELECT COALESCE(sum(amount_yen), 0)::integer INTO cum FROM captured_payment_refunds WHERE source = p_source AND payment_id = p_payment AND status = 'succeeded' AND reason_category IS DISTINCT FROM 'other';
 IF anchor IS NOT NULL AND EXISTS(SELECT 1 FROM captured_payment_refunds WHERE id = anchor AND reason_category = 'other') THEN
  anchor := NULL;
 END IF;
 IF anchor IS NULL THEN
  SELECT id INTO anchor FROM captured_payment_refunds WHERE source = p_source AND payment_id = p_payment AND status = 'succeeded' AND reason_category IS DISTINCT FROM 'other'
  ORDER BY succeeded_at DESC NULLS LAST, created_at DESC, id DESC LIMIT 1;
 END IF;
 FOR e IN SELECT ce.id, ce.coach_id, ce.amount_yen FROM coach_earnings ce WHERE
  (p_source = 'review' AND ce.source = 'review' AND ce.id IN (SELECT earning_id FROM review_payment_earning_links WHERE payment_id = p_payment)) OR
  (p_source = 'consultation' AND ce.source = 'consultation' AND ce.consultation_id = p_payment)
  ORDER BY ce.id FOR UPDATE
 LOOP
  target := (e.amount_yen::bigint * cum / total)::integer;
  SELECT COALESCE(sum(x.amount_yen), 0)::integer INTO net FROM coach_refund_adjustments x JOIN captured_payment_refunds f ON f.id = x.refund_id
  WHERE x.earning_id = e.id AND x.kind = 'refund_offset' AND f.status = 'succeeded' AND f.source = p_source AND f.payment_id = p_payment;
  delta := target - net;
  IF delta > 0 AND anchor IS NOT NULL THEN
   INSERT INTO coach_refund_adjustments(id, refund_id, earning_id, coach_id, amount_yen) VALUES (gen_random_uuid(), anchor, e.id, e.coach_id, delta)
   ON CONFLICT ON CONSTRAINT coach_refund_adjustments_operation_earning_key DO UPDATE SET amount_yen = coach_refund_adjustments.amount_yen + EXCLUDED.amount_yen;
  ELSIF delta < 0 THEN
   -- 失敗した返金の取り消しの端数で減らしすぎたときは、まだ適用していない相殺だけを減らす。適用済みの履歴は書き換えない。
   FOR a IN SELECT x.id, x.amount_yen, x.applied_yen FROM coach_refund_adjustments x JOIN captured_payment_refunds f ON f.id = x.refund_id
    WHERE x.earning_id = e.id AND x.kind = 'refund_offset' AND f.status = 'succeeded' AND f.source = p_source AND f.payment_id = p_payment
    AND NOT EXISTS(SELECT 1 FROM coach_refund_cancellations c WHERE c.adjustment_id = x.id)
    ORDER BY x.created_at DESC, x.id DESC FOR UPDATE OF x
   LOOP
    EXIT WHEN delta = 0;
    n := LEAST(-delta, a.amount_yen - GREATEST(a.applied_yen, 1));
    IF n > 0 THEN
     UPDATE coach_refund_adjustments SET amount_yen = amount_yen - n WHERE id = a.id;
     delta := delta + n;
    END IF;
   END LOOP;
  END IF;
 END LOOP;
END $$;
