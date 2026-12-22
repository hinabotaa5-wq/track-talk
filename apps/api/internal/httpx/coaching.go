package httpx

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
)

// 18歳未満の月の上限で選べる金額。nil は上限なし。
// 保護者が払うパーソナル指導・サポートプランなどにかかる上限で、本人が自分で払う分の上限（selfPayLimitOptions）とは別。
var guardianLimitOptions = []int32{1000, 3000, 5000}

// 親が上限を選ばなかったときの金額。
const defaultGuardianLimitYen int32 = 3000

// 本人が自分で払う動画添削・追加相談の、月の上限で保護者が選べる金額。上限なしは選べない。
var selfPayLimitOptions = []int32{1500, 3000, 5000, 10000}

// 保護者が本人の支払いの上限を選ばなかったときの金額（いちばん低い候補）。
const defaultSelfPayLimitYen int32 = 1500

// isMinor は、生まれた年月から18歳未満かを判定する。
// 誕生日が分からないので、生まれた月の翌月1日を18歳の誕生日とみなす（大人として扱うのが遅れる側に倒す）。
func isMinor(birthMonth, now time.Time) bool {
	adult := time.Date(birthMonth.Year()+18, birthMonth.Month()+1, 1, 0, 0, 0, 0, jst.Zone)
	return now.In(jst.Zone).Before(adult)
}

// parseBirthMonth は "2009-04" の形を受け取り、その月の1日を返す。
func parseBirthMonth(raw string, now time.Time) (time.Time, string) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return time.Time{}, "生まれた年月を入力してください"
	}
	month, err := time.Parse("2006-01", value)
	if err != nil {
		return time.Time{}, "生まれた年月が不正です"
	}
	today := now.In(jst.Zone)
	thisMonth := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
	if month.After(thisMonth) {
		return time.Time{}, "生まれた年月が不正です"
	}
	if month.Before(time.Date(today.Year()-100, today.Month(), 1, 0, 0, 0, 0, time.UTC)) {
		return time.Time{}, "生まれた年月が不正です"
	}
	// 13年前の月より後は確実に13歳未満（本体 #1959。規約第3条）。
	if month.After(time.Date(today.Year()-13, today.Month(), 1, 0, 0, 0, 0, time.UTC)) {
		return time.Time{}, "13歳未満の方は登録できません"
	}
	return month, ""
}

func newGuardianToken() (token, hash string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(buf)
	return token, hashGuardianToken(token), nil
}

func hashGuardianToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func guardianStatusJSON(c db.GuardianConsent) map[string]any {
	return map[string]any{
		"status":            c.Status,
		"monthly_limit_yen": c.MonthlyLimitYen,
		"allow_publish":     c.AllowPublish,
		"consented_at":      c.ConsentedAt,
		"guardian_email":    c.GuardianEmail,
		// 本人が自分で払う動画添削・追加相談の月の上限と、今月の合計（writeCoachingMe で入れる）。
		"self_pay_limit_yen": c.SelfPayLimitYen,
		"month_spent_yen":    nil,
	}
}

// coachingMe は、添削を頼む前に必要な状態（年齢、保護者の同意、通知を受け取る端末の数）を返す。
func (s *Server) coachingMe(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	w, read := s.coachingReadOnSuccess(w, r, p.ID, "player", nil, "/me/coaching")
	defer read()
	s.writeCoachingMe(w, r, p)
}

