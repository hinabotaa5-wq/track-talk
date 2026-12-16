package mail

// 米国向けメール文面（US配線 A11、US-06）。
// 文面の正本は Web 側 apps/web/lib/us-copy.ts の usEmail で、ここはサーバ送信側の
// 写し。文面を変えるときは両方を同じ変更で揃えること（us_email_test.go が
// 件名・本文の要点を固定する）。言語は受信者の表示言語（profiles.locale、
// ブラウザ自動判定で決まる既存仕組み）に従い、手動セレクタは追加しない。
// 効果・医療効果の保証表現は入れない。
// 送信配線（英語化 R-21、推奨案で確定）：送るのは注文受付と返金の2種だけ。
// 回答到着・内容確認・開始お知らせの3種は送らない（日本語ユーザーも
// ベル／プッシュのみで同条件）。文面は将来送る場合の正本として残すが、
// 画面・規約で「メールで届く」とは案内しないこと。

// USEmailKind は米国向けメールの種類。
type USEmailKind string

const (
	USEmailOrderConfirmed        USEmailKind = "orderConfirmed"
	USEmailAnswerReady           USEmailKind = "answerReady"
	USEmailClarificationRequired USEmailKind = "clarificationRequested"
	USEmailRefundIssued          USEmailKind = "refundIssued"
	USEmailAnnouncement          USEmailKind = "announcement"
)

type usEmailText struct {
	subject string
	body    string
}

var usEmails = map[USEmailKind]map[string]usEmailText{
	USEmailOrderConfirmed: {
		"ja": {
			subject: "申込みを受け付けました",
			body:    "申込みを受け付けました。48時間の起算は、決済を確認した依頼がコーチの対応中一覧に表示された時刻からです。この申込みは1回分で、自動更新や定期課金はありません。フォーム診断は医療上の診断ではありません。",
		},
		"en": {
			subject: "Your request has been received",
			body:    "Your request has been received. The 48-hour answer period starts when your paid request appears in the coach's queue. This is a one-time purchase with no automatic renewal or recurring charge. Form diagnosis is not a medical diagnosis.",
		},
	},
	USEmailAnswerReady: {
		"ja": {
			subject: "コーチの回答が届きました",
			body:    "コーチの回答が届きました。依頼画面から確認してください。回答はフォームと技術に関する助言で、医療上の診断ではありません。",
		},
		"en": {
			subject: "Your coach's answer is ready",
			body:    "Your coach's answer is ready. Open your request to read it. The answer is advice about form and technique, not a medical diagnosis.",
		},
	},
	USEmailClarificationRequired: {
		"ja": {
			subject: "コーチから内容確認の質問が届きました",
			body:    "コーチから内容確認の質問が届きました。24時間以内に補足を送ると、その内容で添削が進みます。怪我や病歴など医療情報は書かないでください。フォームの相談に絞ってください。",
		},
		"en": {
			subject: "Your coach has a clarifying question",
			body:    "Your coach has a clarifying question. Send your reply within 24 hours and the review will continue with it. Please do not write medical information such as injuries or medical history. Keep your message focused on your running form.",
		},
	},
	USEmailRefundIssued: {
		"ja": {
			subject: "返金手続きを行いました",
			body:    "返金手続きを行いました。カード会社への反映時期はカード会社によって異なります。クーポンを使った申込みでは、条件に応じてクーポンを戻します。",
		},
		"en": {
			subject: "Your refund has been issued",
			body:    "Your refund has been issued. When it appears depends on your card issuer. If you used a coupon, it is returned where the conditions apply.",
		},
	},
	USEmailAnnouncement: {
		"ja": {
			subject: "米国在住の方への申込み受付を開始しました",
			body:    "TrackTalkは米国在住の方への申込み受付を開始しました。走りの動画を送ると、選んだコーチがフォームの良い点・直す点・おすすめのドリルを48時間以内に返します。価格はコーチごとに異なり、申込みは1回分で自動更新はありません。フォーム診断は医療上の診断ではありません。",
		},
		"en": {
			subject: "TrackTalk is now open to athletes in the United States",
			body:    "TrackTalk is now open to athletes in the United States. Send a video of your running and the coach you choose will reply within 48 hours with what is working, what to fix, and recommended drills. Prices are set by each coach, each purchase is one-time with no automatic renewal, and form diagnosis is not a medical diagnosis.",
		},
	},
}

// USEmail は米国向けメール文面を返す。locale が "en" 以外は日本語。
// 未知の種類では ok=false。
func USEmail(kind USEmailKind, locale string) (subject, body string, ok bool) {
	byLocale, ok := usEmails[kind]
	if !ok {
		return "", "", false
	}
	if locale != "en" {
		locale = "ja"
	}
	text := byLocale[locale]
	return text.subject, text.body, true
}

// USMessage は宛先付きの送信メッセージを作る。
func USMessage(to string, kind USEmailKind, locale string) (Message, bool) {
	subject, body, ok := USEmail(kind, locale)
	if !ok || to == "" {
		return Message{}, false
	}
	return Message{To: to, Subject: subject, Text: body}, true
}
