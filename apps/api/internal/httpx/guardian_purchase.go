package httpx

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/mail"
)

func requireReviewDeclaration(ctx context.Context, p db.Profile, payments bool, decl minorDeclarationReq) error {
	if !payments || !purchaseNoticeRequired(p, time.Now()) {
		return nil
	}
	if err := requirePurchaseNotice(true, decl.GuardianPermission); err != nil {
		return err
	}
	email := strings.TrimSpace(decl.GuardianEmail)
	if email == "" {
		return &ticketRuleError{"guardian_email_required", "保護者のメールアドレスを入力してください。"}
	}
	if ContactEmail(email) != "" {
		return &ticketRuleError{"guardian_email_invalid", "保護者のメールアドレスの形式を確認してください。"}
	}
	if strings.EqualFold(email, checkoutContactEmail(ctx, p.ID)) {
		return &ticketRuleError{"guardian_email_same", "本人の登録メールアドレスは使えません。保護者のメールアドレスを入力してください。"}
	}
	return nil
}

func (s *Server) deliverGuardianPurchase(ctx context.Context, id uuid.UUID) error {
	n, err := s.q.GuardianPurchaseByPayment(ctx, &id)
	if err != nil || n.GuardianSentAt != nil {
		return err
	}
	msg := mail.Message{To: n.Email, Subject: "【TrackTalk】お子さまの動画添削購入のお知らせ",
		Text: fmt.Sprintf(`未成年のお子さまがTrackTalkでコーチの動画添削を購入しました。

金額：%d円
コーチ：%s
購入日時：%s（日本時間）

お心当たりがない場合は、運営までご連絡ください。
コーチからSNSのDMなどサービス外で連絡があった場合や、連絡先を聞かれた場合は、応じずに運営へお知らせください。
お問い合わせ：%s/contact
メール：tracktalk.office@gmail.com
`, *n.AmountYen, guardianCoachText(*n.GuardianCoachName), guardianMailTime(*n.GuardianPurchasedAt), s.cfg.WebBaseURL)}
	if err := s.sendMailOnce(ctx, msg, "guardian-review-"+id.String()); err != nil {
		return err
	}
	return s.q.MarkGuardianPurchaseSent(ctx, n.ID)
}

func (s *Server) adminGuardianPurchase(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	// 売上確定前（カード仮押さえ中）も通報の依頼IDから照会できる。
	if r.Method == http.MethodGet {
		var paymentID uuid.UUID
		err := s.pool.QueryRow(r.Context(), `SELECT guardian_payment_id FROM minor_purchase_declarations
   WHERE ref_type='review' AND (ref_id=$1 OR guardian_payment_id=$1)
   AND guardian_purchased_at IS NOT NULL AND guardian_email IS NOT NULL`, id).Scan(&paymentID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		id = paymentID
	}
	if r.Method == http.MethodPost {
		if err := s.deliverGuardianPurchase(r.Context(), id); err != nil {
			slog.Error("guardian purchase retry failed", "payment", id)
			Error(w, 502, "guardian_retry_failed", "購入通知を送信できませんでした")
			return
		}
	}
	n, err := s.q.GuardianPurchaseByPayment(r.Context(), &id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, 200, map[string]any{"payment_id": id, "request_id": n.RefID, "email": n.Email, "sent": n.GuardianSentAt != nil})
}
