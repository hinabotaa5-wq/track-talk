package httpx

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// 翻訳失敗の自動復旧・競合対策（本体 #1567）。
// 生成の順序は「生成権の確保（項目行の条件付き更新）→ 予算の予約 → 外部API呼び出し →
// 条件付き保存（source_hash・生成権トークン・版数の条件つき）」。
// 同一項目への並行生成は生成権を取れた側だけが予算を消費し、取れなかった側は pending として扱う。
// 原文が変わった場合は古い生成権を無効化して取り直せる（遅れた旧生成の保存はトークン不一致で捨てられる）。

// translationWork は生成対象の1項目。
type translationWork struct {
	refType     string
	refID       uuid.UUID
	unit        translationUnit
	pairKey     string
	purpose     translationPurpose
	bypassRetry bool // 管理者backfill: 次回再試行時刻を迂回する（最大試行回数はリセットしない）
	// consented は、この項目の申込みの範囲に選手本人の翻訳同意の記録があるか（本体 #2023）。
	// 呼び出し側が申込単位で1回だけ解決して渡す。偽なら外部呼び出しを一切行わない（fail closed）。
	consented bool
}

type workResult struct {
	outcome translateOutcome
	kind    failureKind
}

// purposeForUnit は項目の予算用途。添削回答・相談文は優先（予約枠）、追加質問・やりとり欄は上限つき。
func purposeForUnit(refType, key string) translationPurpose {
	switch refType {
	case refTypeConsultation:
		return purposeConsultation
	case refTypeMessage:
		return purposeChat
	default: // review
		// 保存キーの方向サフィックス（@en／@ja）を外して判定する（用途は向きで変えない）。
		if base, _, _ := strings.Cut(key, "@"); base == "clarify_body" {
			return purposeConsultation
		}
		return purposePriority
	}
}

// pairKeyFor はペア（選手側×コーチ）の識別子。やりとり欄のペア単位上限にだけ使う。
func pairKeyFor(requesterID, coachID *uuid.UUID) string {
	if requesterID == nil || coachID == nil {
		return ""
	}
	return requesterID.String() + ":" + coachID.String()
}

func workForUnits(refType string, refID uuid.UUID, units []translationUnit, pairKey string, consented bool) []translationWork {
	work := make([]translationWork, 0, len(units))
	for _, u := range units {
		work = append(work, translationWork{
			refType: refType, refID: refID, unit: u, pairKey: pairKey,
			purpose: purposeForUnit(refType, u.key), consented: consented,
		})
	}
	return work
}

// workRank は処理優先順位。失敗項目を版数古い項目より先にする（backfill・遅延再生成の共通順序）。
func workRank(w translationWork, existing map[uuid.UUID]map[string]db.CoachingTranslationItem) int {
	ex, ok := existing[w.refID][w.unit.key]
	if !ok {
		return 1 // 未生成
	}
	if ex.SourceHash != itemSourceHash(w.unit.source) {
		return 1 // 原文が変わった
	}
	switch {
	case ex.State == itemStateFailed:
		return 0
	case ex.State == itemStateDone && !storedTranslationUsable(w.unit, ex):
		return 0 // 原文返し等の不良訳は失敗項目と同じ優先度で再生成する
	case ex.State == itemStateDone && ex.TranslationVersion < translationVersion:
		return 2 // 版数だけ古い（旧訳を表示中）
	case ex.State == itemStateGenerating:
		return 3
	default:
		return 4
	}
}

func sortWorkByPriority(work []translationWork, existing map[uuid.UUID]map[string]db.CoachingTranslationItem) {
	sort.SliceStable(work, func(i, j int) bool {
		return workRank(work[i], existing) < workRank(work[j], existing)
	})
}

// generationEligible は、保存済みの状態から見て今すぐ生成を起動してよいか（遅延再生成の判定）。
// 最終判定は生成権確保の条件付き更新が行うので、ここは起動の要否と表示状態の材料。
func generationEligible(u translationUnit, ex db.CoachingTranslationItem, ok bool, now time.Time, bypassRetry bool) bool {
	if !ok {
		return true
	}
	if ex.TranslationVersion > translationVersion {
		return false
	}
	if ex.SourceHash != itemSourceHash(u.source) {
		return true
	}
	switch ex.State {
	case itemStateDone:
		return ex.TranslationVersion < translationVersion || !storedTranslationUsable(u, ex)
	case itemStateFailed:
		if ex.AttemptCount >= translationMaxAttempts {
			return false
		}
		return bypassRetry || ex.NextRetryAt == nil || !ex.NextRetryAt.After(now)
	case itemStateGenerating:
		return ex.ClaimExpiresAt == nil || !ex.ClaimExpiresAt.After(now)
	default:
		return true
	}
}