func (s *Server) writeCoachingMe(w http.ResponseWriter, r *http.Request, p db.Profile) {
	out := map[string]any{
		"birth_month":  nil,
		"is_minor":     nil,
		"guardian":     nil,
		"push_devices": int64(0),
		// 動画添削を申し込めるか（支払いのある環境では誰でも。本体 #569、#1546）。
		"review_open": s.reviewOpenTo(p),
		// 購入前チェックを出す相手か（本体 #1045）。profileJSON と同じ判定。
		"purchase_notice_required": purchaseNoticeRequired(p, time.Now()),
	}
	if p.BirthMonth != nil {
		out["birth_month"] = p.BirthMonth.Format("2006-01")
	}
	if p.BirthMonth != nil || p.BirthYear != nil {
		// 生年と生年月の若い方で判定する（矛盾データでも成人化しない。本体 #1959）。
		out["is_minor"] = possiblyMinor(p, time.Now())
	}
	consent, err := s.q.GetGuardianConsentByMinor(r.Context(), p.ID)
	switch {
	case err == nil:
		g := guardianStatusJSON(consent)
		// 今月、本人が自分で払った動画添削・追加相談の合計。購入の前に「あと何円」を出すのに使う。
		spent, err := s.q.SumMinorSelfPaidSpend(r.Context(), db.SumMinorSelfPaidSpendParams{MinorID: p.ID})
		if err != nil {
			MapDBError(w, err)
			return
		}
		g["month_spent_yen"] = spent
		out["guardian"] = g
	case !errors.Is(err, pgx.ErrNoRows):
		MapDBError(w, err)
		return
	}
	devices, err := s.q.CountPushSubscriptions(r.Context(), p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	out["push_devices"] = devices
	JSON(w, http.StatusOK, out)
}

type birthMonthReq struct {
	BirthMonth string `json:"birth_month"`
}

func (s *Server) setBirthMonth(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var req birthMonthReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if p.BirthMonth != nil {
		Error(w, http.StatusConflict, "conflict", "生まれた年月はすでに登録されています。変更はお問い合わせからお願いします")
		return
	}
	month, message := parseBirthMonth(req.BirthMonth, time.Now())
	if message != "" {
		FieldError(w, map[string]string{"birth_month": message})
		return
	}
	// 申告済みの生年と矛盾する生年月は受け付けない（未成年→成人・成人→未成年の
	// どちらの書き換えも防ぐ。本体 #1959。誤登録の訂正は問い合わせ経由）。
	if p.BirthYear != nil && month.Year() != int(*p.BirthYear) {
		FieldError(w, map[string]string{"birth_month": "登録済みの生まれた年と一致する年月を入力してください。変更はお問い合わせからお願いします"})
		return
	}
	updated, err := s.q.SetBirthMonth(r.Context(), db.SetBirthMonthParams{ID: p.ID, BirthMonth: &month})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "生まれた年月はすでに登録されています。変更はお問い合わせからお願いします")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	s.writeCoachingMe(w, r, updated)
}

// 保護者の同意のリンクを1日（日本時間）に送れる回数。
const guardianLinkDailyLimit int32 = 5

// guardianLinkGlobalDailyCeiling は、保護者リンクのメール全体の24時間上限（本体 #2182）。
// 利用者単位の上限（5通/日）だけではアカウントを増やして回避でき、認証メールと
// 共有する送信枠（500通/日）を焼き切る。問い合わせ・通報の運営者通知の全体上限
// （operatorNoticeDailyCeiling、60通/24時間）と同じ水準にし、通常量では届かない
// 天井として、確認メール・運用警告の枠を残す。
const guardianLinkGlobalDailyCeiling = 60

// errGuardianLinkGlobalLimit は全体上限に達したことを表す。
var errGuardianLinkGlobalLimit = errors.New("guardian link global daily limit reached")

type guardianLinkReq struct {
	GuardianEmail string `json:"guardian_email"`
}

