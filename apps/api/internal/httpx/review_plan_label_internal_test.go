package httpx

import (
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
)

// 本体 #1996：表題の出し分け（standard／premium）と英語の表題。
func TestReviewPlanNoticeTitles(t *testing.T) {
	room := uuid.New()
	for _, tc := range []struct{ plan, ja, en string }{
		{"standard", "スタンダードの依頼が届きました", "New Standard request"},
		{"", "スタンダードの依頼が届きました", "New Standard request"},
		{"premium", "プレミアムの依頼が届きました", "New Premium request"},
	} {
		title, _, _ := workOrderNotice("review", tc.plan, room)
		if title != tc.ja {
			t.Fatalf("work order %q: %q", tc.plan, title)
		}
		if got := localizePushMessage("en", push.Message{Title: title}).Title; got != tc.en {
			t.Fatalf("work order en %q: %q", tc.plan, got)
		}
	}
	if title, _, _ := workOrderNotice("consultation", "premium", room); title != "追加質問が届きました" {
		t.Fatalf("consultation work order: %q", title)
	}

	amount := int32(400)
	for _, tc := range []struct{ kind, plan, ja, en string }{
		{"review_refund", "premium", "プレミアムの返金が完了しました", "Premium refund completed"},
		{"review_cancel", "premium", "プレミアムの仮押さえの取り消しが完了しました", "Premium hold voided"},
		{"review_partial_refund", "premium", "プレミアムの代金の一部を返金しました", "Partial refund for your Premium request"},
		{"review_refund", "standard", "スタンダードの返金が完了しました", "Standard refund completed"},
		{"review_cancel", "standard", "スタンダードの仮押さえの取り消しが完了しました", "Standard hold voided"},
		{"review_partial_refund", "standard", "スタンダードの代金の一部を返金しました", "Partial refund for your Standard request"},
	} {
		msg := refundCompletionMessage(db.RefundCompletionNotice{ID: uuid.New(), Kind: tc.kind, Url: "/coaching/requests/" + room.String(), AmountYen: &amount}, tc.plan)
		if msg.Title != tc.ja {
			t.Fatalf("refund %s/%s: %q", tc.kind, tc.plan, msg.Title)
		}
		if got := localizePushMessage("en", push.Message{Title: msg.Title}).Title; got != tc.en {
			t.Fatalf("refund en %s/%s: %q", tc.kind, tc.plan, got)
		}
	}

	if reviewExpiredTitle("premium") != "プレミアムの依頼が期限を過ぎました" || reviewExpiredTitle("standard") != "スタンダードの依頼が期限を過ぎました" {
		t.Fatal("expired title")
	}
	if reviewNominationEndedTitle("premium") != "指名されたプレミアムの依頼が終了しました" || reviewNominationEndedTitle("standard") != "指名されたスタンダードの依頼が終了しました" {
		t.Fatal("nomination ended title")
	}
	for ja, en := range map[string]string{
		"プレミアムの返却期限まであと4時間":    "Premium response due in 4 hours",
		"プレミアムの返却期限まであと1時間":    "Premium response due in 1 hour",
		"スタンダードの返却期限まであと24時間":  "Standard response due in 24 hours",
		"プレミアムの依頼が期限を過ぎました":    "Premium request expired",
		"指名されたプレミアムの依頼が終了しました": "Nominated Premium request closed",
	} {
		if got := localizePushMessage("en", push.Message{Title: ja}).Title; got != en {
			t.Fatalf("en %q: %q", ja, got)
		}
		if back := delocalizeNotificationTitlePattern(en); back != en && back != ja {
			t.Fatalf("delocalize %q: %q", en, back)
		}
	}
	if back := delocalizeNotificationTitlePattern("Premium response due in 4 hours"); back != "プレミアムの返却期限まであと4時間" {
		t.Fatalf("delocalize premium due: %q", back)
	}
}
