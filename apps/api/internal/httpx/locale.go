package httpx

import (
	"context"
	"regexp"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
)

// 表示言語（本体 #521）。画面の表示言語はブラウザ言語の自動判定（navigator.language）だけで決まり、
// Web はログイン後にその判定結果を profiles.locale へ同期する。通知は生成側（API）で
// 受信者の profiles.locale を見て文面を決めるので、この同期が生成側と表示側の整合を保つ。
// 未訳の箇所は日本語にフォールバックする。送るときに落ちないよう、読めない相手は ja とみなす。
//
// ただしコーチ側の言語判定（翻訳要否・翻訳同意枠・コーチ宛て通知）は、コーチ本人の
// ブラウザ言語ではなく登録国で決める（本体 #2097）。海外コーチが日本語ブラウザで
// ログインすると profiles.locale が ja に同期され、翻訳も同意枠も英語通知も働かなく
// なっていたため。選手側はブラウザ言語判定のまま。

// normalizeLocale は、言語設定を ja / en に正規化する。en 以外はすべて ja。
func normalizeLocale(v string) string {
	if v == "en" {
		return "en"
	}
	return "ja"
}

// acceptLanguageLocale は Accept-Language ヘッダーから初期表示言語を決める（D-8）。
// Google OAuth 登録では user_metadata に locale を入れられないため、初回プロフィール
// 作成時にブラウザが送るこのヘッダーで初期値を決める。判定は Web の
// detectBrowserLocale と同じ: カンマ区切りを順に見て、最初に現れた en / ja で決め、
// それ以外は飛ばす。q 値は並び順に織り込み済みとして無視する。
func acceptLanguageLocale(header string) string {
	for _, part := range strings.Split(header, ",") {
		lang := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		if strings.HasPrefix(lang, "en") {
			return "en"
		}
		if strings.HasPrefix(lang, "ja") {
			return "ja"
		}
	}
	return "ja"
}

// recipientLocale は、その人の表示言語を返す。読めなければ ja。
// トランザクションの中では使わないこと（プールから別の接続を取りに行き、
// ロックを持つ接続と競合して止まる）。その場合は recipientLocaleQ に
// トランザクションの q を渡す。
func (s *Server) recipientLocale(ctx context.Context, id uuid.UUID) string {
	return recipientLocaleQ(ctx, s.q, id)
}

// recipientLocaleQ は recipientLocale の接続指定版。q がトランザクションの
// クエリなら、その接続のまま読むので接続を二重に取得しない。
func recipientLocaleQ(ctx context.Context, q *db.Queries, id uuid.UUID) string {
	p, err := q.GetProfileByID(ctx, id)
	if err != nil {
		return "ja"
	}
	return normalizeLocale(p.Locale)
}

// coachLanguageForCountry は、コーチの登録国からコーチ側の言語を決める（本体 #2097）。
// JP は日本語、それ以外は英語。将来、非英語圏のコーチが入る場合は、
// coach_profiles に言語の列を持たせてここで優先する形に広げる（今回は登録国判定でよい）。
func coachLanguageForCountry(countryCode string) string {
	if countryCode == "JP" {
		return "ja"
	}
	return "en"
}

// coachLocaleQ は、コーチの登録国から決まる言語を返す。コーチ登録が無い・
// 登録国が読めない場合は ok=false（翻訳対象外として扱う。現行の判定と一致させる）。
func coachLocaleQ(ctx context.Context, q *db.Queries, coachID uuid.UUID) (string, bool) {
	country, err := q.GetCoachCountryCode(ctx, coachID)
	if err != nil || country == "" {
		return "", false
	}
	return coachLanguageForCountry(country), true
}

// notificationLocaleQ は、通知の文面言語を決める（本体 #2097）。
// コーチ宛て（宛先がコーチ画面、または契約の担当コーチ宛て）は登録国判定、
// それ以外（選手宛て・一般のお知らせ）は受信者のブラウザ言語（profiles.locale）。
// 同じ人がコーチと選手の両方を兼ねても、選手宛ての通知はブラウザ言語のまま。
func notificationLocaleQ(ctx context.Context, q *db.Queries, recipient uuid.UUID, url string) string {
	return notificationLocaleForProfile(ctx, q, recipient, url, recipientLocaleQ(ctx, q, recipient))
}

// notificationLocaleForProfile は notificationLocaleQ の、ブラウザ言語を読み済みの版。
// プッシュ送信のようにプロフィール取得の失敗自体をエラーにしたい経路で使う。
func notificationLocaleForProfile(ctx context.Context, q *db.Queries, recipient uuid.UUID, url, profileLocale string) string {
	if isCoachAddressed(ctx, q, recipient, url) {
		if locale, ok := coachLocaleQ(ctx, q, recipient); ok {
			return locale
		}
	}
	return normalizeLocale(profileLocale)
}

