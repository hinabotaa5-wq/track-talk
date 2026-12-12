-- 000235 で NOT VALID で追加した制約を検証する（制約の追加と検証は分ける決まり、
-- docs/cloud-run-deploy.md）。既存行は coupon_id_2 が NULL のため違反はない。
ALTER TABLE coaching_referral_rewards
    VALIDATE CONSTRAINT coaching_referral_reward_coupon_id_2;