// issueGuardianLink は、18歳未満の本人に頼まれて、保護者のリンクを保護者のメールあてに送る。
// 同意前は同意用のリンク、同意済みのときはプランへの同意・お支払いと同意の取り消しができる
// 管理用リンク（guardianManageLinkMail）を送る。どちらも発行から30日有効。
// 本人だけで同意を済ませられないよう、トークンは本人には返さない（メールの中にだけある）。
// 送り直すと前のリンクは使えなくなる。保護者が一度答えたあとは、送り先は前と同じアドレスだけ。
func (s *Server) issueGuardianLink(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	if p.BirthMonth == nil {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "先に生まれた年月を登録してください")
		return
	}
	if under13Certain(p, time.Now()) {
		Error(w, http.StatusUnprocessableEntity, "under_13_not_allowed", "13歳未満の方は登録・申込みできません")
		return
	}
	if !possiblyMinor(p, time.Now()) {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "18歳以上の人は保護者の同意はいりません")
		return
	}
	// 米国は成人のみで、未成年対応は将来フェーズ。保護者ページ・規約・支払いも
	// 国内前提のままなので、米国申告者には保護者リンクを発行しない
	// （英語化残件レーンBの判断。理由は報告に明記）。
	country, err := residenceCountry(r.Context(), s.q, p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if country == "US" {
		Error(w, http.StatusUnprocessableEntity, "guardian_not_available_us", "米国居住の方は、保護者同意の手続きを利用できません。18歳以上の方のみお申し込みいただけます")
		return
	}
	var req guardianLinkReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	current, err := s.q.GetGuardianConsentByMinor(r.Context(), p.ID)
	exists := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		MapDBError(w, err)
		return
	}
	email := strings.TrimSpace(req.GuardianEmail)
	if email == "" && exists && current.GuardianEmail != nil {
		email = *current.GuardianEmail
	}
	if e := ContactEmail(email); e != "" {
		if email == "" {
			e = "保護者のメールアドレスを入力してください"
		}
		FieldError(w, map[string]string{"guardian_email": e})
		return
	}
	if identity, _ := userIdentity(r.Context()); identity.Email != "" && strings.EqualFold(identity.Email, email) {
		FieldError(w, map[string]string{"guardian_email": "自分のメールアドレスではなく、保護者のメールアドレスを入力してください"})
		return
	}
	if exists && current.Status != "pending" && (current.GuardianEmail == nil || !strings.EqualFold(*current.GuardianEmail, email)) {
		Error(w, http.StatusConflict, "guardian_email_locked", "保護者が一度答えたあとは、送り先のメールアドレスを変えられません。変えたいときはお問い合わせください")
		return
	}
	if !s.mail.Configured() {
		Error(w, http.StatusServiceUnavailable, "mail_unavailable", "いまは保護者にメールを送れません。しばらくしてからお試しください")
		return
	}
	token, hash, err := newGuardianToken()
	if err != nil {
		Error(w, http.StatusInternalServerError, "internal_error", "サーバーエラーが発生しました")
		return
	}
	// 新しいリンクに差し替えるのは、メールを送れたときだけ。送れなかったら、
	// 保護者が持っている前のリンクを使えるままにし、1日の回数も減らさない。
	var consent db.GuardianConsent
	errMail := errors.New("guardian link mail")
	err = s.txRaw(r.Context(), func(q *db.Queries, tx pgx.Tx) error {
		// 全体上限（本体 #2182）は、送信記録（link_sent）と同じトランザクションで
		// 数える。advisory lockで同時送信を直列化し、数えてから送るまでの
		// すり抜けを防ぐ。送信記録も同じトランザクションに入れることで、
		// 次の送信の集計に必ず数えられる。
		if _, err := tx.Exec(r.Context(),
			`SELECT pg_advisory_xact_lock(hashtextextended('guardian-link-global-limit', 0))`); err != nil {
			return err
		}
		var sent int
		if err := tx.QueryRow(r.Context(),
			`SELECT count(*) FROM guardian_consent_events
			 WHERE event = 'link_sent' AND created_at > now() - interval '24 hours'`).Scan(&sent); err != nil {
			return err
		}
		if sent >= guardianLinkGlobalDailyCeiling {
			return errGuardianLinkGlobalLimit
		}
		var err error
		consent, err = q.IssueGuardianLink(r.Context(), db.IssueGuardianLinkParams{
			MinorID: p.ID, TokenHash: hash, GuardianEmail: &email, DailyLimit: guardianLinkDailyLimit,
		})
		if err != nil {
			return err
		}
		// 同意済みの送り直しは、同意のお願いではなく管理用リンクを送る。管理用リンクの
		// 差し替えも同じトランザクションに入れ、メールを送れなかったら前のリンクを残す。
		msg := guardianLinkMail(email, s.cfg.WebBaseURL+"/guardian/"+token, p.Locale)
		if consent.Status == "consented" {
			link, err := s.newGuardianManageLink(r.Context(), q, p.ID)
			if err != nil {
				return err
			}
			msg = guardianManageLinkMail(email, link, p.Locale)
		}
		if err := s.sendMailOnce(r.Context(), msg, "guardian-link-"+hash); err != nil {
			slog.Warn("guardian link mail", "err", err)
			return errMail
		}
		recordGuardianEvent(r.Context(), q, db.InsertGuardianConsentEventParams{
			MinorID: p.ID, Event: "link_sent", GuardianEmail: &email, Ip: optionalText(clientIP(r)),
		})
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, errGuardianLinkGlobalLimit) {
		Error(w, http.StatusTooManyRequests, "rate_limited", "今日はこれ以上送れません。明日もう一度お試しください")
		return
	}
	if errors.Is(err, errMail) {
		Error(w, http.StatusBadGateway, "mail_failed", "保護者にメールを送れませんでした。アドレスを確かめて、もう一度お試しください")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	noticeKind := "consent_request"
	if consent.Status == "consented" {
		noticeKind = "consented"
	}
	if _, err := s.q.CreateGuardianNotice(r.Context(), db.CreateGuardianNoticeParams{
		ID: uuid.New(), MinorID: p.ID, Kind: noticeKind, GuardianEmail: email, Status: "sent",
	}); err != nil {
		slog.Error("guardian notice", "kind", noticeKind, "err", err)
	}
	JSON(w, http.StatusCreated, guardianStatusJSON(consent))
}

// guardianLinkMail は、保護者に送る同意のお願い。保護者のページ（サポートプランの同意）の確定文面に合わせている。
// locale は未成年本人の表示言語（英語表示の家庭には英語で送る）。
func guardianLinkMail(to, link, locale string) mail.Message {
	if locale == "en" {
		return mail.Message{
			To:      to,
			Subject: "Consent request for your child's support plan on TrackTalk",
			Text: "Thank you for using TrackTalk.\n" +
				"A consent request has arrived from your child's account to use a support plan (one month of ongoing support).\n\n" +
				"A parent or guardian's consent is required for a minor to use a support plan. Please open the link below, review the details, and complete the consent process.\n\n" +
				"Consent page: " + link + "\n" +
				"(The link is valid for 30 days and can be used to consent once.)\n\n" +
				"After you consent, you will be able to review each plan your child applies for and give consent and payment for it. Plans with a fee are paid by the parent or guardian by credit card.\n\n" +
				"If you do not recognize this request, please discard this email. Without your consent, your child cannot use a support plan.\n\n" +
				"\nTrackTalk",
		}
	}
	return mail.Message{
		To:      to,
		Subject: "お子さまの継続プラン利用についての同意のお願い",
		Text: guardianMailGreeting +
			"お子さまのアカウントから、継続プラン（1ヶ月の継続サポート）を利用するための同意依頼が届いています。\n\n" +
			"未成年のお子さまが継続プランを利用するには、保護者の方の同意が必要です。下記のリンクから、内容をご確認のうえ、同意のお手続きをお願いいたします。\n\n" +
			"同意手続きはこちら：" + link + "\n" +
			"（リンクの有効期限は30日です。このリンクからは1回だけ同意できます。）\n\n" +
			"同意いただくと、コーチが引き受けたお子さまのお申し込みについて、プランごとに内容を確認し、同意とお支払いができるようになります。お支払いがあるプランは、保護者の方がクレジットカードでお支払いいただきます。\n\n" +
			"心当たりがない場合は、このメールを破棄してください。同意しない限り、お子さまが継続プランを利用することはありません。\n" +
			guardianMailSignature,
	}
}

// guardianByToken は、保護者のリンクを確かめる。同意用のリンク（本人が送ったもの。出してから30日）か、
// 上限の変更・撤回のためのリンク（保護者へのメールに入れたもの。作ってから30日）のどちらか。
func (s *Server) guardianByToken(w http.ResponseWriter, r *http.Request) (guardianAccess, bool) {
	const gone = "このリンクは使えません（リンクの有効期限は発行から30日です）。お子さまにTrackTalkへログインしてもらい、「継続プランの準備」ページ（/me/coaching）から新しいリンクをメールで送ってもらってください"
	token := chi.URLParam(r, "token")
	if len(token) != 43 {
		Error(w, http.StatusNotFound, "not_found", gone)
		return guardianAccess{}, false
	}
	hash := hashGuardianToken(token)
	consent, err := s.q.GetGuardianConsentByToken(r.Context(), hash)
	if err == nil {
		return guardianAccess{hash: hash, consent: consent}, true
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		MapDBError(w, err)
		return guardianAccess{}, false
	}
	consent, err = s.q.GetGuardianConsentByManageLink(r.Context(), hash)
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", gone)
		return guardianAccess{}, false
	}
	if err != nil {
		MapDBError(w, err)
		return guardianAccess{}, false
	}
	return guardianAccess{hash: hash, consent: consent, manage: true}, true
}