// claimTranslationItem は生成権を原子的に確保する。確保できたら試行回数（失敗時の記録用）を返す。
// allowDoneRegen は、保存済みdone行の訳が不良（原文返し等）で再生成を許す場合に真。
// 原文は行に保存されていないため、不良判定は呼び出し側の storedTranslationUsable が行う。
func (s *Server) claimTranslationItem(ctx context.Context, w translationWork, hash string, token uuid.UUID, allowDoneRegen bool) (int32, bool, error) {
	var attempt int32
	err := s.pool.QueryRow(ctx, `
		INSERT INTO coaching_translation_items
			(ref_type, ref_id, item_key, source_hash, state, translation_version, claim_token, claim_expires_at)
		SELECT $1, $2, $3, $4, 'generating', $5, $6, $7
		WHERE $1::text <> 'review' OR EXISTS (
			SELECT 1 FROM review_requests WHERE id=$2::uuid AND health_hold_at IS NULL
			  AND health_masked_at IS NOT DISTINCT FROM $11::timestamptz FOR SHARE
		)
		-- 表示停止中の依頼の追加質問も訳さない（本体 A-2/H-1）。契約の追加相談は対象外。
		AND ($1::text <> 'consultation' OR NOT EXISTS (
			SELECT 1 FROM coaching_consultations cc JOIN review_requests rq ON rq.id = cc.review_request_id
			WHERE cc.id=$2::uuid AND rq.health_hold_at IS NOT NULL
		))
		ON CONFLICT (ref_type, ref_id, item_key) DO UPDATE SET
			state = 'generating',
			translation = CASE WHEN coaching_translation_items.source_hash = EXCLUDED.source_hash
				THEN coaching_translation_items.translation ELSE NULL END,
			attempt_count = CASE WHEN coaching_translation_items.source_hash <> EXCLUDED.source_hash
				THEN 0 ELSE coaching_translation_items.attempt_count END,
			failed_at = CASE WHEN coaching_translation_items.source_hash <> EXCLUDED.source_hash
				THEN NULL ELSE coaching_translation_items.failed_at END,
			next_retry_at = CASE WHEN coaching_translation_items.source_hash <> EXCLUDED.source_hash
				THEN NULL ELSE coaching_translation_items.next_retry_at END,
			failure_kind = CASE WHEN coaching_translation_items.source_hash <> EXCLUDED.source_hash
				THEN NULL ELSE coaching_translation_items.failure_kind END,
			source_hash = EXCLUDED.source_hash,
			claim_token = EXCLUDED.claim_token,
			claim_expires_at = EXCLUDED.claim_expires_at,
			updated_at = now()
		WHERE coaching_translation_items.translation_version <= $5 AND (
			coaching_translation_items.source_hash <> EXCLUDED.source_hash
			OR (coaching_translation_items.state = 'failed'
				AND coaching_translation_items.attempt_count < $8
				AND ($9 OR coaching_translation_items.next_retry_at IS NULL
					OR coaching_translation_items.next_retry_at <= now()))
			OR (coaching_translation_items.state = 'done'
				AND (coaching_translation_items.translation_version < $5
					OR btrim(coalesce(coaching_translation_items.translation, '')) = ''
					OR $10))
			OR (coaching_translation_items.state = 'generating'
				AND (coaching_translation_items.claim_expires_at IS NULL
					OR coaching_translation_items.claim_expires_at <= now())
				AND coaching_translation_items.attempt_count < $8)
		)
		RETURNING attempt_count`,
		w.refType, w.refID, w.unit.key, hash, translationVersion, token,
		time.Now().Add(translationClaimTTL), translationMaxAttempts, w.bypassRetry, allowDoneRegen, w.unit.reviewMaskedAt).Scan(&attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return attempt, true, nil
}

// releaseTranslationClaim は、予算が取れなかったときに生成権を解放し、次回再試行時刻を設定する。
// 旧訳がある項目は done に戻して表示を続け、無い項目は failed（種類 budget。表示は pending 扱い）にする。
// 試行回数は増やさない（外部APIを呼んでいないため）。
func (s *Server) releaseTranslationClaim(ctx context.Context, w translationWork, hash string, token uuid.UUID, kind failureKind) {
	_, err := s.pool.Exec(ctx, `
		UPDATE coaching_translation_items SET
			state = CASE WHEN btrim(coalesce(translation, '')) <> '' THEN 'done' ELSE 'failed' END,
			failure_kind = CASE WHEN btrim(coalesce(translation, '')) <> '' THEN failure_kind ELSE $5 END,
			next_retry_at = $6,
			claim_token = NULL, claim_expires_at = NULL, updated_at = now()
		WHERE ref_type = $1 AND ref_id = $2 AND item_key = $3 AND source_hash = $4 AND claim_token = $7`,
		w.refType, w.refID, w.unit.key, hash, string(kind),
		time.Now().Add(translationBudgetRetryDelay), token)
	if err != nil {
		slog.Error("coaching translation: release claim", "err", err, "ref_type", w.refType, "ref_id", w.refID, "item", w.unit.key)
	}
}

// saveTranslationSuccess は条件付きで訳を保存する。保存済み版数が新しい行は上書きしない。
func (s *Server) saveTranslationSuccess(ctx context.Context, w translationWork, hash string, token uuid.UUID, text string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE coaching_translation_items SET
			translation = $5, state = 'done', translation_version = $6,
			attempt_count = 0, failed_at = NULL, next_retry_at = NULL, failure_kind = NULL,
			claim_token = NULL, claim_expires_at = NULL, updated_at = now()
		WHERE ref_type = $1 AND ref_id = $2 AND item_key = $3 AND source_hash = $4
			AND claim_token = $7 AND translation_version <= $6`,
		w.refType, w.refID, w.unit.key, hash, text, translationVersion, token)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// saveTranslationFailure は条件付きで失敗を記録する。旧訳・旧版数は残す（版数古い項目は旧訳表示を続ける）。
func (s *Server) saveTranslationFailure(ctx context.Context, w translationWork, hash string, token uuid.UUID, attempt int32, kind failureKind) (bool, error) {
	nextAttempt := attempt + 1
	var nextRetry *time.Time
	if nextAttempt < translationMaxAttempts {
		t := time.Now().Add(translationRetryDelay(int(nextAttempt)))
		nextRetry = &t
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE coaching_translation_items SET
			state = 'failed', attempt_count = $5, failed_at = now(), next_retry_at = $6,
			failure_kind = $7, claim_token = NULL, claim_expires_at = NULL, updated_at = now()
		WHERE ref_type = $1 AND ref_id = $2 AND item_key = $3 AND source_hash = $4
			AND claim_token = $8 AND translation_version <= $9`,
		w.refType, w.refID, w.unit.key, hash, nextAttempt, nextRetry, string(kind), token, translationVersion)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// logTranslationFailure は失敗を種類別に集計できる形で記録する。原文・訳文・エラー文面は出さない。
func logTranslationFailure(w translationWork, kind failureKind, attempt int32) {
	slog.Warn("coaching translation failed",
		"kind", string(kind), "purpose", string(w.purpose),
		"ref_type", w.refType, "ref_id", w.refID, "item", w.unit.key, "attempt", attempt+1)
}

// ensureTranslationWork は対象項目を順に生成する。existing は現行判定と数え方の材料（無くてもよい）。
func (s *Server) ensureTranslationWork(ctx context.Context, work []translationWork, existing map[uuid.UUID]map[string]db.CoachingTranslationItem) []workResult {
	results := make([]workResult, 0, len(work))
	for _, w := range work {
		results = append(results, s.ensureOneTranslation(ctx, w, existing))
	}
	return results
}

func (s *Server) ensureOneTranslation(ctx context.Context, w translationWork, existing map[uuid.UUID]map[string]db.CoachingTranslationItem) workResult {
	// 翻訳同意（本体 #2023）: その申込みの範囲に同意の記録が無ければ外部呼び出しを一切行わない。
	if !w.consented {
		return workResult{outcome: translateDeferred}
	}
	hash := itemSourceHash(w.unit.source)
	ex, exOK := existing[w.refID][w.unit.key]
	if exOK && ex.State == itemStateDone && ex.SourceHash == hash &&
		ex.TranslationVersion == translationVersion && storedTranslationUsable(w.unit, ex) {
		return workResult{outcome: translateCurrent}
	}
	allowDoneRegen := exOK && ex.State == itemStateDone && ex.SourceHash == hash &&
		!storedTranslationUsable(w.unit, ex)
	token := uuid.New()
	attempt, claimed, err := s.claimTranslationItem(ctx, w, hash, token, allowDoneRegen)
	if err != nil {
		slog.Error("coaching translation: claim", "err", err, "ref_type", w.refType, "ref_id", w.refID, "item", w.unit.key)
		return workResult{outcome: translateDeferred, kind: failureOther}
	}
	if !claimed {
		// 生成中・再試行時刻前・最大試行回数到達・現行のいずれか。表示は pending／failed の判定に任せる。
		return workResult{outcome: translateDeferred}
	}
	allowed, err := s.reserveCoachingTranslationAttempt(ctx, w.purpose, w.pairKey)
	if err != nil {
		s.releaseTranslationClaim(ctx, w, hash, token, failureOther)
		return workResult{outcome: translateDeferred, kind: failureOther}
	}
	if !allowed {
		s.releaseTranslationClaim(ctx, w, hash, token, failureBudget)
		logTranslationFailure(w, failureBudget, attempt)
		return workResult{outcome: translateDeferred, kind: failureBudget}
	}
	text, err := s.translateOne(ctx, w)
	if errors.Is(err, errReviewTranslationStopped) {
		s.releaseTranslationClaim(ctx, w, hash, token, failureOther)
		return workResult{outcome: translateDeferred}
	}
	if err != nil {
		kind := classifyTranslationFailure(err)
		logTranslationFailure(w, kind, attempt)
		saved, saveErr := s.saveTranslationFailure(ctx, w, hash, token, attempt, kind)
		if saveErr != nil || !saved {
			return workResult{outcome: translateDeferred, kind: kind}
		}
		return workResult{outcome: translateFailed, kind: kind}
	}
	saved, err := s.saveTranslationSuccess(ctx, w, hash, token, text)
	if err != nil {
		slog.Error("coaching translation: save", "err", err, "ref_type", w.refType, "ref_id", w.refID, "item", w.unit.key)
		return workResult{outcome: translateDeferred, kind: failureOther}
	}
	if !saved {
		// 原文変更などで生成権を失った。古い訳で新しい訳を上書きしない。
		return workResult{outcome: translateDeferred}
	}
	return workResult{outcome: translateDone}
}

// launchTranslationWork は生成を非同期に起動する。書き込み応答・表示取得は生成を待たない。
// 実行環境で最後まで走らなくても、表示取得時の遅延再生成が最終的に補完する。
func (s *Server) launchTranslationWork(work []translationWork) {
	if len(work) == 0 {
		return
	}
	s.translationWG.Add(1)
	go func() {
		defer s.translationWG.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		s.ensureTranslationWork(ctx, work, nil)
	}()
}

// ---- 表示状態 ----

// translationViewer は表示判定の材料。flagOn が false のときは既存訳も表示しない（キルスイッチ）。
// pair が同言語ペア（ja/ja・en/en）のときは生成も表示もしない（本体 #1897・#1912）。
type translationViewer struct {
	id     *uuid.UUID
	locale string
	flagOn bool
	pair   translationPair
	// consent はこの申込みの範囲の翻訳同意の記録（本体 #2023）。無ければ生成も表示もしない（旧形式訳も含む）。
	consent bool
}

// translationViewerFor は表示判定の材料を作る。refs はその申込みの同意の範囲（reviewConsentRefs 等）。
// 閲覧者が担当コーチ本人のときは、表示判定の言語も登録国判定に合わせる（本体 #2097）。
// 日本語ブラウザの海外コーチに英訳が出ない、英語ブラウザの国内コーチに和訳が出ない、を防ぐ。
// 選手側・第三者（運営）の閲覧はブラウザ言語のまま。
func (s *Server) translationViewerFor(ctx context.Context, coachID, requesterID *uuid.UUID, refs []translationConsentRef) translationViewer {
	v := translationViewer{locale: "ja", flagOn: s.cfg.CoachingTranslationEnabled}
	v.pair = s.translationPairFor(ctx, coachID, requesterID)
	if uid, ok := UserID(ctx); ok {
		v.id = &uid
		if coachID != nil && uid == *coachID && v.pair.coachLocale != "" {
			v.locale = v.pair.coachLocale
		} else {
			v.locale = s.recipientLocale(ctx, uid)
		}
	}
	v.consent = hasTranslationConsent(ctx, s.q, requesterID, refs)
	return v
}

func (v translationViewer) generationOn(s *Server) bool {
	return v.flagOn && v.consent && v.pair.target() && s.cfg.AnthropicAPIKey != ""
}

// displayStateFor は1項目の表示状態と、訳を表示してよいかを返す。
// 対象外・自分の文・表示言語と訳の言語が合わない・フラグOFF・同言語ペアは not_applicable で訳も出さない。
// 版数だけ古い項目は旧訳を表示し ready。生成中・未生成は pending、直近の失敗は failed。
func (v translationViewer) displayStateFor(u translationUnit, own bool, ex db.CoachingTranslationItem, ok bool, legacyReady bool, now time.Time) (string, bool) {
	if !v.flagOn || !v.consent || !v.pair.target() || own || v.locale != targetLang(u.dir) {
		return displayNotApplicable, false
	}
	if legacyReady {
		return displayReady, true
	}
	if ok && ex.SourceHash == itemSourceHash(u.source) && ex.TranslationVersion <= translationVersion &&
		storedTranslationUsable(u, ex) {
		return displayReady, true
	}
	if ok && ex.SourceHash == itemSourceHash(u.source) && ex.State == itemStateFailed &&
		derefString(ex.FailureKind) != string(failureBudget) &&
		(ex.AttemptCount >= translationMaxAttempts ||
			(ex.NextRetryAt != nil && ex.NextRetryAt.After(now))) {
		return displayFailed, false
	}
	return displayPending, false
}

// aggregateDisplayState は複数項目（改善点・メニュー等）の表示状態をまとめる。
func aggregateDisplayState(states []string) string {
	ready, pending, failed := false, false, false
	for _, st := range states {
		switch st {
		case displayReady:
			ready = true
		case displayPending:
			pending = true
		case displayFailed:
			failed = true
		}
	}
	switch {
	case pending:
		return displayPending
	case failed:
		return displayFailed
	case ready:
		return displayReady
	default:
		return displayNotApplicable
	}
}

// lazyLaunch は表示取得をきっかけに、未生成・失敗の項目の生成を非同期に起動する。
// 呼び出し側で閲覧権限を確認済みの取得でのみ使う。起動数はペア単位の上限で区切り、
// 失敗項目を版数古い項目より先に処理する。多重起動は生成権確保で防ぐ。
func (s *Server) lazyLaunch(v translationViewer, work []translationWork, existing map[uuid.UUID]map[string]db.CoachingTranslationItem) {
	if !v.generationOn(s) || len(work) == 0 {
		return
	}
	now := time.Now()
	var eligible []translationWork
	for _, w := range work {
		// 同意のある申込みの閲覧をきっかけに、同意の無い申込みの生成を起動しない。
		if !w.consented {
			continue
		}
		ex, ok := existing[w.refID][w.unit.key]
		if generationEligible(w.unit, ex, ok, now, false) {
			eligible = append(eligible, w)
		}
	}
	sortWorkByPriority(eligible, existing)
	if len(eligible) > translationLazyLaunchLimit {
		eligible = eligible[:translationLazyLaunchLimit]
	}
	s.launchTranslationWork(eligible)
}

// isOwn は閲覧者がその文の書き手側か。方向ではなく書き手の役割で判定する（本体 #1912）。
func (v translationViewer) isOwn(u translationUnit, requesterID, coachID *uuid.UUID) bool {
	if v.id == nil {
		return false
	}
	if u.writer == writerAthlete {
		return requesterID != nil && *v.id == *requesterID
	}
	return coachID != nil && *v.id == *coachID
}
