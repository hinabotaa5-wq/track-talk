package httpx

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// 米国向け規約・プライバシー・CHDPP（consumer health data privacy）への
// 同意配線（US配線 A03）。文面の正本は Web（lib/us-legal.ts）で、API は
// 版とチェック有無だけを検証し、汎用同意ログ（consent_logs）に
// 区別・版・言語・（購入時は）注文IDを記録する。
// 文面を変えたら版を上げ、Web 側の usLegalVersions も合わせる。
// us-terms-2026-12-15・us-privacy-2026-12-15: #1841（確認質問への7日以内の回答、掲載条件・特集順の実態明記、直接取引禁止は期間の定めなく日英一致、コーチ閲覧項目にPB・目標・風速・注力点・どの選手かを追加）。CHDPPは変更なし。
// us-terms-2026-12-15c: 本体 #1882（プレミアム上限を合計5本に変更）。同日の us-terms-2026-12-15b と区別するため枝番にする。CHDPPは変更なし。
// us-terms-2026-12-15d・us-privacy-2026-12-15c: #1883（動画保持30日固定・確認質問新規廃止・感想即時非匿名）。
// us-terms-2026-12-15e: #1891（申込み文の健康情報検知を書き直し方式に変更）。
// us-terms-2026-12-15b・us-privacy-2026-12-15b: #1864（変更時の同意を通知＋継続利用方式に統一。US規約§10・§13、USプライバシーに変更条項追加）。同日の版と区別するため枝番にする。CHDPPは変更なし。
// us-terms-2026-12-16: 本体 #1895（受け取り口座の登録は公開掲載の条件ではない旨を§7に明記）。CHDPPは変更なし。
// us-terms-2026-12-16b・us-privacy-2026-12-16・chdpp-2026-12-16・coach-addendum-2026-12-16b:
// 英語化残件修正（4文書に「英語版が正式・日本語版と異なる場合は英語版が優先」の条項を追加。
// CHDPP の同意の形は文書の「別チェック・1年有効」を実装の単一チェックに合わせた
// （WA/NV は販売停止中。再開前に別チェック化を再判定すること）。
// 追加条項の支払期限に「完了30日目との早い方」を追加）。
// us-privacy-2026-12-17: /coaching のUTM記録例外（本体 #1927・PR #1929）を
// USプライバシー§4に反映（PostHogはコーチング画面対象外のまま）。
// us-terms-2026-12-17b・us-privacy-2026-12-17b・chdpp-2026-12-17・
// coach-addendum-2026-12-17: 本体 #1954（健康情報・翻訳の開示を実態に合わせて
// 書き直し。マスキング前提の主張を削除）。同日の版が公開済みのため枝番にする。
// us-terms-2026-12-20: 本体 #2103（責任限定条項 §12・分離可能性 §14・
// §2 の助言実施の自己責任・経過措置 §15）。効力発生日は 2027-01-18（日本時間）
// で、周知開始（掲載とベル通知の遅い方）は 2027-01-04 までに行うことが条件。
// 間に合わない場合はデプロイ・通知の前に効力発生日を後ろへ移すこと。
// プライバシー・CHDPP・追加条項は本文を変えていないため版を上げない。
// us-terms-2026-12-20b: 本体 #2088（紹介した方も紹介された方も20%OFF）。
// 同日版 us-terms-2026-12-20（#2103）と区別するため枝番にする。
// us-terms-2026-12-21: 本体 #2122（§3に日本国外に住むコーチは18歳以上のみを追記し、実装と規約を一致させる）。
// 効力発生日は 2027-01-18（日本時間）で、周知開始（掲載とベル通知の遅い方）は
// 2027-01-04 までに行うことが条件。間に合わない場合はデプロイ・通知の前に
// 効力発生日を後ろへ移すこと。
// us-terms-2026-12-21b: 本体 #2142（§4 紹介クーポンはコーチの回答返却時点で
// 有効化し、48時間期限の経過待ちを廃止）。効力はデプロイ時から、ベル送信なし。
// us-terms-2026-12-23・us-privacy-2026-12-23・chdpp-2026-12-23: 翻訳の委託先を Anthropic から
// OpenAI に変更（2026-12-23 運営者決定。規約§8・プライバシー§2・§4・CHDPP§3）。Anthropic 固有の
// 例外保持（2年・7年）の記述を削除し、OpenAI の学習不使用・不正利用監視の最長30日保持（法令等で必要な
// 場合はそれ以上）を記載。ZDR は承認を得ていない前提。追加条項は本文を変えていないため版を上げない。
// 通知＋継続利用（#1864）で、効力は掲載（デプロイ）時から。
const (
	usTermsVersion         = "us-terms-2026-12-23"
	usPrivacyVersion       = "us-privacy-2026-12-23"
	usCHDPPVersion         = "chdpp-2026-12-23"
	usCoachAddendumVersion = "coach-addendum-2026-12-17"
	// coachTermsVersion は海外コーチ向け Terms of Engagement の版
	// （Web の lib/coach-terms.ts と一致させる）。
	// 2026-12-18: 穴調査 11-4（1B. No medical advice を追加）。
	// 2026-12-21: 本体 #2137（clause 7にコーチは18歳以上を追加）。
	// 2026-12-23: 本体 #2285（プレミアムを動画単位に変更）。
	coachTermsVersion = "2026-12-23"
)

