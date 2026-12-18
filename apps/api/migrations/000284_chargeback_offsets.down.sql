DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM dispute_coach_determinations) THEN RAISE EXCEPTION 'chargeback history exists'; END IF;
END $$;
DROP VIEW chargeback_holds;
ALTER TABLE coach_refund_compensations DROP COLUMN determination_id, ALTER COLUMN refund_id SET NOT NULL;
ALTER TABLE coach_refund_cancellations DROP COLUMN determination_id, ALTER COLUMN refund_id SET NOT NULL;
ALTER TABLE coach_refund_adjustments DROP COLUMN determination_id, DROP CONSTRAINT coach_offset_kind,
 ADD CONSTRAINT coach_refund_adjustments_kind_check CHECK(kind IN ('refund_offset','compensation_recovery','support_clawback')),
 ADD CONSTRAINT coach_refund_adjustments_source_check CHECK(CASE WHEN kind='support_clawback' THEN refund_id IS NULL ELSE refund_id IS NOT NULL END);
DROP TABLE dispute_coach_determinations;
CREATE OR REPLACE FUNCTION reverse_coach_refund_applications(target uuid) RETURNS void LANGUAGE plpgsql SET search_path = public AS $$
DECLARE x record; recovery uuid;
BEGIN
 FOR x IN SELECT p.id,p.adjustment_id,p.amount_yen,a.refund_id,a.coach_id FROM coach_refund_applications p JOIN coach_refund_adjustments a ON a.id=p.adjustment_id
 WHERE p.earning_id=target AND p.payout_id IS NULL AND NOT EXISTS(SELECT 1 FROM coach_refund_application_reversals v WHERE v.application_id=p.id) FOR UPDATE OF p,a
 LOOP
 recovery=NULL;
 IF EXISTS(SELECT 1 FROM coach_refund_cancellations c WHERE c.adjustment_id=x.adjustment_id) OR EXISTS(SELECT 1 FROM coach_refund_compensations c WHERE c.adjustment_id=x.adjustment_id) THEN
 recovery=gen_random_uuid();
 INSERT INTO coach_refund_adjustments(id,refund_id,coach_id,kind,amount_yen) VALUES(recovery,x.refund_id,x.coach_id,'compensation_recovery',x.amount_yen);
 ELSE
 UPDATE coach_refund_adjustments SET applied_yen=applied_yen-x.amount_yen WHERE id=x.adjustment_id;
 END IF;
 INSERT INTO coach_refund_application_reversals(id,application_id,recovery_adjustment_id) VALUES(gen_random_uuid(),x.id,recovery);
 END LOOP;
END $$;
