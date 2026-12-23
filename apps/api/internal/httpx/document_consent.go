package httpx

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// Update both API and Web versions whenever a document is revised. Since #1864,
// revisions are notified by announcement and continued use counts as consent;
// a version bump alone never sends existing users back to the consent screen.
// Only users with no initial consent record see that screen.
// terms-2026-11-25b: 本体 #1031（チケット販売終了・紹介特典クーポン）。同日の terms-2026-11-25 が公開済みのため、枝番で改める。
// terms-2026-11-26・privacy-2026-11-26: 本体 #1045（生まれた年の取得、購入前チェックを未成年だけに表示）。
// terms-2026-11-26b: 本体 #1058（価格申請制に合わせ、料金・報酬の一律価格の文言を改める）。同日の terms-2026-11-26 と区別するため枝番にする。
// terms-2026-11-27・privacy-2026-11-27: 本体 #1091（添削項目・見本動画 #1086 に合わせ、回答の内容・見本動画の扱いと保管の文言を改める）。
// terms-2026-11-28: 本体 #1114（利用規約プレミアム条文追加）の版上げ追随（本 Issue）。#1114 では版が上がっていなかったため、条文追加日（2026-11-28）の版とする。
// terms-2026-12-03: 本体 #1153（第6条第8項：コーチが添削の回答で自分のレッスンや公開している SNS・ホームページを案内できる、私的な連絡先の交換は禁止のまま）。
// terms-2026-12-04: 本体 #1181（第6条第7項：返却から7日以内に1回だけ無料の確認質問とコーチの補足。第10項の有料の追加質問とは別のものと明記）。
// terms-2026-12-05・guidelines-2026-12-05・privacy-2026-12-05: 本体 #1218（コーチ登録の招待制に合わせ、利用規約 第5条・プライバシーポリシー・ガイドラインのコーチ応募の文言を改める）。privacy は本体 #1206（メニューコンテストの廃止に伴い、利用内容と退会時の削除項目の記載を改める）も同版に含む。
// privacy-2026-12-05b: 本体 #1205（選手の表示名を常に非公開にし、収集項目から表示名の公開設定を外し、公開範囲の記載を改める）。同日の privacy-2026-12-05 が公開済みのため、枝番で改める。
// privacy-2026-12-07: 本体 #1358（マイナンバーの取り扱いを外部委託の形に改める）。
// terms-2026-12-08・privacy-2026-12-08: 本体 #1438（スタンダード／プレミアムの回答期限を48時間に変更し、チケット・海外コーチ・保持期間の記述を実態に合わせる）。
// privacy-2026-12-10: 本体 #1557（海外コーチへの提供の特定同意と、提供記録を最後の提供から3年保存し退会後も保持する旨を第8条・第10条に追加）。
// terms-2026-12-08b: 本体 #1453（紹介特典クーポンを ¥2,000 に増額し、申込金額 ¥3,000 以上の申込みでのみ使えると明記する）。同日の terms-2026-12-08 と区別するため枝番にする。
// terms-2026-12-10: 本体 #1501（第7条第3号・第4号・第8条：国内コーチ報酬の3,000円未満の繰り越しを、累積型から「1回まで、翌々月15日に金額にかかわらず支払う」に戻す）。
// terms-2026-12-10・privacy-2026-12-10: 本体 #1554（未成年購入の注意＋宣言、取消し・全額返金、記録保持を23歳基準に統一）。
// terms-2026-12-11・privacy-2026-12-11: 本体 #1563（ケガ機能を閉鎖・休眠し、過去データの保持と閉鎖中の扱いを文書に追記）。
// terms-2026-12-11b: 本体 #1574（申込み対象は日本人のみ・支払いは日本発行カードのみの条件を利用規約第2条に明記）。同日の terms-2026-12-11 と区別するため枝番にする。本体 #1576（チャージバックの報酬扱いを第7条第7号に明記）も同じデプロイバッチのため同版に含む。
// terms-2026-12-11c・privacy-2026-12-11c: 本体 #1595（マイナンバー文言の前提整理。年間5万円超で提供を求める旧前提を削除し、現在取得しない旨に改める）。#1593・#1594 と同じデプロイバッチのため同版に含む。
// privacy-2026-12-11c には本体 #1601（第7条「外部送信について」に YouTube・Instagram・Wikimedia Foundation・Have I Been Pwned・Cloudflare Turnstile を追加）も同じデプロイバッチのため含む。再同意は次回一括バッチで1回だけ発生させる。
// terms-2026-12-11d・privacy-2026-12-11d: 本体 #1597（児童安全の開示例外を規約第7条第8号に、保護事案の記録保持をプライバシーポリシー第10条に追加）。次回一括バッチで再同意を1回だけ発生させる。
// privacy-2026-12-11b: 本体 #1576（解析の外部送信の公表を第7条に追加）と本体 #1577（選手の表示名を廃止し、収集項目・海外コーチへの提供項目等から表示名の記載を外す）を同じデプロイバッチのため同版に含む。同日の privacy-2026-12-11 と区別するため枝番にする。
// privacy-2026-12-11c: 本体 #1593（コーチの本名・住所・電話番号の取得・保持を第2条・第3条・第5条・第6条・第8条・第10条に追加し、提供記録の保存期間までの保持延長と未提供同意の同意から3年削除を明記）。同日の privacy-2026-12-11b と区別するため枝番にする。
// terms-2026-12-12: 本体 #1650（コーチの承認取消・活動停止の事由と通知・弁明手続、特集掲載・並び順の基準、価格申請の7日以内回答と理由付き却下を利用規約に明記）。
// terms-2026-12-12b: 本体 #1623（紹介特典クーポンを ¥1,000×2枚に分割。既存の ¥2,000 クーポンは発行時の条件のまま有効）。同日の terms-2026-12-12 と区別するため枝番にする。
// privacy-2026-12-13: 本体 #1740（海外コーチへの回答作成が運営者を販売者とする1件ごとの業務委託である旨を第8条に明記し、住所保持と提供記録の根拠表現を委託位置づけに整合させる）。
// terms-2026-12-13: US配線 A03（第2条の申込み対象を「選手が日本人の方のみ」から居住国申告に基づく対象地域へ改め、日本居住者の日本発行条件と米国居住者の発行国条件を明記する。米国向け申込みの受付開始前は米国居住の新規申込みを受け付けない旨も明記）。
// privacy-2026-12-13b: 本体 #1764（第7条の Cloudinary Free と越境移転の開示）。
// terms-2026-12-14・privacy-2026-12-14: #1765（指導の文章保持と再同意）。
// 2026-12-14: 本体 #1763（動画の保持管理と、削除・ダウンロードの開示）。
// terms-2026-12-14b・privacy-2026-12-14b・guidelines-2026-12-14: 本番点検の是正（#1796〜#1814。無料コミュニティ未提供の明記、最低年齢、同意文言、プレミアム・パイロット・特集前提、メール事業者・検疫開示）。
// privacy-2026-12-14c: 本体 #1829（海外コーチ同意ボックスの短縮と項目列挙の是正、翻訳委託の同意を登録時同意へ移し第7条末尾の一覧に翻訳用途を追加、第8条の項目列挙から体のコンディションを削除）。同日の privacy-2026-12-14b と区別するため枝番にする。
// terms-2026-12-15: #1841（運営者判断の反映。掲載条件・特集順の実態明記、プレミアム合計6本、直接取引禁止は期間の定めなく日英一致、コーチの48時間義務明記）。
// terms-2026-12-15c: 本体 #1882（プレミアム上限を合計5本・5グループに変更し、発行済みチケット1枚での申込みを可能にした）。同日の terms-2026-12-15b と区別するため枝番にする。
// terms-2026-12-15d・privacy-2026-12-15b: #1883（動画保持30日固定・確認質問新規廃止・感想即時非匿名・文の保持）。
// terms-2026-12-15e: #1891（申込み文の健康情報検知を書き直し方式に変更）。
// terms-2026-12-15b・privacy-2026-12-15: #1864（規約変更時の同意を日米統一で通知＋継続利用方式に変更。第17条・プライバシー第7条／第13条）。同日の terms-2026-12-15 と区別するため枝番にする。
// terms-2026-12-16: 本体 #1895（受け取り口座の登録をコーチ公開の条件から外し、国内コーチは登録完了まで受付停止中として表示する旨を第5条に明記）。
// guidelines-2026-12-16・privacy-2026-12-16: 英語化残件修正（ガイドラインに US 同意対象外の
// 明記、プライバシーのコーチ向け英語通知との優先関係の解消）。ガイドラインは全文英訳が
// あるが US 同意対象には含めない法務判断：無料コミュニティは未提供で、米国ユーザーの
// 禁止行為・直接取引は米国向け利用規約第9条で完結するため。英語文面は参考訳。
// privacy-2026-12-16b: 本体 #1913（翻訳開示を言語の異なるコーチとのやりとり全体に
// 広げ、日本コーチ×英語ユーザーの向きもカバーする）。同日の privacy-2026-12-16 が
// 公開済みのため枝番にする。
// terms-2026-12-16b・guidelines-2026-12-16b・privacy-2026-12-16c: 本体 #1909
// （チケット制度の完全廃止。規約のチケット条項・報酬700円・併用不可・未成年・退会の
// 記述を削除し項番号を繰り上げ、ガイドラインとプライバシーのチケット言及も削除）。
// 同日の版が公開済みのため枝番にする。最終更新日はいずれも2026年12月16日のまま。
// privacy-2026-12-17: /coaching のUTM記録例外（本体 #1927・PR #1929）を
// プライバシー文面（第2条・第7条「外部送信について」）に反映。最終更新日は
// 2026年12月17日。
// terms-2026-12-17b・privacy-2026-12-17b: 本体 #1954（健康情報・翻訳の開示を
// 実態に合わせて書き直し。健康情報が含まれることがあること、最小化は完全では
// ないこと、翻訳のためAnthropicへ送られることがあることを明記）。同日の版が
// 公開済みのため枝番にする。最終更新日は2026年12月17日のまま。
// terms-2026-12-18: 穴調査 11-4（第6条に回答が医療上の診断・治療・リハビリの指示ではない旨、
// 第7条にコーチが医療判断をしない義務を追加）。通知＋継続利用（#1864）で、再同意ゲートは出さない。
// terms-2026-12-20: 本体 #2103（第16条の賠償上限・第6条の助言実施の自己責任・
// 附則の経過措置）。効力発生日は 2027-01-18（日本時間）で、周知開始（掲載と
// ベル通知の遅い方）は 2027-01-04 までに行うことが条件。間に合わない場合は
// デプロイ・通知の前に効力発生日を後ろへ移すこと。ガイドライン・プライバシーは
// 本文を変えていないため版を上げない。
// terms-2026-12-20b: 本体 #2088（紹介した方も紹介された方も20%OFF）。
// 同日版 terms-2026-12-20（#2103）と区別するため枝番にする。最終更新日は2026年12月20日。
// terms-2026-12-21: 本体 #2122（第4条に海外コーチは18歳以上のみを追記し、実装と規約を一致させる）。
// 効力発生日は 2027-01-18（日本時間）で、周知開始（掲載とベル通知の遅い方）は
// 2027-01-04 までに行うことが条件。間に合わない場合はデプロイ・通知の前に
// 効力発生日を後ろへ移すこと。最終更新日は2026年12月21日。
// terms-2026-12-21b: 本体 #2135（規約第2条の米国ON前文面を現行の対象地域表現に
// 合わせる実態是正。特商法表示も同文面に揃える）。同日版 terms-2026-12-21
// （#2122）と区別するため枝番にする。最終更新日は2026年12月21日のまま。
// 米国版は本文無変更のため据え置く。ベル送信はせず、効力はデプロイ時から。
// terms-2026-12-21c: 本体 #2137（第3条に登録年齢は日本13歳以上・米国18歳以上、
// 第5条にコーチ登録は国内外18歳以上を明記）。実態合わせと新規条件の明記のため
// 効力はデプロイ時から、ベル送信はしない（運営者決定2026-12-21）。最終更新日は2026年12月21日。
// terms-2026-12-21d: 本体 #2142（紹介クーポンはコーチの回答返却時点で有効化し、
// 回答期限48時間の経過待ちを廃止）。利用者に有利な変更のため効力はデプロイ時から、
// ベル送信はしない（運営者決定2026-12-21）。最終更新日は2026年12月21日。
const (
	// terms-2026-12-23: 本体 #2285（プレミアムを動画単位に変更。変更前の依頼は購入時の形のまま）。
	// terms-2026-12-23b・guidelines-2026-12-23・privacy-2026-12-23: 本体 #2316（2026-12-23 法務点検の確定範囲。規約の参照・項番・
	// 未成年取消し時のクーポン・責任上限の書き方・変更手続き・合意管轄、ガイドラインの直接取引の対象にプレミアム、
	// プライバシーの運営者名・外部送信・開示請求・解析の言い切り）。周知はお知らせ＋継続利用（#1864）で、再同意ゲートとベル送信はしない。
	// terms-2026-12-23c: #2337 第7条に書面交付・相談窓口と報復禁止を追記。規約ページ掲載のみで、掲載日から14日後に効力発生。
	termsDocumentVersion      = "terms-2026-12-23c"
	guidelinesDocumentVersion = "guidelines-2026-12-23"
	privacyDocumentVersion    = "privacy-2026-12-23"
	// Provisional retention approved in #953; replace here after legal confirmation.
	documentConsentRetentionYears = 5
)

