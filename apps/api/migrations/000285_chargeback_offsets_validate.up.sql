-- 000284 で NOT VALID 追加した制約の検証（#1468 の分割決まり）。
ALTER TABLE coach_refund_adjustments VALIDATE CONSTRAINT coach_offset_kind;
ALTER TABLE coach_refund_adjustments VALIDATE CONSTRAINT coach_offset_source;
ALTER TABLE coach_refund_cancellations VALIDATE CONSTRAINT cancellation_source;
ALTER TABLE coach_refund_compensations VALIDATE CONSTRAINT compensation_source;