// guardianPublicJSON は保護者のページに返す内容。子のアカウントの情報は含めない。
// can_consent は、このリンクで同意できるか（同意用のリンクで、まだ同意に使っていない）。
func guardianPublicJSON(a guardianAccess) map[string]any {
	c := a.consent
	options := make([]any, 0, len(guardianLimitOptions)+1)
	for _, v := range guardianLimitOptions {
		options = append(options, v)
	}
	options = append(options, nil)
	canConsent := !a.manage && c.Status != "consented" && (c.ConsentTokenHash == nil || *c.ConsentTokenHash != a.hash)
	return map[string]any{
		"can_consent":       canConsent,
		"terms_version":     guardianTermsVersion,
		"status":            c.Status,
		"guardian_name":     c.GuardianName,
		"relationship":      c.Relationship,
		"monthly_limit_yen": c.MonthlyLimitYen,
		"allow_publish":     c.AllowPublish,
		"consented_at":      c.ConsentedAt,
		"limit_options":     options,
		"default_limit_yen": defaultGuardianLimitYen,
		// 本人が自分で払う動画添削・追加相談の月の上限。
		"self_pay_limit_yen":         c.SelfPayLimitYen,
		"self_pay_limit_options":     selfPayLimitOptions,
		"default_self_pay_limit_yen": defaultSelfPayLimitYen,
	}
}