// isCoachAddressed は、その宛先の通知がコーチ宛てか。宛先画面で決め、
// 契約画面（/coaching/personal/…）は契約の担当コーチかどうかで決める。
func isCoachAddressed(ctx context.Context, q *db.Queries, recipient uuid.UUID, url string) bool {
	role, contract := coachingNotificationDestination(url)
	if role == "coach" {
		return true
	}
	if contract != uuid.Nil {
		got, err := q.CoachingContractNotificationRole(ctx, db.CoachingContractNotificationRoleParams{ContractID: contract, RecipientID: recipient})
		return err == nil && got == "coach"
	}
	return false
}

// pushTitleEN は、プッシュ・ベルの表題の日英対応。表題はすべて固定文なので、一致すれば置き換える。
// 本文に名前・金額・日時が入るものは置き換えない（日本語フォールバック）。
var pushTitleEN = map[string]string{
	// 添削ワークフロー
	"スタンダードの依頼が届きました": "New Standard request",
	// 動画の保持期限（video_retention_notices.go の retentionNoticeMessage と同じ文。本体 #2171）
	"動画を見返せる期限のお知らせ":          "Your video retention deadline",
	"確認質問のやりとりが終了しました":        "The follow-up period ended",
	"選手が動画の削除を依頼しました":         "The athlete requested video deletion",
	"コーチが投稿動画を削除しました":         "The coach removed their videos",
	"プレミアムの依頼が届きました":          "New Premium request",
	"スタンダードの引受期限が近づいています":     "Standard request expiring soon",
	"スタンダードの依頼が期限を過ぎました":      "Standard request expired",
	"プレミアムの依頼が期限を過ぎました":       "Premium request expired",
	"添削中の依頼が期限を過ぎました":         "In-progress review expired",
	"指名されたスタンダードの依頼が終了しました":   "Nominated review request closed",
	"指名されたプレミアムの依頼が終了しました":    "Nominated Premium request closed",
	"選んだコーチが依頼を引き受けられませんでした":  "Chosen coach couldn't take the request",
	"コーチがスタンダードの依頼を引き受けました":   "Coach accepted the review request",
	"コーチが依頼を辞退しました":           "Coach declined the request",
	"コーチが依頼を返却しました":           "Coach returned the request",
	"スタンダードの返金が完了しました":        "Standard refund completed",
	"プレミアムの返金が完了しました":         "Premium refund completed",
	"スタンダードの仮押さえの取り消しが完了しました": "Standard hold voided",
	"プレミアムの仮押さえの取り消しが完了しました":  "Premium hold voided",
	"追加相談の返金が完了しました":          "Consultation refund completed",
	"スタンダードの返答が届きました":         "Your Standard response arrived",
	"添削の補足を頼まれました":            "Asked for a review follow-up",
	"添削の補足が届きました":             "Review follow-up arrived",
	"コーチから依頼内容の確認が届きました":      "Coach asked for request details",
	"差し戻した依頼が再提出されました":        "Returned request resubmitted",
	"差し戻した依頼が終了しました":          "Returned request closed",
	"スタンダードの依頼が終了しました":        "Standard request closed",
	// カードの仮押さえの期限切れで終えた依頼（本体 B-1、review_auth_expiry.go）
	"お支払いの期限が切れたため、依頼が終了しました": "Your request closed because the payment hold expired",
	"担当中の依頼が終了しました":           "A request you were working on was closed",
	"アドバイスは役に立ちましたか":          "Was the advice helpful?",
	"依頼の受付を始めました":             "Started accepting requests",
	"依頼の通知テスト":                "Request notification test",
	"コーチ登録の審査が完了しました":         "Coach registration review completed",
	"価格の申請が承認されました":           "Price request approved",
	"新しい価格に切り替わりました":          "Your new price is now active",
	"価格の申請が却下されました":           "Price request declined",
	"コーチ登録が完了しました":            "Coach registration completed",
	// 追加相談
	"追加相談が届きました":     "New consultation received",
	"追加相談が更新されました":   "Consultation updated",
	"回答への確認質問が届きました": "Follow-up question on the answer",
	"追加相談の期限が過ぎました":  "Consultation expired",
	"追加質問が届きました":     "New additional question received",
	"追加質問が更新されました":   "Additional question updated",
	"追加質問の期限が過ぎました":  "Additional question expired",
	"追加質問の返金が完了しました": "Additional question refund completed",
	// パーソナル指導
	"パーソナル指導の申し込みが届きました":    "New personal-coaching application",
	"パーソナル指導が始まりました":        "Personal coaching started",
	"パーソナル指導の申し込みの結果":       "Personal-coaching application result",
	"コーチが申し込みを承諾しました":       "Coach accepted your application",
	"パーソナル指導は始まりませんでした":     "Personal coaching didn't start",
	"パーソナル指導の申し込みの期限が過ぎました": "Personal-coaching application expired",
	"パーソナル指導の期間がもうすぐ終わります":  "Personal coaching ending soon",
	"パーソナル指導の期間が終わりました":     "Personal coaching ended",
	"パーソナル指導が終了しました":        "Personal coaching ended",
	"パーソナル指導に新しいメッセージ":      "New personal-coaching message",
	"コーチからメッセージが届きました":      "Message from your coach",
	"保護者が同意しました":            "Guardian consented",
	"保護者が同意を取り消しました":        "Guardian withdrew consent",
	"支払いに異議が申し立てられました":      "Payment disputed",
	"お支払いを返金しました":           "Payment refunded",
	"パーソナル指導を返金しました":        "Personal coaching refunded",
	"無料相談の結果":               "Consultation result",
	"相談が届きました":              "New consultation request",
	"無料相談の聞き直しに答えが届きました":    "Answer to your consultation question",
	"無料相談にコーチの提案が届きました":     "Coach sent a proposal",
	"無料相談の期限が過ぎました":         "Consultation request expired",
	"保護者が提案に同意しませんでした":      "Guardian declined the proposal",
	"1ヶ月プランが終了しました":         "1-month plan ended",
	"異議申立ての再審査が終わりました":      "Appeal review finished",
	"18歳未満のパーソナル指導に通報":      "Report on under-18 coaching",
	"パーソナル指導のやりとりを再開しました":   "Personal-coaching chat resumed",
	"パーソナル指導のやりとりを止めました":    "Personal-coaching chat paused",
	"対面指導が更新されました":          "In-person session updated",
	"大会サポートの通話が更新されました":     "Meet-support call updated",
	"報酬を送金しました":             "Payout sent",
	// チャージバックによる報酬の差引き（本体 #1982）
	"チャージバックによる報酬の差引きのお知らせ":    "Payout deduction for a chargeback",
	"チャージバックによる報酬の差引きを取り消しました": "Chargeback payout deduction canceled",
	"報酬の差引きへの異議を確認しました":        "We reviewed your objection to the payout deduction",
	// 米国の州ゲートで履行しなかった注文（本体 #1988）
	"お申し込みを受け付けられませんでした": "We couldn't accept your order",
	// 共通
	"大会の記録を残せていますか？":                         "Have you logged your meet results?",
	"いいねがありました":                              "New like",
	"参加申請がありました":                             "New practice application",
	"参加が承認されました":                             "Participation approved",
	"TrackTalk を開いて確認してください":                 "Open TrackTalk to check",
	"あなたのコメントに返信がありました":                      "Someone replied to your comment",
	"コメントがありました":                             "New comment",
	"コーチの不在日の延長について、ご確認ください":                 "Please review the coach's absence extension",
	"スタンダードの代金の一部を返金しました":                    "Partial refund for your Standard request",
	"プレミアムの代金の一部を返金しました":                     "Partial refund for your Premium request",
	"プレミアムの回答が届きました":                         "Your Premium response arrived",
	"不在日の延長に合意し、契約の終了日を変更しました":               "Absence extension agreed; contract end date changed",
	"保護者からメッセージが届きました":                       "Message from a guardian",
	"保護者がメッセージを送りました":                        "Your guardian sent a message",
	"健康情報の審査待ちがあります":                         "Health information awaiting review",
	"内容確認が終わりました":                            "Content review finished",
	"復帰の経過が更新されました":                          "Recovery update posted",
	"招待コードが使われました":                           "Invite code used",
	"新しい募集":                                  "New recruitment post",
	"新しい添削項目・見本動画に切り替わりました":                  "Your new review items and sample videos are now active",
	"新しい練習相手の募集":                             "New practice partner recruitment",
	"添削項目・見本動画の申請が承認されました":                   "Review items and sample videos approved",
	"無料相談でコーチから聞き直しがあります":                    "Coach asked a question about your consultation",
	"無料相談の提案が、保護者に受け入れられました":                 "Guardian accepted the consultation proposal",
	"無料相談の提案が受け入れられました":                      "Consultation proposal accepted",
	"解散しました。評価しあってください":                      "Session ended — please rate each other",
	"追加相談の代金の一部を返金しました":                      "Partial refund for your consultation",
	"追加質問の代金の一部を返金しました":                      "Partial refund for your additional question",
	"選手が添削依頼をキャンセルしました":                      "Athlete canceled the review request",
	"選手からの感想が届きました":                          "New feedback from an athlete",
	"紹介特典：¥1,000クーポン2枚（合計2,000円分）をプレゼントしました": "Referral reward: two ¥1,000 coupons (¥2,000 total)",
	"紹介特典：25%OFFクーポン1枚をプレゼントしました":            "Referral reward: one 25% OFF coupon",
	"紹介特典：20%OFFクーポン1枚をプレゼントしました":            "Referral reward: one 20% OFF coupon",
	"紹介特典：20%OFFクーポン1枚が付与待ちです":               "Referral reward: one 20% OFF coupon is pending",
	"紹介特典：期限切れのクーポンを出し直しました":                 "Referral reward: expired coupon reissued",
	"スタンダードが3回連続で期限切れになりました":                 "Standard requests expired three times in a row",
}