func currentDocumentVersions() map[string]string {
	return map[string]string{"terms": termsDocumentVersion, "guidelines": guidelinesDocumentVersion, "privacy": privacyDocumentVersion}
}

// hasInitialDocumentConsents は初回同意（3文書いずれかの版）の記録があるかを返す。
// 規約変更は通知＋継続利用で同意とみなすため（#1864）、版上げだけでは
// 同意画面へ送らず、購入も止めない。
func hasInitialDocumentConsents(ctx context.Context, q *db.Queries, userID uuid.UUID) (bool, error) {
	return q.HasAnyDocumentConsents(ctx, userID)
}

// hasInitialConsentsForResidence は初回同意の有無を居住国で判定する（英語化 R-01）。
// 米国居住者は US 文書3点の初回同意があればよい。切替前に日本語文書へ同意済みの
// 既存 US ユーザーは再同意ゲートに送らず（通知＋継続利用の方針）、次回の同意記録で
// US 側へ寄せるため、日本語文書の記録も同意済みとして扱う。
func hasInitialConsentsForResidence(ctx context.Context, q *db.Queries, userID uuid.UUID) (bool, error) {
	country, err := residenceCountry(ctx, q, userID)
	if err != nil {
		return false, err
	}
	if country == "US" {
		us, err := hasInitialUSConsents(ctx, q, userID)
		if err != nil || us {
			return us, err
		}
	}
	return hasInitialDocumentConsents(ctx, q, userID)
}

