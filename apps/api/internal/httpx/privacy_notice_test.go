package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

func TestPrivacyNoticesAndCounts(t *testing.T) {
	h := setupConfig(t, func(c *config.Config) { c.CoachingTickSecret = "tick-secret" })
	admin := adminToken(t, h)
	user := uuid.New()
	tok := token(t, user)
	doJSON(t, h, "GET", "/v1/me", tok, nil)
	create := func() uuid.UUID {
		rec := doJSON(t, h, "POST", "/v1/me/privacy-requests", tok, map[string]any{"kind": "access", "detail": "private-fixture"})
		var row struct{ ID uuid.UUID }
		if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &row) != nil || row.ID == uuid.Nil {
			t.Fatalf("create %d", rec.Code)
		}
		return row.ID
	}
	count := func(n int64) {
		t.Helper()
		if got := getAdminCounts(t, h, admin).PrivacyPending; got != n {
			t.Fatalf("pending %d want %d", got, n)
		}
	}
	id := create()
	bells := func(want int) {
		t.Helper()
		if got := scalar(t, `SELECT count(*) FROM notifications WHERE url='/admin/privacy' AND body LIKE '種類：%回答期限：%'`); got != want {
			t.Fatalf("privacy bells %d want %d", got, want)
		}
		execSQLArgs(t, "UPDATE notifications SET read_at=now() WHERE url='/admin/privacy' AND read_at IS NULL")
	}
	mails := func(n int) {
		if n > 0 && scalar(t, "SELECT count(*) FROM privacy_in_app_notices WHERE request_id=$1 AND sent", id) != n {
			t.Fatalf("in-app notices want %d", n)
		}
		t.Helper()
		if n > 0 {
			bells(n)
		}
		got := identityViewMails(id)
		if len(got) != n {
			t.Fatalf("mail count %d want %d", len(got), n)
		}
		for _, m := range got {
			if strings.Contains(m.Text, user.String()) || strings.Contains(m.Text, "private-fixture") || !strings.Contains(m.Text, "/admin/privacy") || !strings.Contains(m.Text, "回答期限") {
				t.Fatal("invalid notice fields")
			}
		}
	}
	run := func() {
		t.Helper()
		if r := tick(t, h, "tick-secret"); r.Code != 200 {
			t.Fatalf("tick %d", r.Code)
		}
	}
	mails(1)
	count(1)
	execSQLArgs(t, "UPDATE privacy_rights_requests SET received_at=now()-interval '38 days' WHERE id=$1", id)
	run()
	run()
	mails(2)
	execSQLArgs(t, "UPDATE privacy_rights_requests SET extended=true,received_at=now()-interval '47 days' WHERE id=$1", id)
	run()
	mails(2)
	execSQLArgs(t, "UPDATE privacy_rights_requests SET received_at=now()-interval '83 days' WHERE id=$1", id)
	run()
	mails(3)
	execSQLArgs(t, "UPDATE privacy_rights_requests SET received_at=now()-interval '91 days' WHERE id=$1", id)
	run()
	execSQLArgs(t, "DELETE FROM mail_sends WHERE idempotency_key LIKE 'privacy-%'")
	run()
	mails(4)
	if r := doJSON(t, h, "POST", "/v1/admin/privacy-requests/"+id.String()+"/deny", admin, map[string]any{"note": "private-fixture"}); r.Code != 200 {
		t.Fatal(r.Code)
	}
	count(0)
	execSQLArgs(t, "UPDATE privacy_rights_requests SET overdue_notified_deadline=NULL WHERE id=$1", id)
	run()
	mails(4)
	if r := doJSON(t, h, "POST", "/v1/me/privacy-requests/"+id.String()+"/appeal", tok, nil); r.Code != 200 {
		t.Fatal(r.Code)
	}
	count(1)
	run()
	mails(5)
	execSQLArgs(t, "UPDATE privacy_rights_requests SET appeal_received_at=now()-interval '53 days' WHERE id=$1", id)
	run()
	mails(6)
	execSQLArgs(t, "UPDATE privacy_rights_requests SET appeal_received_at=now()-interval '61 days' WHERE id=$1", id)
	run()
	run()
	mails(7)
	execSQLArgs(t, "UPDATE privacy_rights_requests SET status='completed',overdue_notified_deadline=NULL WHERE id=$1", id)
	run()
	count(0)
	mails(7)
	execSQLArgs(t, "DELETE FROM notifications WHERE url='/admin/privacy'")
	testMailDown.Store(true)
	defer testMailDown.Store(false)
	id = create()
	count(1)
	bells(1)
	execSQLArgs(t, "UPDATE privacy_rights_requests SET received_at=now()-interval '38 days' WHERE id=$1", id)
	run()
	bells(2)
	run()
	bells(2)
	mails(0)
	if scalar(t, "SELECT count(*) FROM privacy_in_app_notices WHERE request_id=$1 AND sent", id) != 2 || scalar(t, "SELECT count(*) FROM notifications WHERE url='/admin/privacy' AND (body LIKE '%private-fixture%' OR body LIKE $1)", "%"+user.String()+"%") != 0 {
		t.Fatal("invalid in-app delivery")
	}
}

func TestPrivacyNoticeRetry(t *testing.T) {
	for _, complete := range []bool{false, true} {
		h := setupConfig(t, func(c *config.Config) { c.CoachingTickSecret = "tick-secret" })
		admin, _ := auditAdmin(t, h)
		disable := func() { execSQLArgs(t, "UPDATE profiles SET is_admin=false WHERE is_admin") }
		disable()
		tok := token(t, uuid.New())
		doJSON(t, h, "GET", "/v1/me", tok, nil)
		rec := doJSON(t, h, "POST", "/v1/me/privacy-requests", tok, map[string]any{"kind": "access", "detail": "private-fixture"})
		var row struct{ ID uuid.UUID }
		if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &row) != nil {
			t.Fatal(rec.Code)
		}
		id := row.ID
		run := func(bells, mails, marked int) {
			t.Helper()
			if tick(t, h, "tick-secret").Code != 200 || scalar(t, "SELECT count(*) FROM notifications WHERE url='/admin/privacy'") != bells || len(identityViewMails(id)) != mails || scalar(t, "SELECT count(*) FROM privacy_rights_requests WHERE id=$1 AND reminded_deadline IS NOT NULL", id) != marked {
				t.Fatal("再送結果が不一致", bells, mails, marked)
			}
		}
		expire := func() {
			execSQLArgs(t, "UPDATE privacy_in_app_notices SET claimed_at=now()-interval '11 minutes' WHERE request_id=$1 AND NOT sent", id)
		}
		setAdmin(t, admin)
		expire()
		if complete {
			execSQLArgs(t, "UPDATE privacy_rights_requests SET status='completed' WHERE id=$1", id)
			run(0, 1, 0)
			continue
		}
		run(1, 1, 0)
		execSQLArgs(t, "UPDATE notifications SET read_at=now() WHERE url='/admin/privacy'")
		disable()
		execSQLArgs(t, "UPDATE privacy_rights_requests SET received_at=now()-interval '39 days' WHERE id=$1", id)
		run(1, 2, 0)
		setAdmin(t, admin)
		run(1, 2, 0)
		expire()
		run(2, 2, 1)
		run(2, 2, 1)
	}
}