// pushBodyEN は、プッシュ・ベルの本文の日英対応。本文は固定文のものだけ置き換える。
// 名前・金額・日時が入る本文はここに置かず、日本語のまま出す。
// 通知は表題1行だけにして本文は原則空にした（本体 #609）。空の本文は置き換えずに空のまま出す。
var pushBodyEN = map[string]string{
	// カードの仮押さえの期限切れで終えた依頼（本体 B-1、review_auth_expiry.go）
	"カードの仮押さえの期限が切れました。代金は請求されません":       "The card hold expired. You will not be charged.",
	"選手のお支払いの期限が切れたため、依頼を終了しました。返却は不要です": "The athlete's payment hold expired, so the request was closed. You don't need to return it.",
	// 動画の保持期限（video_retention_notices.go の retentionNoticeMessage と同じ文。本体 #2171）
	"確認質問への補足期限（7日）が過ぎました。":                                    "The seven-day deadline to add a clarification has passed.",
	"注文は継続します。TrackTalkでは依頼の動画を再生できません。":                       "The order is still active. Its videos are no longer available in TrackTalk.",
	"回答の文章は引き続き見られます。":                                         "You can still view the written response.",
	"まだ差し引いていない分は取り消し、差し引いた分は次の支払いで戻します。":                      "Any amount not yet deducted is canceled, and any amount already deducted will be returned in your next payout.",
	"判断を維持し、差引きを再開します。回答は報酬画面で確認できます。":                         "We are keeping the decision and resuming the deduction. You can read our answer on your payouts screen.",
	"お支払い情報の住所がお申し込み時の州と一致しなかったため、全額を返金します":                    "The billing address didn't match the state you declared when ordering, so we will refund the full amount.",
	"お申し込みの条件が変わったため、全額を返金します":                                 "Your order conditions changed, so we will refund the full amount.",
	"選んだコーチが受付を終了したため、全額を返金します":                                "The coach you chose has stopped accepting orders, so we will refund the full amount.",
	"選手は、不在日の延長をしないと答えました。契約の終了日は元のままです。継続するか、いつでも終了するかを選べます。": "The athlete declined the absence extension. The contract end date is unchanged. You can continue, or end it at any time.",
	"コーチは、不在日の延長の申し出を取り下げました。契約の終了日は元のままです。":                   "The coach withdrew the absence-extension offer. The contract end date is unchanged.",
	"保護者は、不在日の延長をしないと答えました。契約の終了日は元のままです。":                     "The guardian declined the absence extension. The contract end date is unchanged.",
	"対応中の依頼がすべて終わると、新しい価格に切り替わります":                             "Your new price takes effect once all your current requests are finished",
	"これからの申込みは新しい価格で受け付けます":                                    "New requests will use your new price",
	"新しい価格で申請し直すことができます":                                       "You can submit a new price request",
	// 添削ワークフロー
	"返答が届くまでお待ちください":           "Please wait for the response",
	"この依頼の引受受付は終了しました":         "Accepting for this request has ended",
	"返却の目安を過ぎたため、この依頼は終わりました":  "The request ended because the response guideline passed",
	"コーチからのアドバイスを見てみましょう":      "See the coach's advice",
	"わからなかったところに、補足を1回返してください": "Please send one follow-up on what was unclear",
	"わからなかったところへの補足を見てみましょう":   "See the follow-up on what was unclear",
	"1週間前のスタンダードについて教えてください":   "Tell us about your Standard request from a week ago",
	"依頼が届くと、この端末に通知します":        "You'll be notified on this device when a review request arrives",
	"依頼の受付を始める前の接続テストです":       "This is a connection test before accepting requests",
	// 追加相談
	// パーソナル指導
	"終了後は新しいメッセージを送れません。対象の文章とメニューは履歴で閲覧・ダウンロードできます。": "Sending messages ends with the contract. View or download eligible text and training menus in your history.",
	"対象の文章とメニューは履歴から見返せます。":                           "View eligible text and training menus in your history.",
	"止めていた日数の分、期間を延ばしました":                             "Extended by the paused days",
	"運営が確認しています。終わるまで送れません":                           "Under review by staff. You can't send until it's done",
	// 共通
	"通知の設定ができました":                         "Notifications are set up",
	"これからの申込みは新しい添削項目で受け付けます":             "New requests will use your new review items",
	"コーチからの回答を見てみましょう":                    "See the coach's response",
	"保護者がお支払いを済ませると始まります":                 "It starts once your guardian completes payment",
	"対応中の依頼がすべて終わると、新しい添削項目・見本動画に切り替わります": "Your new review items and sample videos take effect once all your current requests are finished",
	"新しい継続プランを始めるには、もう一度保護者の同意が必要です":      "Guardian consent is required again to start a new ongoing plan",
	"確認質問へのコーチの補足を見てみましょう":                "See the coach's follow-up to your question",
	"答えると、コーチが提案を考えます":                    "Answer so the coach can prepare a proposal",
	"返却期限を過ぎたため依頼を終了し、新規受付をオフにしました":       "The request ended because the response deadline passed, and accepting new requests was turned off",
	"選手の確認質問に、補足を1回返してください":               "Please send one follow-up to the athlete's question",
	"72時間のうちに保護者の同意がありませんでした":             "Guardian consent was not completed within 72 hours",
	"72時間のうちに保護者の同意とお支払いがありませんでした":        "Guardian consent and payment were not completed within 72 hours",
	"72時間のうちにお支払いがありませんでした":               "Payment was not completed within 72 hours",
	"お支払いを済ませると始まります":                     "It starts once payment is complete",
	"新しい感想が届いています。":                       "You have new feedback.",
	"添削への感想が届いています。":                      "Feedback on your review has arrived.",
	"お支払いの一部を返金しました。":                     "We refunded part of your payment.",
	"TrackTalk を開いて確認してください":              "Open TrackTalk to check",
	referralRewardTerms: "One 20% OFF coupon: no minimum or discount cap / valid for 6 months from activation / only the recipient can use it / no cash refund / one per request / cannot be combined with a referral-code discount",
	"運営者・コーチの都合で終了した申込みに使ったクーポンを出し直しました。" + referralRewardTerms: "We reissued your coupon after the operator or coach ended your request. One 20% OFF coupon: no minimum or discount cap / valid for 6 months from activation / only the recipient can use it / no cash refund / one per request / cannot be combined with a referral-code discount",
	"友達の購入が確定しました。コーチから回答が返却された時点で、20%OFFクーポン1枚が使えるようになります。有効化から6か月有効／最低利用額・割引上限なし／本人のみ／現金への払戻しはできません／1回の申込に1枚まで。返金・チャージバックの場合は取り消されます。": "Your friend's purchase is confirmed. One 20% OFF coupon becomes usable as soon as the coach's response is returned. Valid for 6 months from activation / no minimum or discount cap / recipient only / no cash refund / one per request. It is canceled if the purchase is refunded or charged back.",
	"25%OFFクーポンの有効期限が近づいています。期限を過ぎると使えなくなります。":                                                     "Your 25% OFF coupon is expiring soon. It cannot be used after the deadline.",
	"20%OFFクーポンの有効期限が近づいています。期限を過ぎると使えなくなります。":                                                     "Your 20% OFF coupon is expiring soon. It cannot be used after the deadline.",
	"¥1,000クーポン2枚（合計2,000円分）：3,000円以上の申込みで使えます／付与日から6か月有効／付与された本人だけが使えます／現金への払戻しはできません／1回の申込に1枚まで": "Two ¥1,000 coupons (¥2,000 total): usable on requests of ¥3,000 or more / valid for 6 months from issue / only the recipient can use them / no cash refund / one per request",
}