// usConsentDocuments は同意ログの区別と現行版の組。CHDPP は規約・
// プライバシーとは別のチェックで同意を取り、区別も分けて記録する。
var usConsentDocuments = []struct{ kind, version string }{
	{"us_terms", usTermsVersion},
	{"us_privacy", usPrivacyVersion},
	{"us_consumer_health_data", usCHDPPVersion},
}

// usConsentVersions は API が受け付ける版の集合（Web の usLegalVersions と同じキー）。
func usConsentVersions() map[string]string {
	return map[string]string{
		"terms":              usTermsVersion,
		"privacy":            usPrivacyVersion,
		"consumerHealthData": usCHDPPVersion,
	}
}

// usConsentVersionsCurrent は送られた版が現行版と一致するかを返す。
func usConsentVersionsCurrent(versions map[string]string) bool {
	for key, version := range usConsentVersions() {
		if versions[key] != version {
			return false
		}
	}
	return true
}

// recordUSConsents は US 規約・プライバシー・CHDPP の同意を同意ログへ記録する。
// orderID は購入時の注文ID（登録・再同意では空）。
func recordUSConsents(ctx context.Context, q *db.Queries, userID uuid.UUID, language, orderID string) error {
	return recordUSConsentsDeclared(ctx, q, userID, language, orderID, nil)
}

// recordUSConsentsDeclared は recordUSConsents に申告値（居住国変更時の
// 申告居住地など）を添える版。日本語文書への同意を記録しない US 居住者でも、
// 変更先の申告が同意ログに残るようにする。
func recordUSConsentsDeclared(ctx context.Context, q *db.Queries, userID uuid.UUID, language, orderID string, declared []byte) error {
	result := "consented"
	for _, doc := range usConsentDocuments {
		params := db.RecordConsentLogParams{
			UserID: userID, Kind: doc.kind, Version: doc.version, JudgmentResult: &result,
			DeclaredValue: declared,
		}
		if language != "" {
			lang := language
			params.Language = &lang
		}
		if orderID != "" {
			id := orderID
			params.OrderID = &id
		}
		if err := q.RecordConsentLog(ctx, params); err != nil {
			return err
		}
	}
	return nil
}

// hasInitialUSConsents は US 同意3件すべての初回同意が記録済みかを返す。
// 規約変更は通知＋継続利用で同意とみなすため（#1864）、版が古くてもよい。
func hasInitialUSConsents(ctx context.Context, q *db.Queries, userID uuid.UUID) (bool, error) {
	for _, doc := range usConsentDocuments {
		if _, err := q.LatestConsentLog(ctx, db.LatestConsentLogParams{UserID: userID, Kind: doc.kind}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			return false, err
		}
	}
	return true, nil
}

// usConsentReq は申込リクエストに埋め込む US 同意の欄。
// 米国居住の申込では、規約・プライバシーへの同意と CHDPP への同意を
// 別々のチェックで取り、版と言語を一緒に送る。
type usConsentReq struct {
	USConsent         bool              `json:"us_consent"`
	USHealthConsent   bool              `json:"us_health_consent"`
	USConsentVersions map[string]string `json:"us_consent_versions"`
	USConsentLanguage string            `json:"us_consent_language"`
}

// validateUSConsent は米国居住の申込で US 同意が必須であることを確かめる。
// 日本居住・未申告では求めない（未申告は購入資格判定で止まる）。
func validateUSConsent(fields map[string]string, country string, req usConsentReq) {
	if country != "US" {
		return
	}
	if !req.USConsent || !req.USHealthConsent || !usConsentVersionsCurrent(req.USConsentVersions) ||
		(req.USConsentLanguage != "ja" && req.USConsentLanguage != "en") {
		fields["us_consent"] = "米国向けの利用規約・プライバシーポリシーと、消費者健康データプライバシーポリシーへの同意が必要です。説明を確認して、チェックを入れてください"
	}
}
