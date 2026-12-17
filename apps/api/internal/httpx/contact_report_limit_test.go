package httpx_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

func postInquiry(t *testing.T, h http.Handler, tok, source, category string) int {
	t.Helper()
	body := map[string]string{
		"category": category, "subject": "件名", "body": "本文", "source": source,
	}
	if source == "contact" {
		body["email"] = "user@example.com"
	}
	return doJSON(t, h, http.MethodPost, "/v1/me/inquiries", tok, body).Code
}

// 問い合わせはユーザー単位5件/24時間（contact/feedback合算）で、
// 6件目は429になり行もメールも増えない。別ユーザーは受け付ける。
func TestInquiryDailyLimitPerUser(t *testing.T) {
	h := setup(t)
	user := uuid.New()
	tu := tokenWithProfile(t, user, "合成利用者", true)
	for i := 0; i < 5; i++ {
		source := "contact"
		if i%2 == 1 {
			source = "feedback"
		}
		if code := postInquiry(t, h, tu, source, "bug"); code != http.StatusCreated {
			t.Fatalf("inquiry %d = %d, want 201", i, code)
		}
	}
	before := operatorMailCount()
	if code := postInquiry(t, h, tu, "contact", "bug"); code != http.StatusTooManyRequests {
		t.Fatalf("6th inquiry = %d, want 429", code)
	}
	if got := operatorMailCount() - before; got != 0 {
		t.Fatalf("mails after limit = %d, want 0", got)
	}
	other := tokenWithProfile(t, uuid.New(), "別の利用者", true)
	if code := postInquiry(t, h, other, "contact", "bug"); code != http.StatusCreated {
		t.Fatalf("other user inquiry = %d, want 201", code)
	}
	// 24時間より古い行は数えない。
	execSQLArgs(t, `UPDATE inquiries SET created_at = now() - interval '25 hours' WHERE user_id = $1`, user)
	if code := postInquiry(t, h, tu, "contact", "bug"); code != http.StatusCreated {
		t.Fatalf("inquiry after 24h window = %d, want 201", code)
	}
}

// 商品リクエストは別枠10件/24時間で、/v1/product-requests 経由も同じ枠で数える。
func TestProductRequestDailyLimitPerUser(t *testing.T) {
	h := setup(t)
	user := uuid.New()
	tu := tokenWithProfile(t, user, "合成利用者", true)
	// プロフィール行を作ってから、直近24時間に10件ある状態を種にする。
	if code := postInquiry(t, h, tu, "contact", "bug"); code != http.StatusCreated {
		t.Fatalf("seed inquiry = %d, want 201", code)
	}
	for i := 0; i < 10; i++ {
		execSQLArgs(t, `INSERT INTO inquiries (id, user_id, category, subject, body, source)
			VALUES ($1, $2, 'request', '商品', '本文', 'product_request')`, uuid.New(), user)
	}
	rec := doJSON(t, h, http.MethodPost, "/v1/product-requests", tu, map[string]string{
		"kind": "shoe", "brand": "ブランド", "name": "商品名",
	})
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("11th product request = %d %s, want 429", rec.Code, rec.Body.String())
	}
	if code := postInquiry(t, h, tu, "product_request", "request"); code != http.StatusTooManyRequests {
		t.Fatalf("product_request via inquiries = %d, want 429", code)
	}
	// 問い合わせ枠は別なので、contactはまだ受け付ける。
	if code := postInquiry(t, h, tu, "contact", "bug"); code != http.StatusCreated {
		t.Fatalf("contact after product limit = %d, want 201", code)
	}
}

func seedReportablePost(t *testing.T, author uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	execSQLArgs(t, `INSERT INTO profiles (id) VALUES ($1) ON CONFLICT (id) DO NOTHING`, author)
	execSQLArgs(t, `INSERT INTO posts (id, author_id, title, body, kind) VALUES ($1, $2, '題', '本文', 'text')`, id, author)
	return id
}

// 通報は報告者単位20件/24時間で、21件目は429。保護者通報の枠とは別に数える。
func TestReportDailyLimitPerReporter(t *testing.T) {
	h := setup(t)
	reporter := uuid.New()
	tr := tokenWithProfile(t, reporter, "通報者", true)
	if code := postInquiry(t, h, tr, "contact", "bug"); code != http.StatusCreated {
		t.Fatalf("seed profile = %d, want 201", code)
	}
	author := uuid.New()
	for i := 0; i < 20; i++ {
		execSQLArgs(t, `INSERT INTO reports (id, reporter_id, target_type, target_id, reason, detail)
			VALUES ($1, $2, 'post', $3, 'spam', '')`, uuid.New(), reporter, uuid.New())
	}
	postID := seedReportablePost(t, author)
	before := operatorMailCount()
	rec := doJSON(t, h, http.MethodPost, "/v1/reports", tr, map[string]any{
		"target_type": "post", "target_id": postID.String(), "reason": "spam",
	})
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("21st report = %d %s, want 429", rec.Code, rec.Body.String())
	}
	if got := operatorMailCount() - before; got != 0 {
		t.Fatalf("mails after limit = %d, want 0", got)
	}
	// 別報告者は受け付ける。
	other := tokenWithProfile(t, uuid.New(), "別の通報者", true)
	rec = doJSON(t, h, http.MethodPost, "/v1/reports", other, map[string]any{
		"target_type": "post", "target_id": postID.String(), "reason": "spam",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("other reporter = %d %s, want 201", rec.Code, rec.Body.String())
	}
}