// localizePushMessage は、プッシュ・ベルの文面を受け手の言語に合わせる。
// 固定文は表で、名前・金額・日時が入る文は下のパターンで置き換える（差し込まれた値自体は変えない）。
// 運営の自由文（お知らせの本文、却下理由など）は訳さず、定型部分だけを英語にする。
func localizePushMessage(locale string, msg push.Message) push.Message {
	if normalizeLocale(locale) != "en" {
		return msg
	}
	if title, ok := pushTitleEN[msg.Title]; ok {
		msg.Title = title
	} else {
		msg.Title = localizeNotificationTitlePattern(msg.Title)
	}
	if body, ok := pushBodyEN[msg.Body]; ok {
		msg.Body = body
	} else {
		msg.Body = localizeNotificationBodyPattern(msg.Body)
	}
	return msg
}

// localizeNotificationText は、ベルへ直接書き込む経路（notify を通らないもの）用に、
// 通知の文面言語（コーチ宛ては登録国判定、それ以外はブラウザ言語）で表題・本文を決める。
// url は通知の宛先。読めなければ日本語のまま返す。
func localizeNotificationText(ctx context.Context, q *db.Queries, recipient uuid.UUID, url, title, body string) (string, string) {
	msg := localizePushMessage(notificationLocaleQ(ctx, q, recipient, url), push.Message{Title: title, Body: body})
	return msg.Title, msg.Body
}

