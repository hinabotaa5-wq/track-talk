package httpx

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/auth"
	"github.com/hinata/track-talk/apps/api/internal/baseprice"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type coachInviteReq struct {
	BasePrices map[string]baseprice.Price `json:"base_prices"`
	Label      string                     `json:"label"`
	// 誰に渡すかの運営用メモ（任意、本体 #1465）。本人確認には使わず、記録と抑止のためだけに持つ。
	IntendedFor string `json:"intended_for"`
	// 渡す相手のメールアドレス（必須、穴調査 2-6）。使うアカウントのログイン用メールと一致したときだけ受け付ける。
	IntendedEmail string   `json:"intended_email"`
	Name          string   `json:"name"`
	Events        []string `json:"events"`
	BestRecord    string   `json:"best_record"`
	// 記録ピルの表示モード（任意、本体 #1191）。省略時は 'best_record'。検証済みの値は displayMode に残す。
	BestRecordDisplay       bestRecordDisplay `json:"best_record_display"`
	displayMode             string
	Achievements            string   `json:"achievements"`
	Years                   *int     `json:"years"`
	SnsUrls                 []string `json:"sns_urls"`
	Hitokoto                string   `json:"hitokoto"`
	PhotoPublicID           string   `json:"photo_public_id"`
	CountryCode             string   `json:"country_code"`
	DesiredStandardPriceYen *int64   `json:"desired_standard_price_yen"`
	DesiredPremiumPriceYen  *int64   `json:"desired_premium_price_yen"`
	// 渡す相手が18歳以上であることの運営確認（本体 #2137）。コーチ登録は国内外とも
	// 18歳以上のみで、申請画面の年齢判定ではなく発行時の確認で担保する。
	Age18Confirmed bool `json:"age_18_confirmed"`
}

func coachInviteJSON(i db.CoachInviteCode) map[string]any {
	return map[string]any{
		"code": i.Code, "label": i.Label, "name": i.Name, "events": i.Events,
		"best_record": i.BestRecord, "best_record_display": i.BestRecordDisplay, "achievements": i.Achievements, "years": i.Years,
		"sns_urls": nonNilStrings(i.SnsUrls), "hitokoto": i.Hitokoto,
		"photo_public_id": i.PhotoPublicID, "country_code": i.CountryCode,
		"desired_standard_price_yen": i.DesiredStandardPriceYen,
		"desired_premium_price_yen":  i.DesiredPremiumPriceYen,
		"created_at":                 i.CreatedAt, "used_by": i.UsedBy, "used_at": i.UsedAt,
		"expires_at": i.ExpiresAt, "intended_for": i.IntendedFor, "intended_email": i.IntendedEmail,
	}
}

func validateCoachInvite(req *coachInviteReq) (map[string]string, []string, []string, string, map[string]*int64) {
	fields := map[string]string{}
	req.Label = strings.TrimSpace(req.Label)
	req.IntendedFor = strings.TrimSpace(req.IntendedFor)
	req.IntendedEmail = auth.NormalizeSignupEmail(req.IntendedEmail)
	req.Name = strings.TrimSpace(req.Name)
	req.BestRecord = strings.TrimSpace(req.BestRecord)
	req.Achievements = strings.TrimSpace(req.Achievements)
	if utf8.RuneCountInString(req.Label) > 80 {
		fields["label"] = "運営用メモは80文字以内で入力してください"
	}
	if utf8.RuneCountInString(req.IntendedFor) > 200 {
		fields["intended_for"] = "渡す相手のメモは200文字以内で入力してください"
	}
	if !validInviteEmail(req.IntendedEmail) {
		fields["intended_email"] = "渡す相手のメールアドレスを入力してください"
	}
	if !req.Age18Confirmed {
		fields["age_18_confirmed"] = "渡す相手が18歳以上であることを確認してください"
	}
	if e := coachPublicTextError("名前", req.Name, 80); e != "" {
		fields["name"] = e
	}
	events, known := normalizeCoachEvents(req.Events)
	if !known || len(events) == 0 {
		fields["events"] = "担当種目を1つ以上選んでください"
	}
	if e := coachPublicTextError("記録", req.BestRecord, 200); e != "" {
		fields["best_record"] = e
	}
	display, displayError := req.BestRecordDisplay.resolved()
	if displayError != "" {
		fields["best_record_display"] = displayError
	}
	req.displayMode = display
	if e := coachPublicTextError("成績や指導経験", req.Achievements, 500); e != "" {
		fields["achievements"] = e
	}
	sns, e := normalizeCoachSnsEntries(req.SnsUrls)
	if e != "" {
		fields["sns_urls"] = e
	}
	hitokoto, e := normalizeCoachHitokoto(req.Hitokoto)
	if e != "" {
		fields["hitokoto"] = e
	}
	if req.Years == nil {
		zero := 0
		req.Years = &zero
	}
	if *req.Years < 0 || *req.Years > 60 {
		fields["years"] = "競技年数は0〜60年で入力してください"
	}
	req.CountryCode = strings.ToUpper(strings.TrimSpace(req.CountryCode))
	if !coachCountryCodeRe.MatchString(req.CountryCode) {
		fields["country_code"] = "国コードは英字2文字（例：JP、US）で入力してください"
	}
	wanted := map[string]*int64{
		coachPlanStandard: parseCoachApplicationPrice(fields, "desired_standard_price_yen", req.DesiredStandardPriceYen),
		coachPlanPremium:  parseCoachApplicationPrice(fields, "desired_premium_price_yen", req.DesiredPremiumPriceYen),
	}
	return fields, events, sns, hitokoto, wanted
}