func (s *Server) consentDocuments(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var body struct {
		Versions   map[string]string `json:"versions"`
		USVersions map[string]string `json:"us_versions"`
		Language   string            `json:"language"`
	}
	if err := DecodeJSON(r, &body); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if body.Language != "" && body.Language != "ja" && body.Language != "en" {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "入力内容を確認してください")
		return
	}
	// 米国居住者は US 規約・プライバシー・CHDPP（英語版が正式）への同意だけを取り、
	// 日本語文書への同意は求めず記録もしない（英語化 R-01。ガイドラインは全文
	// 英訳があるが US 同意対象に含めない法務判断。上記の版注記を参照）。
	// 旧クライアントが日本語文書の版を
	// 併せて送ってきても、US 居住者については記録しない。
	// それ以外の居住者は従来どおり日本語文書3点の現行版への同意を取る。
	country, err := residenceCountry(r.Context(), s.q, p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if country == "US" {
		if !usConsentVersionsCurrent(body.USVersions) {
			Error(w, http.StatusConflict, "consent_version_changed", "説明の内容が更新されています。もう一度確認して同意してください")
			return
		}
		if body.Language == "" {
			Error(w, http.StatusUnprocessableEntity, "validation_error", "入力内容を確認してください")
			return
		}
	} else {
		for document, version := range currentDocumentVersions() {
			if body.Versions[document] != version {
				Error(w, http.StatusConflict, "consent_version_changed", "説明の内容が更新されています。もう一度確認して同意してください")
				return
			}
		}
	}

	ctx := r.Context()
	err = s.txRaw(ctx, func(q *db.Queries, tx pgx.Tx) error {
		if country != "US" {
			if err := q.RecordDocumentConsents(ctx, db.RecordDocumentConsentsParams{
				UserID: p.ID, TermsVersion: termsDocumentVersion, GuidelinesVersion: guidelinesDocumentVersion, PrivacyVersion: privacyDocumentVersion,
			}); err != nil {
				return err
			}
			// 汎用同意ログ（CM-04）にも区別・版・言語・判定結果を残す。
			result := "consented"
			for document, version := range currentDocumentVersions() {
				params := db.RecordConsentLogParams{UserID: p.ID, Kind: document, Version: version, JudgmentResult: &result}
				if body.Language != "" {
					params.Language = &body.Language
				}
				if err := q.RecordConsentLog(ctx, params); err != nil {
					return err
				}
			}
		}
		if country == "US" {
			if err := recordUSConsents(ctx, q, p.ID, body.Language, ""); err != nil {
				return err
			}
		}
		if err := q.RecordCoachingTextRetentionConsent(ctx, p.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM video_retention_document_refusals WHERE user_id = $1`, p.ID)
		return err
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