var (
	reviewDueTitlePattern    = regexp.MustCompile(`^(スタンダード|プレミアム)の返却期限まであと(\d+)時間$`)
	couponExpiryTitlePattern = regexp.MustCompile(`^紹介特典クーポンの有効期限まであと(\d+)日以内です$`)
)

func localizeNotificationTitlePattern(title string) string {
	if m := reviewDueTitlePattern.FindStringSubmatch(title); m != nil {
		unit := "hours"
		if m[2] == "1" {
			unit = "hour"
		}
		plan := "Standard"
		if m[1] == "プレミアム" {
			plan = "Premium"
		}
		return plan + " response due in " + m[2] + " " + unit
	}
	if m := couponExpiryTitlePattern.FindStringSubmatch(title); m != nil {
		return "Your referral coupon expires within " + m[1] + " days"
	}
	// 運営向けの期限・閾値の見出しは、定型の接頭辞だけを英語にする（種別・州・日付はそのまま）。
	if rest, ok := strings.CutPrefix(title, "税務期限 "); ok {
		return "Tax deadline " + rest
	}
	if rest, ok := strings.CutPrefix(title, "nexus閾値 "); ok {
		return "Nexus threshold " + rest
	}
	return title
}

var (
	planAcceptedBodyPattern  = regexp.MustCompile(`^コーチが「(.+)」の申し込みを承諾しました$`)
	guardianConsentPattern   = regexp.MustCompile(`^保護者が「(.+)」に同意しました$`)
	guardianDeclinedPattern  = regexp.MustCompile(`^保護者が「(.+)」に同意しませんでした$`)
	paymentStartedPattern    = regexp.MustCompile(`^お支払いが済み、「(.+)」の期間が始まりました$`)
	planEndedBodyPattern     = regexp.MustCompile(`^「(.+)」の期間が終わりました。対象の文章とメニューは履歴から見返せます。選手は動画の保持期限と操作を注文画面で確認できます。$`)
	planChatBodyPattern      = regexp.MustCompile(`^「(.+)」のやりとり欄を開いてください$`)
	planStartedBodyPattern   = regexp.MustCompile(`^「(.+)」が始まりました$`)
	deadlineBodyPattern      = regexp.MustCompile(`^返却期限は(\d+)月(\d+)日 (\d+:\d{2})です$`)
	returnByBodyPattern      = regexp.MustCompile(`^(\d+)月(\d+)日 (\d+:\d{2})までに添削を返却してください。$`)
	partialRefundBodyPattern = regexp.MustCompile(`^お支払いのうち (.+) を返金しました。$`)
	priceRejectedBodyPattern = regexp.MustCompile(`^理由：(.+)。新しい価格で申請し直すことができます$`)
	healthQueueBodyPattern   = regexp.MustCompile(`^審査キューを開いて確認してください（(.+)）$`)
	couponExpiryBodyPattern  = regexp.MustCompile(`^(.+)クーポン（残高(.+)）の有効期限が近づいています。期限を過ぎると使えなくなります。$`)
	couponReissueBodyPattern = regexp.MustCompile(`^運営者・コーチの都合で終わったスタンダードで使った分を出し直しました。新しい(¥[\d,]+)クーポン：3,000円以上の申込みで使えます／付与日から6か月有効／付与された本人だけが使えます／現金への払戻しはできません／1回の申込に1枚まで$`)
	chargebackNoticePattern  = regexp.MustCompile(`^引戻し額 (¥[\d,]+)、差引き額 (¥[\d,]+)。理由：(.+)。通知から7日間は差し引きません。異議は報酬画面から申し立てられます。$`)
	disputeDeadlinePattern   = regexp.MustCompile(`^証拠の提出期限は (\d+)年(\d+)月(\d+)日 (\d+:\d{2})（日本時間）です。Stripe のダッシュボードで、期限までに対応してください。`)
)