func (s *Server) createCoachInvite(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req coachInviteReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	fields, events, sns, hitokoto, _ := validateCoachInvite(&req)
	for plan, bp := range req.BasePrices {
		if baseprice.Validate(plan, bp) != nil {
			fields["base_prices"] = "基準通貨と最低価格を確認してください"
		}
		if (plan == coachPlanStandard && req.DesiredStandardPriceYen != nil) || (plan == coachPlanPremium && req.DesiredPremiumPriceYen != nil) {
			fields["base_prices"] = "価格の指定が重複しています"
		}
	}
	id := strings.TrimSpace(req.PhotoPublicID)
	if e := ImagePublicID(id); e != "" {
		fields["photo_public_id"] = e
	}
	if len(fields) > 0 {
		FieldError(w, fields)
		return
	}
	if !s.uploadIssuedToMe(w, r, admin.ID, id, "photo_public_id", "写真") {
		return
	}
	if err := s.cloud.ImageReady(r.Context(), id); err != nil {
		s.purgeRejectedUpload(err, "image", id)
		writeAssetReadyError(w, err, "写真")
		return
	}
	used, err := s.q.CountUnusedCoachInvitesWithPhoto(r.Context(), id)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if used > 0 {
		FieldError(w, map[string]string{"photo_public_id": "この写真は未使用の招待コードですでに使われています"})
		return
	}
	for range 3 {
		code, err := newDemoCode()
		if err != nil {
			Error(w, http.StatusInternalServerError, "internal_error", "サーバーエラーが発生しました")
			return
		}
		invite, err := s.createCoachInviteTx(r, admin.ID, db.CreateCoachInviteParams{
			Code: code, Label: req.Label, Name: req.Name, Events: events, BestRecord: req.BestRecord,
			BestRecordDisplay: req.displayMode,
			Achievements:      req.Achievements, Years: int16(*req.Years), SnsUrls: sns, Hitokoto: hitokoto,
			PhotoPublicID: id, CountryCode: req.CountryCode, DesiredStandardPriceYen: int64ToInt32(req.DesiredStandardPriceYen),
			DesiredPremiumPriceYen: int64ToInt32(req.DesiredPremiumPriceYen), CreatedBy: &admin.ID,
			IntendedFor: req.IntendedFor, IntendedEmail: req.IntendedEmail,
		}, req.BasePrices)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			continue
		}
		if err != nil {
			MapDBError(w, err)
			return
		}
		JSON(w, http.StatusCreated, map[string]any{"invite": coachInviteJSON(invite)})
		return
	}
	Error(w, http.StatusInternalServerError, "internal_error", "サーバーエラーが発生しました")
}

