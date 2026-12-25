package httpx_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// #2489：異議に勝ったあとの紹介特典の復元が失敗しても捨てない。Webhook は 200 のまま失敗を記録し、
// 毎分の処理で成功するまで復元し直す。何度試しても二重に付かない。上限を超えて直らなければ
// 運営へ1回だけ知らせる。
func TestReferralRestoreAfterWonDisputeRetries(t *testing.T) {
	fakeCoachingCloudinary(t)
	opsTo := "ops-restore-" + uuid.NewString() + "@example.com"
	h, _ := setupStripeConfig(t, func(c *config.Config) { c.OpsAlertEmail = opsTo })
	admin := adminToken(t, h)
	ownerID, _, code := rbOwner(t, h, admin)
	buyerID, _, req := rbFriend(t, h, admin, code)
	intent, amount := rbIntentAmount(t, req)
	grantID, _, _, _ := rbGrant(t, ownerID, buyerID)

	rbDispute(t, h, "charge.dispute.created", "dp_restore_retry", intent, "needs_response", amount)
	if _, _, gs, cs := rbGrant(t, ownerID, buyerID); gs != "canceled" || cs != "canceled" {
		t.Fatalf("grant after dispute %s/%s", gs, cs)
	}

	// この grant の更新だけを失敗させる（復元の失敗を差し込む）。
	fn := "fail_restore_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	execSQLArgs(t, `CREATE FUNCTION `+fn+`() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected restore failure'; END $$`)
	execSQLArgs(t, `CREATE TRIGGER `+fn+` BEFORE UPDATE ON referral_grants FOR EACH ROW WHEN (OLD.id = '`+grantID+`'::uuid) EXECUTE FUNCTION `+fn+`()`)
	dropped := false
	drop := func() {
		if !dropped {
			execSQLArgs(t, `DROP TRIGGER IF EXISTS `+fn+` ON referral_grants`)
			execSQLArgs(t, `DROP FUNCTION IF EXISTS `+fn+`()`)
			dropped = true
		}
	}
	t.Cleanup(drop)
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM referral_restore_retries WHERE payment_intent_id=$1`, intent) })

	// Webhook は 200（rbDispute が確かめる）。失敗は記録され、特典は取り消されたまま。
	rbDispute(t, h, "charge.dispute.closed", "dp_restore_retry", intent, "won", amount)
	if n := scalar(t, `SELECT attempts FROM referral_restore_retries WHERE payment_intent_id=$1 AND dispute_id='dp_restore_retry' AND last_error LIKE '%injected restore failure%'`, intent); n != 1 {
		t.Fatalf("recorded attempts %d, want 1", n)
	}
	if _, _, gs, _ := rbGrant(t, ownerID, buyerID); gs != "canceled" {
		t.Fatalf("grant restored despite failure: %s", gs)
	}

	// 失敗が続くあいだは毎分の処理で試し直し、上限（10回）に達したら運営へ1回だけ知らせる。
	for i := 0; i < 12; i++ {
		execSQLArgs(t, `UPDATE referral_restore_retries SET updated_at=now()-interval '2 hours' WHERE payment_intent_id=$1`, intent)
		if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
			t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
		}
	}
	if n := scalar(t, `SELECT attempts FROM referral_restore_retries WHERE payment_intent_id=$1 AND alerted_at IS NOT NULL`, intent); n != 13 {
		t.Fatalf("attempts after retries %d, want 13 and alerted", n)
	}
	sent := mailsSentTo(opsTo)
	if len(sent) != 1 || !strings.Contains(sent[0].Text, intent) || !strings.Contains(sent[0].Text, "dp_restore_retry") {
		t.Fatalf("ops alerts %+v, want one mail naming the payment", sent)
	}

	// 原因が直れば、次の処理で復元され、行は消える。何度回しても二重に付かない。
	drop()
	execSQLArgs(t, `UPDATE referral_restore_retries SET updated_at=now()-interval '2 hours' WHERE payment_intent_id=$1`, intent)
	for i := 0; i < 2; i++ {
		if rec := tick(t, h, "tick-secret"); rec.Code != http.StatusOK {
			t.Fatalf("tick %d %s", rec.Code, rec.Body.String())
		}
	}
	if n := scalar(t, `SELECT count(*) FROM referral_restore_retries WHERE payment_intent_id=$1`, intent); n != 0 {
		t.Fatalf("retry row left after restore: %d", n)
	}
	if _, _, gs, cs := rbGrant(t, ownerID, buyerID); gs != "available" || cs != "unused" {
		t.Fatalf("grant after retry %s/%s", gs, cs)
	}
	if n := scalar(t, `SELECT count(*) FROM referral_grants WHERE referrer_id=$1 AND buyer_id=$2 AND canceled_at IS NULL`, ownerID, buyerID); n != 1 {
		t.Fatalf("live grants %d, want 1", n)
	}
	if n := scalar(t, `SELECT count(*) FROM coaching_referral_counts WHERE referrer_id=$1 AND buyer_id=$2 AND canceled_at IS NULL`, ownerID, buyerID); n != 1 {
		t.Fatalf("valid counts after retry %d", n)
	}
	// 勝ちの Webhook の再送（今度は成功する）でも二重に付かない。
	rbDispute(t, h, "charge.dispute.closed", "dp_restore_retry", intent, "won", amount)
	if n := scalar(t, `SELECT count(*) FROM referral_grants WHERE referrer_id=$1 AND buyer_id=$2 AND canceled_at IS NULL`, ownerID, buyerID); n != 1 {
		t.Fatalf("live grants after resend %d, want 1", n)
	}
	if len(mailsSentTo(opsTo)) != 1 {
		t.Fatal("ops alerted again after recovery")
	}
}