func localizeNotificationBodyPattern(body string) string {
	if en, ok := retentionDueBodyToEN(body); ok {
		return en
	}
	switch {
	case planAcceptedBodyPattern.MatchString(body):
		return planAcceptedBodyPattern.ReplaceAllString(body, `The coach accepted your application for "$1"`)
	case guardianConsentPattern.MatchString(body):
		return guardianConsentPattern.ReplaceAllString(body, `Your guardian consented to "$1"`)
	case guardianDeclinedPattern.MatchString(body):
		return guardianDeclinedPattern.ReplaceAllString(body, `Your guardian did not consent to "$1"`)
	case paymentStartedPattern.MatchString(body):
		return paymentStartedPattern.ReplaceAllString(body, `Payment is complete and your "$1" period has started`)
	case planEndedBodyPattern.MatchString(body):
		return planEndedBodyPattern.ReplaceAllString(body, `Your "$1" period has ended. You can view eligible text and training menus in your history. Athletes can check video retention deadlines and options on the order screen.`)
	case planChatBodyPattern.MatchString(body):
		return planChatBodyPattern.ReplaceAllString(body, `Open the chat for "$1"`)
	case planStartedBodyPattern.MatchString(body):
		return planStartedBodyPattern.ReplaceAllString(body, `"$1" has started`)
	case deadlineBodyPattern.MatchString(body):
		return deadlineBodyPattern.ReplaceAllString(body, `Response deadline: $1/$2 $3 (JST)`)
	case returnByBodyPattern.MatchString(body):
		return returnByBodyPattern.ReplaceAllString(body, `Please return the review by $1/$2 $3 (JST).`)
	case partialRefundBodyPattern.MatchString(body):
		return partialRefundBodyPattern.ReplaceAllString(body, `We refunded $1 of your payment.`)
	case chargebackNoticePattern.MatchString(body):
		// 判断理由は運営の自由文なのでそのまま残し、定型部分だけを英語にする。
		return chargebackNoticePattern.ReplaceAllString(body, `Chargeback amount $1, deduction $2. Reason: $3. Nothing is deducted for 7 days after this notice. You can object from your payouts screen.`)
	case priceRejectedBodyPattern.MatchString(body):
		// 却下理由は運営の自由文なのでそのまま残し、定型部分だけを英語にする。
		return priceRejectedBodyPattern.ReplaceAllString(body, `Reason: $1. You can submit a new price request`)
	case healthQueueBodyPattern.MatchString(body):
		return healthQueueBodyPattern.ReplaceAllString(body, `Open the review queue to check ($1)`)
	case couponExpiryBodyPattern.MatchString(body):
		return couponExpiryBodyPattern.ReplaceAllString(body, `Your $1 coupon (balance $2) is expiring soon. It can't be used after the deadline.`)
	case couponReissueBodyPattern.MatchString(body):
		return couponReissueBodyPattern.ReplaceAllString(body, `We reissued the portion used on a Standard request that ended due to operator or coach circumstances. New $1 coupon: usable on requests of ¥3,000 or more / valid for 6 months from issue / only the recipient can use it / no cash refund / one per request`)
	case strings.HasPrefix(body, "証拠の提出期限を取得できませんでした。"):
		rest := strings.TrimPrefix(body, "証拠の提出期限を取得できませんでした。Stripe のダッシュボードで期限を確かめて対応してください。")
		return "Could not retrieve the evidence deadline. Check the deadline in the Stripe dashboard and respond in time." + localizeDisputeHoldSuffix(rest)
	case disputeDeadlinePattern.MatchString(body):
		loc := disputeDeadlinePattern.FindStringIndex(body)
		head := disputeDeadlinePattern.ReplaceAllString(body[:loc[1]], `Evidence deadline: $1-$2-$3 $4 (JST). Respond in the Stripe dashboard by the deadline.`)
		return head + localizeDisputeHoldSuffix(body[loc[1]:])
	case strings.HasPrefix(body, "コード："):
		// 招待コード使用の運営向け本文。行の見出しだけを英語にする（値はそのまま）。
		r := strings.NewReplacer(
			"コード：", "Code: ",
			"宛先：", "Intended for: ",
			"使用者：ユーザーID ", "Used by: user ID ",
			"日時：", "At: ",
			"（なし）", "(none)",
			"（記録なし）", "(not recorded)",
		)
		return r.Replace(body)
	case strings.HasPrefix(body, "コーチID "):
		return "Coach ID " + strings.TrimPrefix(body, "コーチID ")
	}
	return body
}