func (s *Server) getGuardian(w http.ResponseWriter, r *http.Request) {
	a, ok := s.guardianByToken(w, r)
	if !ok {
		return
	}
	JSON(w, http.StatusOK, guardianPublicJSON(a))
}

// parseGuardianLimit は月の上限を読む。項目がなければ既定の3,000円、null なら上限なし。
func parseGuardianLimit(raw json.RawMessage) (*int32, bool) {
	if len(raw) == 0 {
		v := defaultGuardianLimitYen
		return &v, true
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, true
	}
	var v int32
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, false
	}
	for _, option := range guardianLimitOptions {
		if v == option {
			return &v, true
		}
	}
	return nil, false
}

// parseSelfPayLimit は、本人が自分で払う分の月の上限を読む。項目がなければ fallback。候補にない値と null は不正。
func parseSelfPayLimit(raw json.RawMessage, fallback int32) (int32, bool) {
	if len(raw) == 0 {
		return fallback, true
	}
	var v int32
	if err := json.Unmarshal(raw, &v); err != nil {
		return 0, false
	}
	for _, option := range selfPayLimitOptions {
		if v == option {
			return v, true
		}
	}
	return 0, false
}

type guardianConsentReq struct {
	GuardianName    string          `json:"guardian_name"`
	Relationship    string          `json:"relationship"`
	MonthlyLimitYen json.RawMessage `json:"monthly_limit_yen"`
	SelfPayLimitYen json.RawMessage `json:"self_pay_limit_yen"`
	AllowPublish    bool            `json:"allow_publish"`
	Agree           bool            `json:"agree"`
}

