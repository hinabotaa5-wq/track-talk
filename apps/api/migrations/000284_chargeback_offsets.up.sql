-- 本体 #1982: チャージバック確定（lost）時のコーチ起因判定と報酬差引き（kind='chargeback_offset'）。
-- 既存表への CHECK は NOT VALID で追加し、検証は 000285 に分ける（#1468）。
-- chargeback_holds: 判定から7日（168時間）と、未解決の異議がある間は、相殺の適用も対象報酬の送金も止める。
CREATE TABLE dispute_coach_determinations (
 id uuid PRIMARY KEY,
 dispute_id text NOT NULL REFERENCES fraud_disputes(dispute_id),
 coach_id uuid REFERENCES profiles(id) ON DELETE SET NULL,
 responsible boolean NOT NULL,
 reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 1000),
 dispute_yen bigint NOT NULL CHECK(dispute_yen>=0),
 offset_yen bigint NOT NULL DEFAULT 0 CHECK(offset_yen>=0),
 created_at timestamptz NOT NULL DEFAULT now(),
 notified_at timestamptz,
 objection text CHECK(length(btrim(objection)) BETWEEN 1 AND 1000),
 objected_at timestamptz,
 resolved_at timestamptz,
 resolution text,
 reversed_at timestamptz,
 reversal_reason text
);
ALTER TABLE dispute_coach_determinations ENABLE ROW LEVEL SECURITY;
CREATE UNIQUE INDEX dispute_coach_active ON dispute_coach_determinations(dispute_id) WHERE reversed_at IS NULL;
CREATE INDEX dispute_coach_history ON dispute_coach_determinations(coach_id,created_at DESC);
ALTER TABLE coach_refund_adjustments
 ADD COLUMN determination_id uuid REFERENCES dispute_coach_determinations(id),
 DROP CONSTRAINT coach_refund_adjustments_kind_check,
 DROP CONSTRAINT coach_refund_adjustments_source_check,
 ADD CONSTRAINT coach_offset_kind CHECK(kind IN ('refund_offset','support_clawback','compensation_recovery','chargeback_offset')) NOT VALID,
 ADD CONSTRAINT coach_offset_source CHECK(CASE
 WHEN kind='support_clawback' THEN refund_id IS NULL AND determination_id IS NULL
 WHEN kind='chargeback_offset' THEN refund_id IS NULL AND determination_id IS NOT NULL
 WHEN kind='compensation_recovery' THEN num_nonnulls(refund_id,determination_id)=1
 ELSE refund_id IS NOT NULL AND determination_id IS NULL END) NOT VALID;
CREATE UNIQUE INDEX coach_offset_once ON coach_refund_adjustments(determination_id,earning_id) WHERE kind='chargeback_offset';
ALTER TABLE coach_refund_cancellations ALTER COLUMN refund_id DROP NOT NULL,
 ADD COLUMN determination_id uuid REFERENCES dispute_coach_determinations(id),
 ADD CONSTRAINT cancellation_source CHECK(num_nonnulls(refund_id,determination_id)=1) NOT VALID;
ALTER TABLE coach_refund_compensations ALTER COLUMN refund_id DROP NOT NULL,
 ADD COLUMN determination_id uuid REFERENCES dispute_coach_determinations(id),
 ADD CONSTRAINT compensation_source CHECK(num_nonnulls(refund_id,determination_id)=1) NOT VALID;

CREATE VIEW chargeback_holds WITH (security_invoker=true) AS
 SELECT a.id AS adjustment_id,a.earning_id FROM coach_refund_adjustments a
 JOIN dispute_coach_determinations d ON a.determination_id=d.id
 WHERE a.kind='chargeback_offset' AND d.reversed_at IS NULL AND
 (d.notified_at IS NULL OR now()<d.notified_at+interval '168 hours' OR (d.objection IS NOT NULL AND d.resolved_at IS NULL));
CREATE OR REPLACE FUNCTION reverse_coach_refund_applications(target uuid) RETURNS void LANGUAGE plpgsql SET search_path = public AS $$
DECLARE x record; recovery uuid;
BEGIN
 FOR x IN SELECT p.id,p.adjustment_id,p.amount_yen,a.refund_id,a.determination_id,a.coach_id FROM coach_refund_applications p JOIN coach_refund_adjustments a ON a.id=p.adjustment_id
 WHERE p.earning_id=target AND p.payout_id IS NULL AND NOT EXISTS(SELECT 1 FROM coach_refund_application_reversals v WHERE v.application_id=p.id) FOR UPDATE OF p,a
 LOOP
 recovery=NULL;
 IF EXISTS(SELECT 1 FROM coach_refund_cancellations c WHERE c.adjustment_id=x.adjustment_id) OR EXISTS(SELECT 1 FROM coach_refund_compensations c WHERE c.adjustment_id=x.adjustment_id) THEN
 recovery=gen_random_uuid();
 INSERT INTO coach_refund_adjustments(id,refund_id,determination_id,coach_id,kind,amount_yen) VALUES(recovery,x.refund_id,x.determination_id,x.coach_id,'compensation_recovery',x.amount_yen);
 ELSE
 UPDATE coach_refund_adjustments SET applied_yen=applied_yen-x.amount_yen WHERE id=x.adjustment_id;
 END IF;
 INSERT INTO coach_refund_application_reversals(id,application_id,recovery_adjustment_id) VALUES(gen_random_uuid(),x.id,recovery);
 END LOOP;
END $$;