// localizeDisputeHoldSuffix は、異議申立ての保全ホールド結果の定型文を英語にする。
func localizeDisputeHoldSuffix(s string) string {
	r := strings.NewReplacer(
		"保全ホールドを自動で立てました（動画添削 ", "Retention hold placed automatically (video review: ",
		"保全ホールドを自動で立てました（サポートプラン ", "Retention hold placed automatically (support plan: ",
		"件）", ")",
	)
	return r.Replace(s)
}

// relocalizeNotificationText は、ベルの既存通知を読み取り時に現在の表示言語へ合わせ直す
// （C-9）。挿入時に固定された言語のまま表示言語の変更に追随しない問題への対処。
// 英語へは既存の localizePushMessage を使い、日本語へは固定文テーブルの逆引きと
// 主要パターンの逆変換を行う。逆変換できない自由文（お知らせ本文など）はそのまま返す。
// お知らせのベルは ListMyNotifications が announcements から現在の言語で選び直す。
func relocalizeNotificationText(locale, title, body string) (string, string) {
	if normalizeLocale(locale) == "en" {
		msg := localizePushMessage(locale, push.Message{Title: title, Body: body})
		return msg.Title, msg.Body
	}
	if ja, ok := pushTitleJA[title]; ok {
		title = ja
	} else {
		title = delocalizeNotificationTitlePattern(title)
	}
	if ja, ok := pushBodyJA[body]; ok {
		body = ja
	} else {
		body = delocalizeNotificationBodyPattern(body)
	}
	return title, body
}

var (
	pushTitleJA = invertPushTable(pushTitleEN)
	pushBodyJA  = invertPushTable(pushBodyEN)
)

// invertPushTable は固定文テーブルを英→日に反転する。同じ英語に複数の日本語が
// 対応する場合は、辞書順で最初の日本語に決めて決定的にする。
func invertPushTable(table map[string]string) map[string]string {
	keys := make([]string, 0, len(table))
	for ja := range table {
		keys = append(keys, ja)
	}
	sort.Strings(keys)
	out := make(map[string]string, len(table))
	for _, ja := range keys {
		if _, exists := out[table[ja]]; !exists {
			out[table[ja]] = ja
		}
	}
	return out
}