// 保護者通報が20件あっても、本人の通報枠は食われない。
func TestGuardianReportsDoNotConsumeReporterLimit(t *testing.T) {
	h := setup(t)
	minor := uuid.New()
	tm := tokenWithProfile(t, minor, "子", true)
	if code := postInquiry(t, h, tm, "contact", "bug"); code != http.StatusCreated {
		t.Fatalf("seed profile = %d, want 201", code)
	}
	for i := 0; i < 20; i++ {
		execSQLArgs(t, `INSERT INTO reports (id, reporter_id, by_guardian, target_type, target_id, reason, detail)
			VALUES ($1, $2, true, 'coaching_message', $3, 'harassment', '')`, uuid.New(), minor, uuid.New())
	}
	postID := seedReportablePost(t, uuid.New())
	rec := doJSON(t, h, http.MethodPost, "/v1/reports", tm, map[string]any{
		"target_type": "post", "target_id": postID.String(), "reason": "spam",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("own report after guardian reports = %d %s, want 201", rec.Code, rec.Body.String())
	}
}

// 運営者通知の集約: 1件目は即時、15分以内の後続はメールを増やさず、
// 窓明けのtickで集約1通（件数のみ、本文なし）を送る。脆弱性報告は即時。
func TestInquiryOperatorNoticeAggregation(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.CoachingTickSecret = "tick-secret"
		cfg.Clock = func() time.Time { return now }
	})
	tu := tokenWithProfile(t, uuid.New(), "合成利用者", true)
	before := operatorMailCount()
	for i := 0; i < 3; i++ {
		if code := postInquiry(t, h, tu, "contact", "bug"); code != http.StatusCreated {
			t.Fatalf("inquiry %d = %d, want 201", i, code)
		}
	}
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails within window = %d, want 1", got)
	}
	// 脆弱性報告は集約窓内でも即時送信する。
	if code := postInquiry(t, h, tu, "contact", "disclosure"); code != http.StatusCreated {
		t.Fatalf("disclosure = %d, want 201", code)
	}
	if got := operatorMailCount() - before; got != 2 {
		t.Fatalf("mails after disclosure = %d, want 2", got)
	}
	// 窓明けのtickで集約1通。再tickでは増えない。
	now = now.Add(16 * time.Minute)
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 3 {
		t.Fatalf("mails after tick = %d, want 3", got)
	}
	m := lastOperatorMail(t)
	if !strings.Contains(m.Text, "他に2件") || !strings.Contains(m.Text, "/admin") {
		t.Fatalf("summary mail = %q", m.Text)
	}
	if strings.Contains(m.Text, "本文") {
		t.Fatalf("summary mail contains body: %q", m.Text)
	}
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 3 {
		t.Fatalf("mails after second tick = %d, want 3", got)
	}
}

// 送信失敗分は保留に戻り、窓明けのtickで集約メールとして送られる。
func TestInquiryOperatorNoticeFailureRetriedByTick(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	h := setupConfig(t, func(cfg *config.Config) {
		cfg.CoachingTickSecret = "tick-secret"
		cfg.Clock = func() time.Time { return now }
	})
	tu := tokenWithProfile(t, uuid.New(), "合成利用者", true)
	before := operatorMailCount()
	testMailDown.Store(true)
	code := postInquiry(t, h, tu, "contact", "bug")
	testMailDown.Store(false)
	if code != http.StatusCreated {
		t.Fatalf("inquiry during mail down = %d, want 201", code)
	}
	if got := operatorMailCount() - before; got != 0 {
		t.Fatalf("mails during mail down = %d, want 0", got)
	}
	now = now.Add(16 * time.Minute)
	tickOperatorNotice(t, h)
	if got := operatorMailCount() - before; got != 1 {
		t.Fatalf("mails after tick retry = %d, want 1", got)
	}
	if m := lastOperatorMail(t); !strings.Contains(m.Text, "他に1件") {
		t.Fatalf("retry summary = %q", m.Text)
	}
}
