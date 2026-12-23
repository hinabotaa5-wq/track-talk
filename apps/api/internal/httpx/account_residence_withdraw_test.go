package httpx_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// #2349：退会で居住国・州の申告（profile_residences）が消え、deleted_accounts の記録は残る。
// 退会のトランザクションが途中で失敗したら、申告と退会の記録の片方だけが残る状態にならない。
// 退会後の旧トークンでは申告を作り直せず、新しく登録した人は未申告から始まる。
func TestWithdrawDeletesProfileResidence(t *testing.T) {
	h := setup(t)
	leaver, stayer := uuid.New(), uuid.New()
	leaverTok, stayerTok := token(t, leaver), token(t, stayer)
	for _, tok := range []string{leaverTok, stayerTok} {
		if rec := doJSON(t, h, http.MethodGet, "/v1/me", tok, nil); rec.Code != http.StatusOK {
			t.Fatalf("me %d %s", rec.Code, rec.Body.String())
		}
	}
	execSQLArgs(t, `UPDATE profile_residences SET country='US', state='CA' WHERE user_id=$1`, leaver)
	counts := func(id uuid.UUID) (residences, deleted int) {
		t.Helper()
		return scalar(t, `SELECT count(*) FROM profile_residences WHERE user_id=$1`, id),
			scalar(t, `SELECT count(*) FROM deleted_accounts WHERE id=$1`, id)
	}

	// T2：退会の最後（profiles の削除）で失敗させる。申告も退会の記録も、どちらも元のまま。
	fn := "fail_withdraw_" + strings.ReplaceAll(leaver.String()[:8], "-", "")
	execSQLArgs(t, `CREATE FUNCTION `+fn+`() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.id = '`+leaver.String()+`'::uuid THEN
        RAISE EXCEPTION 'injected withdraw failure';
    END IF;
    RETURN OLD;
END
$$`)
	execSQLArgs(t, `CREATE TRIGGER `+fn+` BEFORE DELETE ON profiles FOR EACH ROW EXECUTE FUNCTION `+fn+`()`)
	dropped := false
	drop := func() {
		if dropped {
			return
		}
		dropped = true
		execSQLArgs(t, `DROP TRIGGER IF EXISTS `+fn+` ON profiles`)
		execSQLArgs(t, `DROP FUNCTION IF EXISTS `+fn+`()`)
	}
	t.Cleanup(drop)
	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", leaverTok, map[string]string{"confirm": "退会する"}); rec.Code < 500 {
		t.Fatalf("injected failure: %d %s", rec.Code, rec.Body.String())
	}
	if r, d := counts(leaver); r != 1 || d != 0 {
		t.Fatalf("after failed withdraw: residences=%d deleted_accounts=%d, want 1 and 0", r, d)
	}
	drop()

	// T1：退会すると申告が消え、退会の記録は残る。ほかの人の申告は残る。
	if rec := doJSON(t, h, http.MethodDelete, "/v1/me", leaverTok, map[string]string{"confirm": "退会する"}); rec.Code != http.StatusOK {
		t.Fatalf("withdraw %d %s", rec.Code, rec.Body.String())
	}
	if r, d := counts(leaver); r != 0 || d != 1 {
		t.Fatalf("after withdraw: residences=%d deleted_accounts=%d, want 0 and 1", r, d)
	}
	if r, _ := counts(stayer); r != 1 {
		t.Fatalf("other user's residence removed: %d", r)
	}

	// T4：退会後の旧トークンでは申告を作り直せない。
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/residence/google-registration", leaverTok, nil); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("withdrawn token re-declared residence: %d %s", rec.Code, rec.Body.String())
	}
	if r, _ := counts(leaver); r != 0 {
		t.Fatalf("residence recreated for withdrawn account: %d", r)
	}
	// 新しく登録した人（認証の UUID は新しく振られる）は旧居住地を引き継がず、未申告から始まる。
	fresh := uuid.New()
	freshTok := tokenAt(t, fresh, time.Now())
	if got := residenceState(t, h, freshTok); got["purchase_allowed"] != false || got["purchase_reason"] != "residence_not_declared" {
		t.Fatalf("new registration must start undeclared: %v", got)
	}
}