var (
	reviewDueTitlePatternEN    = regexp.MustCompile(`^(Standard|Premium) response due in (\d+) hours?$`)
	couponExpiryTitlePatternEN = regexp.MustCompile(`^Your referral coupon expires within (\d+) days$`)
)

func delocalizeNotificationTitlePattern(title string) string {
	if m := reviewDueTitlePatternEN.FindStringSubmatch(title); m != nil {
		return reviewPlanLabel(strings.ToLower(m[1])) + "の返却期限まであと" + m[2] + "時間"
	}
	if m := couponExpiryTitlePatternEN.FindStringSubmatch(title); m != nil {
		return "紹介特典クーポンの有効期限まであと" + m[1] + "日以内です"
	}
	if rest, ok := strings.CutPrefix(title, "Tax deadline "); ok {
		return "税務期限 " + rest
	}
	if rest, ok := strings.CutPrefix(title, "Nexus threshold "); ok {
		return "nexus閾値 " + rest
	}
	return title
}

var (
	planAcceptedBodyPatternEN  = regexp.MustCompile(`^The coach accepted your application for "(.+)"$`)
	guardianConsentPatternEN   = regexp.MustCompile(`^Your guardian consented to "(.+)"$`)
	guardianDeclinedPatternEN  = regexp.MustCompile(`^Your guardian did not consent to "(.+)"$`)
	paymentStartedPatternEN    = regexp.MustCompile(`^Payment is complete and your "(.+)" period has started$`)
	planChatBodyPatternEN      = regexp.MustCompile(`^Open the chat for "(.+)"$`)
	planStartedBodyPatternEN   = regexp.MustCompile(`^"(.+)" has started$`)
	deadlineBodyPatternEN      = regexp.MustCompile(`^Response deadline: (\d+)/(\d+) (\d+:\d{2}) \(JST\)$`)
	returnByBodyPatternEN      = regexp.MustCompile(`^Please return the review by (\d+)/(\d+) (\d+:\d{2}) \(JST\)\.$`)
	chargebackNoticePatternEN  = regexp.MustCompile(`^Chargeback amount (¥[\d,]+), deduction (¥[\d,]+)\. Reason: (.+)\. Nothing is deducted for 7 days after this notice\. You can object from your payouts screen\.$`)
	partialRefundBodyPatternEN = regexp.MustCompile(`^We refunded (.+) of your payment\.$`)
	healthQueueBodyPatternEN   = regexp.MustCompile(`^Open the review queue to check \((.+)\)$`)
)

func delocalizeNotificationBodyPattern(body string) string {
	if ja, ok := retentionDueBodyToJA(body); ok {
		return ja
	}
	switch {
	case planAcceptedBodyPatternEN.MatchString(body):
		return planAcceptedBodyPatternEN.ReplaceAllString(body, `コーチが「$1」の申し込みを承諾しました`)
	case guardianConsentPatternEN.MatchString(body):
		return guardianConsentPatternEN.ReplaceAllString(body, `保護者が「$1」に同意しました`)
	case guardianDeclinedPatternEN.MatchString(body):
		return guardianDeclinedPatternEN.ReplaceAllString(body, `保護者が「$1」に同意しませんでした`)
	case paymentStartedPatternEN.MatchString(body):
		return paymentStartedPatternEN.ReplaceAllString(body, `お支払いが済み、「$1」の期間が始まりました`)
	case planChatBodyPatternEN.MatchString(body):
		return planChatBodyPatternEN.ReplaceAllString(body, `「$1」のやりとり欄を開いてください`)
	case planStartedBodyPatternEN.MatchString(body):
		return planStartedBodyPatternEN.ReplaceAllString(body, `「$1」が始まりました`)
	case deadlineBodyPatternEN.MatchString(body):
		return deadlineBodyPatternEN.ReplaceAllString(body, `返却期限は$1月$2日 $3です`)
	case returnByBodyPatternEN.MatchString(body):
		return returnByBodyPatternEN.ReplaceAllString(body, `$1月$2日 $3までに添削を返却してください。`)
	case partialRefundBodyPatternEN.MatchString(body):
		return partialRefundBodyPatternEN.ReplaceAllString(body, `お支払いのうち $1 を返金しました。`)
	case chargebackNoticePatternEN.MatchString(body):
		return chargebackNoticePatternEN.ReplaceAllString(body, `引戻し額 $1、差引き額 $2。理由：$3。通知から7日間は差し引きません。異議は報酬画面から申し立てられます。`)
	case healthQueueBodyPatternEN.MatchString(body):
		return healthQueueBodyPatternEN.ReplaceAllString(body, `審査キューを開いて確認してください（$1）`)
	}
	return body
}