// consentGuardian は、保護者が同意する。同意用のリンクからだけ、1つのリンクにつき1回だけできる。
// 同意した日時・IP・同意した文面の版を残し、保護者に確認のメール（上限の変更・撤回のリンク入り）を送る。
func (s *Server) consentGuardian(w http.ResponseWriter, r *http.Request) {
	a, ok := s.guardianByToken(w, r)
	if !ok {
		return
	}
	current := a.consent
	if a.manage {
		Error(w, http.StatusForbidden, "consent_link_required", "同意は、お子さんが送った同意用のリンクからだけできます")
		return
	}
	if current.Status == "consented" {
		Error(w, http.StatusConflict, "already_consented", "すでに同意済みです")
		return
	}
	if current.ConsentTokenHash != nil && *current.ConsentTokenHash == a.hash {
		Error(w, http.StatusConflict, "consent_link_used", "このリンクは同意に使用済みです。もう一度同意する場合は、お子さまにTrackTalkへログインしてもらい、「継続プランの準備」ページ（/me/coaching）から新しいリンクをメールで送ってもらってください")
		return
	}
	var req guardianConsentReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	fields := map[string]string{}
	name := strings.TrimSpace(req.GuardianName)
	switch n := len([]rune(name)); {
	case n == 0:
		fields["guardian_name"] = "保護者のお名前を入力してください"
	case n > 50:
		fields["guardian_name"] = "お名前は50文字以内で入力してください"
	}
	switch req.Relationship {
	case "father", "mother", "other":
	default:
		fields["relationship"] = "続柄を選んでください"
	}
	limit, valid := parseGuardianLimit(req.MonthlyLimitYen)
	if !valid {
		fields["monthly_limit_yen"] = "月の上限を選んでください"
	}
	selfPay, valid := parseSelfPayLimit(req.SelfPayLimitYen, defaultSelfPayLimitYen)
	if !valid {
		fields["self_pay_limit_yen"] = "お子さんが支払う月の上限を選んでください"
	}
	if !req.Agree {
		fields["agree"] = "内容を確認して、同意にチェックを入れてください"
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}
	relationship := req.Relationship
	ip := clientIP(r)
	terms := guardianTermsVersion
	var consent db.GuardianConsent
	err := s.tx(r.Context(), func(q *db.Queries) error {
		var err error
		consent, err = q.ConsentGuardian(r.Context(), db.ConsentGuardianParams{
			TokenHash:       a.hash,
			GuardianName:    &name,
			Relationship:    &relationship,
			MonthlyLimitYen: limit,
			SelfPayLimitYen: selfPay,
			AllowPublish:    req.AllowPublish,
			ConsentIp:       optionalText(ip),
			TermsVersion:    &terms,
		})
		if err != nil {
			return err
		}
		return q.InsertGuardianConsentEvent(r.Context(), db.InsertGuardianConsentEventParams{
			MinorID: consent.MinorID, Event: "consented", GuardianEmail: consent.GuardianEmail,
			GuardianName: &name, Relationship: &relationship, SelfPayLimitYen: &selfPay,
			TermsVersion: &terms, Ip: optionalText(ip),
		})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "consent_link_used", "このリンクでは同意できません。お子さまにTrackTalkへログインしてもらい、「継続プランの準備」ページ（/me/coaching）から新しいリンクをメールで送ってもらってください")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	s.notifyGuardianConsented(r.Context(), consent)
	s.sendGuardianConsentedMail(r.Context(), consent)
	JSON(w, http.StatusOK, guardianPublicJSON(guardianAccess{hash: a.hash, consent: consent}))
}

// notifyGuardianConsented は、保護者が同意したことを本人に知らせる。
// 届かなくても同意は済んでいるので、失敗は記録だけして返事を遅らせすぎない。
func (s *Server) notifyGuardianConsented(ctx context.Context, consent db.GuardianConsent) {
	s.notify(ctx, consent.MinorID, notifyImportant, push.Message{
		Title: "保護者が同意しました",
		URL:   "/me/coaching",
		Tag:   "guardian-consent",
	}, 24*time.Hour)
}

// formatYenNumber は 3000 を "3,000" にする。
func formatYenNumber(v int32) string {
	digits := strconv.Itoa(int(v))
	var b strings.Builder
	for i, c := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// guardianSettingsReq は、同意したあとの設定の変更。送らなかった項目は今のまま。
type guardianSettingsReq struct {
	MonthlyLimitYen json.RawMessage `json:"monthly_limit_yen"`
	SelfPayLimitYen json.RawMessage `json:"self_pay_limit_yen"`
	AllowPublish    *bool           `json:"allow_publish"`
}

// updateGuardian は、保護者が月の上限と公開の可否を変える。同意用・変更用のどちらのリンクからでもできる。
// 本人が自分で払う分の上限の変更は、証跡に残す。
func (s *Server) updateGuardian(w http.ResponseWriter, r *http.Request) {
	a, ok := s.guardianByToken(w, r)
	if !ok {
		return
	}
	if a.consent.Status != "consented" {
		Error(w, http.StatusConflict, "conflict", "同意したあとに変更できます")
		return
	}
	var req guardianSettingsReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	if len(req.MonthlyLimitYen) == 0 && len(req.SelfPayLimitYen) == 0 && req.AllowPublish == nil {
		FieldError(w, map[string]string{"self_pay_limit_yen": "変更する項目を選んでください"})
		return
	}
	fields := map[string]string{}
	var consent db.GuardianConsent
	err := s.tx(r.Context(), func(q *db.Queries) error {
		before, err := q.GetGuardianConsentByMinor(r.Context(), a.consent.MinorID)
		if err != nil {
			return err
		}
		limit := before.MonthlyLimitYen
		if len(req.MonthlyLimitYen) > 0 {
			var valid bool
			if limit, valid = parseGuardianLimit(req.MonthlyLimitYen); !valid {
				fields["monthly_limit_yen"] = "月の上限を選んでください"
			}
		}
		selfPay, valid := parseSelfPayLimit(req.SelfPayLimitYen, before.SelfPayLimitYen)
		if !valid {
			fields["self_pay_limit_yen"] = "お子さんが支払う月の上限を選んでください"
		}
		if len(fields) > 0 {
			return errInvalidSettings
		}
		allowPublish := before.AllowPublish
		if req.AllowPublish != nil {
			allowPublish = *req.AllowPublish
		}
		consent, err = q.UpdateGuardianSettings(r.Context(), db.UpdateGuardianSettingsParams{
			MinorID:         a.consent.MinorID,
			MonthlyLimitYen: limit,
			AllowPublish:    allowPublish,
			SelfPayLimitYen: selfPay,
		})
		if err != nil {
			return err
		}
		if before.SelfPayLimitYen == selfPay {
			return nil
		}
		return q.InsertGuardianConsentEvent(r.Context(), db.InsertGuardianConsentEventParams{
			MinorID: consent.MinorID, Event: "limit_changed", GuardianEmail: consent.GuardianEmail,
			SelfPayLimitYen: &selfPay, PreviousSelfPayLimitYen: &before.SelfPayLimitYen, Ip: optionalText(clientIP(r)),
		})
	})
	if errors.Is(err, errInvalidSettings) {
		FieldError(w, fields)
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "同意したあとに変更できます")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	a.consent = consent
	JSON(w, http.StatusOK, guardianPublicJSON(a))
}

var errInvalidSettings = errors.New("invalid guardian settings")

// declineGuardian は、同意する前に「同意しない」と答える。同意用のリンクからだけ。
func (s *Server) declineGuardian(w http.ResponseWriter, r *http.Request) {
	a, ok := s.guardianByToken(w, r)
	if !ok {
		return
	}
	if a.manage {
		Error(w, http.StatusConflict, "conflict", "同意を取りやめる場合は「同意を取り消す」を選んでください")
		return
	}
	consent, err := s.q.DeclineGuardian(r.Context(), a.hash)
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "同意を取りやめる場合は「同意を取り消す」を選んでください")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	recordGuardianEvent(r.Context(), s.q, db.InsertGuardianConsentEventParams{
		MinorID: consent.MinorID, Event: "declined", GuardianEmail: consent.GuardianEmail, Ip: optionalText(clientIP(r)),
	})
	a.consent = consent
	JSON(w, http.StatusOK, guardianPublicJSON(a))
}

// revokeGuardian は、保護者が同意を取り消す。以後は保護者のページからプランへの同意・お支払いができなくなる。
func (s *Server) revokeGuardian(w http.ResponseWriter, r *http.Request) {
	a, ok := s.guardianByToken(w, r)
	if !ok {
		return
	}
	consent, err := s.q.RevokeGuardian(r.Context(), a.consent.MinorID)
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "まだ同意していません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 取り消したら保護者のページのリンクはすべて失効させる。再び同意したときに古いリンクが生き返らないようにする（穴調査 1-1）。
	// 同意用のリンク（このリンクが同意用なら）は状態の確認のため残す。
	if err := s.q.DeleteGuardianManageLinks(r.Context(), consent.MinorID); err != nil {
		slog.Error("guardian manage links revoke", "err", err)
	}
	recordGuardianEvent(r.Context(), s.q, db.InsertGuardianConsentEventParams{
		MinorID: consent.MinorID, Event: "revoked", GuardianEmail: consent.GuardianEmail,
		SelfPayLimitYen: &consent.SelfPayLimitYen, Ip: optionalText(clientIP(r)),
	})
	s.notify(r.Context(), consent.MinorID, notifyImportant, push.Message{
		Title: "保護者が同意を取り消しました",
		Body:  "新しい継続プランを始めるには、もう一度保護者の同意が必要です",
		URL:   "/me/coaching",
		Tag:   "guardian-consent",
	}, 24*time.Hour)
	a.consent = consent
	JSON(w, http.StatusOK, guardianPublicJSON(a))
}

// signCoachingVideoUpload は、添削の動画を非公開でアップロードするための署名を返す。
func (s *Server) signCoachingVideoUpload(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	s.issueUpload(w, r, p.ID, "動画", true, func() (cloudinary.UploadSignature, error) {
		if wantsEager(r) {
			return s.cloud.SignedAsyncCoachingUpload(time.Now())
		}
		return s.cloud.SignedCoachingUpload(time.Now())
	})
}