// createCoachInviteTx は、招待コードの作成と運営の履歴（source=handler、対象は作ったコード）を
// 1つのトランザクションで行う（本体 #1420）。履歴が書けなければコードも作らない。
// コードの重なり（23505）はトランザクションごと捨てて、呼び出し側が別のコードで作り直す。
func (s *Server) createCoachInviteTx(r *http.Request, actor uuid.UUID, arg db.CreateCoachInviteParams, bases map[string]baseprice.Price) (db.CoachInviteCode, error) {
	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return db.CoachInviteCode{}, err
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	rates, err := q.BasePricingRates(ctx)
	if err != nil {
		return db.CoachInviteCode{}, err
	}
	for plan, bp := range bases {
		quote, err := baseprice.Calculate(plan, &bp, "JP", rates, false)
		if err != nil {
			return db.CoachInviteCode{}, err
		}
		amount := int32(quote.Amount)
		if plan == coachPlanStandard {
			arg.DesiredStandardPriceYen = &amount
		} else {
			arg.DesiredPremiumPriceYen = &amount
		}
	}
	invite, err := q.CreateCoachInvite(ctx, arg)
	if err != nil {
		return db.CoachInviteCode{}, err
	}
	if err := q.SetInviteBasePrices(ctx, arg.Code, bases); err != nil {
		return db.CoachInviteCode{}, err
	}
	if err := recordAdminActionKey(ctx, q, r, actor, "coach_invite.create", "coach_invite", maskInviteCode(invite.Code), nil, coachInviteAuditState(invite)); err != nil {
		return db.CoachInviteCode{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return db.CoachInviteCode{}, err
	}
	return invite, nil
}

// coachInviteAuditState は、招待コードの履歴に残す形。名前・記録・自己紹介などの文面と写真は残さない
// （本文を履歴に複製しない設計。中身は coach_invite_codes の行で引ける）。
// コードは伏せ字にする（穴調査 2-6。履歴の閲覧・出力から使えるコードが漏れないように）。
func coachInviteAuditState(i db.CoachInviteCode) map[string]any {
	return map[string]any{
		"code":                       maskInviteCode(i.Code),
		"country_code":               i.CountryCode,
		"desired_standard_price_yen": i.DesiredStandardPriceYen,
		"desired_premium_price_yen":  i.DesiredPremiumPriceYen,
		// 発行は18歳以上確認（age_18_confirmed）がなければ検証で止まるため、履歴に残る発行は確認済み（本体 #2137）。
		"age_18_confirmed": true,
		"created_at":       i.CreatedAt,
		"expires_at":       i.ExpiresAt,
	}
}

func (s *Server) listCoachInvites(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	invites, err := s.q.ListCoachInvites(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	if invites == nil {
		invites = []db.ListCoachInvitesRow{}
	}
	JSON(w, http.StatusOK, map[string]any{"invites": invites})
}

func (s *Server) deleteCoachInvite(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	code := strings.ToUpper(strings.TrimSpace(chi.URLParam(r, "code")))
	photo, err := s.q.DeleteUnusedCoachInvite(r.Context(), code)
	if errors.Is(err, pgx.ErrNoRows) {
		invite, getErr := s.q.GetCoachInvite(r.Context(), code)
		if errors.Is(getErr, pgx.ErrNoRows) {
			Error(w, http.StatusNotFound, "not_found", "招待コードが見つかりません")
			return
		}
		if getErr != nil {
			MapDBError(w, getErr)
			return
		}
		if invite.UsedAt != nil {
			Error(w, http.StatusConflict, "conflict", "使用済みのコードは削除できません")
			return
		}
		MapDBError(w, err)
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	s.deleteUnusedMedia(r.Context(), postMedia{Images: []string{photo}})
	JSON(w, http.StatusOK, map[string]any{"code": code, "deleted": true})
}

type coachInviteUseReq struct {
	Code string `json:"code"`
	// コーチ向け条件への同意（招待画面のチェック）。海外コーチの招待では
	// Terms of Engagement と Coach Contract Addendum の現行版への同意が必須で、
	// 同意ログ（coach_terms / us_coach_addendum）に版・言語を記録する。
	CoachTermsConsent    bool   `json:"coach_terms_consent"`
	CoachTermsVersion    string `json:"coach_terms_version"`
	CoachAddendumVersion string `json:"coach_addendum_version"`
	CoachTermsLanguage   string `json:"coach_terms_language"`
}

var errCoachTermsConsentRequired = errors.New("coach terms consent required")

func (s *Server) useCoachInvite(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	identity, _ := userIdentity(r.Context())
	var req coachInviteUseReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	// 連続失敗の上限（本体 #1465 実装4）。上限に達したら、コードを確かめる前に断る。
	failKeys := coachInviteFailureKeys(r, p.ID)
	if s.inviteFails.blocked(failKeys, time.Now()) {
		Error(w, http.StatusTooManyRequests, "rate_limited", "招待コードの入力に続けて失敗したため、しばらく時間をおいてからお試しください")
		return
	}
	code := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(req.Code), "-", ""))
	if len(code) != 8 {
		FieldError(w, map[string]string{"code": "招待コードは8文字です"})
		return
	}
	var accepted db.CoachProfile
	var oldPhoto *string
	var usedInvite db.CoachInviteCode
	var inviteBases map[string]baseprice.Price
	used := false
	err := s.tx(r.Context(), func(q *db.Queries) error {
		current, err := q.LockCoachProfile(r.Context(), p.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			current = db.CoachProfile{}
		} else if err != nil {
			return err
		}
		if current.Status == "approved" {
			accepted = current
			return nil
		}
		if current.Status == "suspended" || current.Status == "ended" {
			return errCoachInviteUnavailable
		}
		// コーチ登録は国内外とも18歳以上（本体 #2137）。規約明記と発行時確認に加え、
		// 直接申請画面に来た場合も、未成年（の可能性がある人）はコードを消費せずに止める。
		if possiblyMinor(p, time.Now()) {
			return errCoachAdultRequired
		}
		invite, err := q.UseCoachInvite(r.Context(), db.UseCoachInviteParams{Code: code, UsedBy: &p.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			// 未使用のまま期限が過ぎたコードは、存在しない・使用済みと分けて期限切れと返す（本体 #1465 実装1）。
			// 招待コードは運営が本人に渡すもののため、コードの存在を隠す設計にはしない。
			if stale, getErr := q.GetCoachInvite(r.Context(), code); getErr == nil && stale.UsedAt == nil && !stale.ExpiresAt.After(time.Now()) {
				return errCoachInviteExpired
			}
			return err
		}
		if err != nil {
			return err
		}
		// 宛先メールのあるコードは、ログイン用メールが一致するアカウントだけが使える（穴調査 2-6）。
		// 一致しなければコードを消費せずに取り消す。宛先のない既存コードは従来どおり。
		if !inviteEmailMatches(invite, identity.Email) {
			return errCoachInviteWrongEmail
		}
		// 海外コーチは、コーチ向け条件（Terms of Engagement と、米国居住顧客の
		// 依頼に適用される Coach Contract Addendum）の現行版への同意がなければ
		// 登録を完了させない。同意がなければコードを消費せずに取り消す。
		if invite.CountryCode != "" && invite.CountryCode != "JP" {
			if !req.CoachTermsConsent || req.CoachTermsVersion != coachTermsVersion ||
				req.CoachAddendumVersion != usCoachAddendumVersion ||
				(req.CoachTermsLanguage != "ja" && req.CoachTermsLanguage != "en") {
				return errCoachTermsConsentRequired
			}
		}
		used = true
		usedInvite = invite
		if current.PhotoPublicID != nil && *current.PhotoPublicID != invite.PhotoPublicID {
			oldPhoto = current.PhotoPublicID
		}
		accepted, err = q.AcceptCoachInvite(r.Context(), db.AcceptCoachInviteParams{
			ProfileID: p.ID, Events: invite.Events, BestRecord: invite.BestRecord, BestRecordDisplay: invite.BestRecordDisplay, Achievements: invite.Achievements,
			Years: invite.Years, SnsUrls: invite.SnsUrls, Hitokoto: invite.Hitokoto, Name: invite.Name,
			PhotoPublicID: &invite.PhotoPublicID, CountryCode: invite.CountryCode,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			// 書き直せる状態でない応募が残っていたら、コードを消費せず 409 にする。
			return errCoachInviteUnavailable
		}
		if err != nil {
			return err
		}
		// 招待コードで承認済みになったら特集の末尾に入れる（本体 #1203）。既に特集なら順番はそのまま。
		accepted, err = assignFeaturedOnApproval(r.Context(), q, p.ID)
		if err != nil {
			return err
		}
		// 使用の記録（本体 #1465 実装3）。運営操作の履歴 admin_actions に、作成（coach_invite.create）と同じ形
		// （source=handler、対象は招待コード）で残す。実行者は使ったアカウント。書けなければ使用ごと取り消す。
		if err := recordAdminActionKey(r.Context(), q, r, p.ID, "coach_invite.use", "coach_invite", maskInviteCode(invite.Code), nil, coachInviteUseAuditState(invite)); err != nil {
			return err
		}
		bases, err := q.InviteBasePrices(r.Context(), invite.Code)
		if err != nil {
			return err
		}
		inviteBases = bases
		if err := recordCoachApplicationPrices(r.Context(), q, p.ID, map[string]*int64{
			coachPlanStandard: int32ToInt64(invite.DesiredStandardPriceYen), coachPlanPremium: int32ToInt64(invite.DesiredPremiumPriceYen),
		}, bases); err != nil {
			return err
		}
		if invite.CountryCode != "" && invite.CountryCode != "JP" {
			result := "consented"
			for _, doc := range []struct{ kind, version string }{
				{"coach_terms", coachTermsVersion},
				{"us_coach_addendum", usCoachAddendumVersion},
			} {
				lang := req.CoachTermsLanguage
				if err := q.RecordConsentLog(r.Context(), db.RecordConsentLogParams{
					UserID: p.ID, Kind: doc.kind, Version: doc.version,
					JudgmentResult: &result, Language: &lang,
				}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if errors.Is(err, errCoachAdultRequired) {
		Error(w, http.StatusForbidden, "coach_adult_required", "コーチ登録は18歳以上であることが確認できる方のみです")
		return
	}
	if errors.Is(err, errCoachTermsConsentRequired) {
		Error(w, http.StatusConflict, "consent_version_changed", "コーチ向け条件への同意が必要です。条件を確認して、チェックを入れてからもう一度お試しください")
		return
	}
	if errors.Is(err, errCoachInviteUnavailable) {
		Error(w, http.StatusConflict, "conflict", "このアカウントでは招待コードを使えません")
		return
	}
	if errors.Is(err, errCoachInviteWrongEmail) {
		s.inviteFails.fail(failKeys, time.Now())
		FieldError(w, map[string]string{"code": "この招待コードは、別のメールアドレス宛てに発行されています。招待を受け取ったメールアドレスでログインしてください"})
		return
	}
	if errors.Is(err, errCoachInviteExpired) {
		s.inviteFails.fail(failKeys, time.Now())
		Error(w, http.StatusGone, "invite_expired", "この招待コードは有効期限が切れています。運営に新しいコードを依頼してください")
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		s.inviteFails.fail(failKeys, time.Now())
		FieldError(w, map[string]string{"code": "この招待コードは使えません"})
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	if used {
		s.notifyCoachApproved(r.Context(), p.ID)
		s.generateCoachProfileTranslationFor(r.Context(), p.ID)
		s.notifyCoachApplication(r.Context(), p.ID.String(), accepted.Name, accepted.Tier, accepted.Events,
			desiredPriceLines(map[string]*int64{
				coachPlanStandard: int32ToInt64(usedInvite.DesiredStandardPriceYen),
				coachPlanPremium:  int32ToInt64(usedInvite.DesiredPremiumPriceYen),
			}, inviteBases), accepted.AppliedAt)
		s.notifyAdminsCoachInviteUsed(r.Context(), usedInvite, p.ID)
	}
	if oldPhoto != nil {
		s.deleteUnusedMedia(r.Context(), postMedia{Images: []string{*oldPhoto}})
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(accepted)})
}

var errCoachInviteUnavailable = errors.New("coach invite unavailable")

var errCoachAdultRequired = errors.New("coach registration requires confirmed adult")

var errCoachInviteExpired = errors.New("coach invite expired")

var errCoachInviteWrongEmail = errors.New("coach invite issued to another email")

// validInviteEmail は、招待の宛先メールとして受け付ける形か（正規化済みの値を渡す）。
func validInviteEmail(email string) bool {
	if len(email) < 3 || utf8.RuneCountInString(email) > 254 || strings.ContainsAny(email, " \t\r\n,;<>") {
		return false
	}
	local, domain, ok := strings.Cut(email, "@")
	return ok && local != "" && strings.Contains(domain, ".") && !strings.Contains(domain, "@") &&
		!strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".")
}

// inviteEmailMatches は、招待コードを使うアカウントのログイン用メールが宛先と一致するか。
// 宛先のない既存コード（穴調査 2-6 以前の発行）は一致扱いにする。
func inviteEmailMatches(invite db.CoachInviteCode, loginEmail string) bool {
	if invite.IntendedEmail == nil || *invite.IntendedEmail == "" {
		return true
	}
	login := auth.NormalizeSignupEmail(loginEmail)
	return login != "" && login == *invite.IntendedEmail
}

// maskInviteCode は、履歴に残す招待コードを先頭2文字と末尾2文字だけにする（穴調査 2-6）。
func maskInviteCode(code string) string {
	if len(code) <= 4 {
		return strings.Repeat("*", len(code))
	}
	return code[:2] + strings.Repeat("*", len(code)-4) + code[len(code)-2:]
}

func int32ToInt64(v *int32) *int64 {
	if v == nil {
		return nil
	}
	n := int64(*v)
	return &n
}

func int64ToInt32(v *int64) *int32 {
	if v == nil {
		return nil
	}
	n := int32(*v)
	return &n
}
