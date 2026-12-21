package httpx

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/hinata/track-talk/apps/api/internal/push"
)

// 表示言語の正規化と通知文面の言語追従（本体 #521）。未訳は日本語フォールバック。

func TestNormalizeLocale(t *testing.T) {
	for in, want := range map[string]string{
		"en": "en",
		"ja": "ja",
		"":   "ja",
		"EN": "ja",
		"fr": "ja",
	} {
		if got := normalizeLocale(in); got != want {
			t.Fatalf("normalizeLocale(%q) = %q, want %q", in, got, want)
		}
	}
}

// コーチの言語は登録国で決める（本体 #2097）。JP は日本語、それ以外は英語。
func TestCoachLanguageForCountry(t *testing.T) {
	for in, want := range map[string]string{"JP": "ja", "GB": "en", "US": "en", "CA": "en", "AU": "en"} {
		if got := coachLanguageForCountry(in); got != want {
			t.Fatalf("coachLanguageForCountry(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLocalizePushMessageEnglish(t *testing.T) {
	got := localizePushMessage("en", push.Message{
		Title: "スタンダードの依頼が届きました",
		Body:  "返答が届くまでお待ちください",
		URL:   "/coach",
		Tag:   "review-1",
	})
	if got.Title != "New Standard request" {
		t.Fatalf("title = %q", got.Title)
	}
	if got.Body != "Please wait for the response" {
		t.Fatalf("body = %q", got.Body)
	}
	if got.URL != "/coach" || got.Tag != "review-1" {
		t.Fatalf("url/tag changed: %+v", got)
	}
}

func TestLocalizePushMessageFallback(t *testing.T) {
	// ja はそのまま。
	ja := push.Message{Title: "スタンダードの依頼が届きました", Body: "返答が届くまでお待ちください"}
	if got := localizePushMessage("ja", ja); got != ja {
		t.Fatalf("ja changed: %+v", got)
	}
	// 未知の言語設定も ja。
	if got := localizePushMessage("fr", ja); got != ja {
		t.Fatalf("unknown locale changed: %+v", got)
	}
	// en でも表にない本文（名前・金額・日時入り）は日本語のまま。表題だけ置き換える。
	dynamic := push.Message{Title: "パーソナル指導の期間が終わりました", Body: "「大会プラン」の期間が終わりました。"}
	got := localizePushMessage("en", dynamic)
	if got.Title != "Personal coaching ended" {
		t.Fatalf("title = %q", got.Title)
	}
	if got.Body != dynamic.Body {
		t.Fatalf("dynamic body must stay Japanese, got %q", got.Body)
	}
	// 表にない表題はそのまま（空白やキー名の露出なし）。
	unknown := push.Message{Title: "お知らせがあります", Body: "本文です"}
	if got := localizePushMessage("en", unknown); got != unknown {
		t.Fatalf("unknown message changed: %+v", got)
	}
}

// 通知は表題1行だけにした（本体 #609）。短くした表題は英語にも置き換わり、空の本文は空のまま出す。
func TestLocalizeShortenedNotifications(t *testing.T) {
	for ja, en := range map[string]string{
		"スタンダードの依頼が届きました":   "New Standard request",
		"追加相談が届きました":        "New consultation received",
		"相談が届きました":          "New consultation request",
		"追加相談の期限が過ぎました":     "Consultation expired",
		"追加質問が届きました":        "New additional question received",
		"追加質問が更新されました":      "Additional question updated",
		"追加質問の期限が過ぎました":     "Additional question expired",
		"追加質問の返金が完了しました":    "Additional question refund completed",
		"コーチが申し込みを承諾しました":   "Coach accepted your application",
		"コーチが依頼を返却しました":     "Coach returned the request",
		"無料相談にコーチの提案が届きました": "Coach sent a proposal",
		"1ヶ月プランが終了しました":     "1-month plan ended",
		"異議申立ての再審査が終わりました":  "Appeal review finished",
	} {
		got := localizePushMessage("en", push.Message{Title: ja, URL: "/coach"})
		if got.Title != en || got.Body != "" || got.URL != "/coach" {
			t.Fatalf("%s: %+v", ja, got)
		}
	}
	// 期間が終わる3日前の知らせだけは、ダウンロードの案内1行を本文に残す。
	got := localizePushMessage("en", push.Message{Title: "パーソナル指導の期間がもうすぐ終わります", Body: contractCloseNoticeBody})
	if got.Title != "Personal coaching ending soon" || got.Body != "Sending messages ends with the contract. View or download eligible text and training menus in your history." {
		t.Fatalf("close notice: %+v", got)
	}
}

// 投稿系のプッシュ（コメント・返信・練習・募集・ケガ）も表題1行だけで、本文は空（本体 #609）。
func TestPostPushMessageHasNoBody(t *testing.T) {
	id := uuid.New()
	got := postPushMessage("コメントがありました", id)
	if got.Title != "コメントがありました" || got.Body != "" || got.URL != "/posts/"+id.String() || got.Tag != "post-"+id.String() {
		t.Fatalf("post push: %+v", got)
	}
	en := localizePushMessage("en", got)
	if en.Body != "" {
		t.Fatalf("en body: %q", en.Body)
	}
}

// 表に無かった固定文・動的本文も英語になる（名前・金額・日時は差し込まれた値のまま）。
func TestLocalizeNotificationEnglishCoverage(t *testing.T) {
	for ja, en := range map[string]string{
		"コメントがありました":            "New comment",
		"プレミアムの回答が届きました":        "Your Premium response arrived",
		"選手が添削依頼をキャンセルしました":     "Athlete canceled the review request",
		"スタンダードの返却期限まであと24時間":    "Standard response due in 24 hours",
		"スタンダードの返却期限まであと1時間":     "Standard response due in 1 hour",
		"紹介特典クーポンの有効期限まであと30日以内です": "Your referral coupon expires within 30 days",
	} {
		if got := localizePushMessage("en", push.Message{Title: ja}); got.Title != en {
			t.Fatalf("title %q = %q, want %q", ja, got.Title, en)
		}
	}
	for ja, en := range map[string]string{
		"コーチが「大会プラン」の申し込みを承諾しました":   `The coach accepted your application for "大会プラン"`,
		"保護者が「大会プラン」に同意しませんでした":      `Your guardian did not consent to "大会プラン"`,
		"「大会プラン」のやりとり欄を開いてください":      `Open the chat for "大会プラン"`,
		"返却期限は11月3日 7:30です":           "Response deadline: 11/3 7:30 (JST)",
		"11月3日 7:30までに添削を返却してください。":   "Please return the review by 11/3 7:30 (JST).",
		"お支払いのうち ¥1,000 を返金しました。":     "We refunded ¥1,000 of your payment.",
		"¥1,000クーポン（残高¥1,000）の有効期限が近づいています。期限を過ぎると使えなくなります。": "Your ¥1,000 coupon (balance ¥1,000) is expiring soon. It can't be used after the deadline.",
		"72時間のうちにお支払いがありませんでした":      "Payment was not completed within 72 hours",
	} {
		if got := localizePushMessage("en", push.Message{Body: ja}); got.Body != en {
			t.Fatalf("body %q = %q, want %q", ja, got.Body, en)
		}
	}
	// 却下理由（運営の自由文）はそのまま残し、定型部分だけ英語にする。
	got := localizePushMessage("en", push.Message{Body: "理由：価格の根拠が分かりません。新しい価格で申請し直すことができます"})
	if got.Body != "Reason: 価格の根拠が分かりません. You can submit a new price request" {
		t.Fatalf("rejected body = %q", got.Body)
	}
	// ja では動的本文も変えない。
	ja := push.Message{Title: "スタンダードの返却期限まであと24時間", Body: "返却期限は11月3日 7:30です"}
	if got := localizePushMessage("ja", ja); got != ja {
		t.Fatalf("ja changed: %+v", got)
	}
}

func TestLocalizeAbsenceBodies(t *testing.T) {
	for ja, en := range map[string]string{
		"選手は、不在日の延長をしないと答えました。契約の終了日は元のままです。継続するか、いつでも終了するかを選べます。": "The athlete declined the absence extension. The contract end date is unchanged. You can continue, or end it at any time.",
		"コーチは、不在日の延長の申し出を取り下げました。契約の終了日は元のままです。": "The coach withdrew the absence-extension offer. The contract end date is unchanged.",
		"保護者は、不在日の延長をしないと答えました。契約の終了日は元のままです。": "The guardian declined the absence extension. The contract end date is unchanged.",
	} {
		got := localizePushMessage("en", push.Message{Body: ja})
		if got.Body != en {
			t.Fatalf("%s: body = %q", ja, got.Body)
		}
	}
}

// 既存ベルは読み取り時に現在の表示言語へ合わせ直す（C-9）。
func TestRelocalizeNotificationText(t *testing.T) {
	// 日本語で固定されたベルを英語表示で読む。
	title, body := relocalizeNotificationText("en", "スタンダードの依頼が届きました", "返答が届くまでお待ちください")
	if title != "New Standard request" || body != "Please wait for the response" {
		t.Fatalf("en: %q / %q", title, body)
	}
	// 英語で固定されたベルを日本語表示で読む。
	title, body = relocalizeNotificationText("ja", "New Standard request", "Please wait for the response")
	if title != "スタンダードの依頼が届きました" || body != "返答が届くまでお待ちください" {
		t.Fatalf("ja: %q / %q", title, body)
	}
	// パターン文も往復する。
	title, body = relocalizeNotificationText("ja", "Standard response due in 4 hours",
		`The coach accepted your application for "プランA"`)
	if title != "スタンダードの返却期限まであと4時間" || body != "コーチが「プランA」の申し込みを承諾しました" {
		t.Fatalf("ja pattern: %q / %q", title, body)
	}
	// 自由文はそのまま。
	title, body = relocalizeNotificationText("ja", "運営からのお知らせ", "Free text body")
	if title != "運営からのお知らせ" || body != "Free text body" {
		t.Fatalf("free text: %q / %q", title, body)
	}
}

func TestAcceptLanguageLocale(t *testing.T) {
	for header, want := range map[string]string{
		"en-US,en;q=0.9":    "en",
		"ja,en-US;q=0.9":    "ja",
		"es-US,fr;q=0.8":    "ja",
		"es-US,en;q=0.8":    "en",
		"EN-GB":             "en",
		"":                  "ja",
		"de-DE,ja;q=0.5":    "ja",
		"  en  ;q=0.9 , ja": "en",
	} {
		if got := acceptLanguageLocale(header); got != want {
			t.Errorf("acceptLanguageLocale(%q) = %q, want %q", header, got, want)
		}
	}
}

// 本体 #2171：動画の保持期限のベル4種類も、作った後に表示言語が変わったら今の言語で読める。
// 期限のお知らせは日時入りなので、日本語（JST）と英語（UTC）の間で時刻をずらさずに言い直す。
func TestRelocalizeRetentionNotices(t *testing.T) {
	due := time.Date(2026, 12, 31, 16, 30, 0, 0, time.UTC) // JST では 2027年1月1日 01:30
	for _, stage := range []string{"seven_days", "one_day", "clarification_expired", "player_deleted", "coach_deleted"} {
		for _, material := range []string{"player", "coach", "both"} {
			n := retentionNotice{ID: uuid.New(), Stage: stage, Material: material, Due: due, Role: "player", RootType: "review", RootID: uuid.New()}
			ja := retentionNoticeMessage(n, "ja")
			en := retentionNoticeMessage(n, "en")
			if title, body := relocalizeNotificationText("en", ja.Title, ja.Body); title != en.Title || body != en.Body {
				t.Errorf("%s/%s ja→en: %q / %q, want %q / %q", stage, material, title, body, en.Title, en.Body)
			}
			if title, body := relocalizeNotificationText("ja", en.Title, en.Body); title != ja.Title || body != ja.Body {
				t.Errorf("%s/%s en→ja: %q / %q, want %q / %q", stage, material, title, body, ja.Title, ja.Body)
			}
		}
	}
	n := retentionNotice{ID: uuid.New(), Stage: "seven_days", Material: "player", Due: due, Role: "player", RootType: "review", RootID: uuid.New()}
	if body := retentionNoticeMessage(n, "ja").Body; !strings.Contains(body, "2027年1月1日 01:30 JST") {
		t.Fatalf("ja body %q", body)
	}
	if body := retentionNoticeMessage(n, "en").Body; !strings.Contains(body, "31 Dec 2026 at 16:30 UTC") {
		t.Fatalf("en body %q", body)
	}
}
