package httpx

import (
	"context"
	"crypto/subtle"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
	"github.com/hinata/track-talk/apps/api/internal/competitions"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/jst"
	"github.com/jackc/pgx/v5"
)

type storageCleanupResult struct {
	PrivacyAnonymized      int64 `json:"privacy_requests_anonymized"`
	USCheckoutApplications int64 `json:"us_checkout_applications"`
	TranslationItems       int64 `json:"translation_items_deleted"`
	DocumentConsents       int64 `json:"document_consents_deleted"`
	// 同意ログ・年齢判定の記録のうち、退会済みで文書同意の記録も消えた人の分の5年超（穴調査 6-3）。
	ConsentLogs    int64 `json:"consent_logs_deleted"`
	AgeAssessments int64 `json:"age_assessments_deleted"`
	Notifications  int64 `json:"notifications_deleted"`
	// メールの送信記録（冪等キー）のうち7日を過ぎたもの（本体 #1998）。
	MailSends int64 `json:"mail_sends_deleted"`
	// コーチのログイン確認コードのうち役目を終えたもの（未確認は有効期限から7日、確認済みは確認から37日）（実行プロンプト E）。
	CoachEmailCodes int64 `json:"coach_email_login_codes_deleted"`
	// 動画の実体が消えてから7日を過ぎた検査状態（実行プロンプト E）。動画が残っている間の行は消さない。
	VideoScanStates int64 `json:"video_scan_states_deleted"`
	Competitions    int64 `json:"competitions_deleted"`
	DomesticMajors  int64 `json:"domestic_majors_deleted"`
	MajorHosts      int64 `json:"major_hosts_deleted"`
	GuardianRecord  int64 `json:"guardian_records_deleted"`
	// 退会した未成年の、購入のたびの宣言の記録（保護者同意の記録と同じく、本人が23歳になる月の終わりまで）。
	GuardianEmails   int64 `json:"guardian_emails_cleared"`
	MinorDeclaration int64 `json:"minor_purchase_declarations_deleted"`
	// 海外コーチへの提供記録のうち、最後の提供（未提供は同意）から3年を過ぎたもの（本体 #1557）。
	ForeignProvision int64 `json:"foreign_provision_records_deleted"`
	// 契約が消えたあとの取引条件の明示と精算記録（仮払い・確定・帰責判定）のうち、保存期限を過ぎたもの（本体 #981）。
	SupportContractStatements  int64 `json:"support_contract_statements_deleted"`
	SupportCoachSettlements    int64 `json:"support_coach_settlements_deleted"`
	SupportCoachAdvances       int64 `json:"support_coach_advances_deleted"`
	SupportFaultDeterminations int64 `json:"support_fault_determinations_deleted"`
	// 退会したコーチの名前・登録国のスナップショット（報酬・送金の行、#2406）のうち、保存期限を過ぎて消したもの（差分監査 D-1）。
	WithdrawnCoachEarningSnapshots int64 `json:"withdrawn_coach_earning_snapshots_cleared"`
	WithdrawnCoachPayoutSnapshots  int64 `json:"withdrawn_coach_payout_snapshots_cleared"`
	Consultations                  int   `json:"consultations_purged"`
	Messages                       int   `json:"message_rooms_purged"`
	Assets                         int   `json:"unused_assets_deleted"`
	// 退会のときに回収テーブルへ積んだ削除待ちのうち、Cloudinary から消せた数（本体 #1422）。
	QueuedMedia int `json:"queued_media_deleted"`
	// 回答に添付されないまま48時間たった注釈写真（本体 #2052）。行を消して実体を削除待ちに積んだ数。
	AnnotationPhotos int64 `json:"annotation_photos_unattached"`
	// 縮めずに保存していた動画のうち、縮めた版へ置き換えた数（本体 #497）。
	Originals int `json:"original_videos_replaced"`
	// 保持期限を過ぎたか、削除要求を受けた動画ファイル（本体 #1763）。
	Videos videoRetentionResult `json:"videos"`
	// 失敗した段と、実行しなかった段の名前（本体 #1979）。どちらも常に配列。エラー本文はログにだけ残す。
	FailedStages  []string `json:"failed_stages"`
	SkippedStages []string `json:"skipped_stages"`
}

// 日次の専用処理。コーチングの新規受付が閉じていても保存期限の処理は続ける。
func (s *Server) storageJobAuthorized(r *http.Request) bool {
	secret := s.cfg.StorageCleanupSecret
	return secret != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Storage-Cleanup-Secret")), []byte(secret)) == 1
}

func (s *Server) storageCleanup(w http.ResponseWriter, r *http.Request) {
	if !s.storageJobAuthorized(r) {
		Error(w, http.StatusNotFound, "not_found", "見つかりませんでした")
		return
	}
	s.startJobHeartbeat(r.Context(), jobStorageCleanup)
	out := s.runStorageCleanup(r.Context())
	s.finishJobHeartbeat(r.Context(), jobStorageCleanup, out.FailedStages)
	if len(out.FailedStages) > 0 {
		// Scheduler に失敗として記録させる。応答には件数と段名だけを入れ、エラー本文は段ごとのログに残す。
		slog.Error("storage cleanup failed", "result", out)
		JSON(w, http.StatusInternalServerError, out)
		return
	}
	slog.Info("storage cleanup completed", "result", out)
	JSON(w, http.StatusOK, out)
}

// storageCleanupUnusedLimit は、未使用資産の掃除に使える時間。Scheduler の180秒に対し、後続処理と応答の余裕を残す。
const storageCleanupUnusedLimit = 140 * time.Second

// runStorageCleanup は、保存期限を過ぎたデータを段ごとに消す。各段は独立に実行し、
// 1段の失敗で後続段を止めない（本体 #1979）。失敗段は FailedStages、実行しなかった段は SkippedStages に入る。
func (s *Server) runStorageCleanup(ctx context.Context) storageCleanupResult {
	unusedDeadline := time.Now().Add(storageCleanupUnusedLimit)
	out := storageCleanupResult{FailedStages: []string{}, SkippedStages: []string{}}
	now := time.Now()
	if s.cfg.Clock != nil {
		now = s.cfg.Clock()
	}
	season := competitions.SeasonYear(now)
	start := time.Date(season, time.April, 1, 0, 0, 0, 0, time.UTC)
	count := func(dst *int64, run func(context.Context) (int64, error)) func(context.Context) error {
		return func(ctx context.Context) (err error) {
			*dst, err = run(ctx)
			return err
		}
	}
	deleteEnded := func(dst *int64, table string) func(context.Context) error {
		return func(ctx context.Context) error {
			query := "DELETE FROM " + table + " WHERE ends_on < $1"
			args := []any{start}
			if table == "domestic_majors" {
				// 米国の室内大会は4月以降も同じ暦年の一覧に残す。
				query += " AND (country='jp' OR ends_on < $2)"
				args = append(args, time.Date(now.In(jst.Zone).Year(), 1, 1, 0, 0, 0, 0, time.UTC))
			}
			tag, err := s.pool.Exec(ctx, query, args...)
			if err != nil {
				return err
			}
			*dst = tag.RowsAffected()
			return nil
		}
	}
	execAt := func(query string) func(context.Context) error {
		return func(ctx context.Context) error {
			_, err := s.pool.Exec(ctx, query, now)
			return err
		}
	}
	// 退会した未成年の保護者同意の証跡と購入の記録、購入のたびの宣言は、本人が23歳になる月の終わりまで残してから消す
	// （生まれた年だけの人は12月末日まで）。生年月・生まれた年を確認できない退会済みの旧記録だけ、最後の取引から5年で消す。
	legacyCutoff := now.AddDate(-guardianRecordRetentionYears, 0, 0)
	dbStages := []jobStage{
		{"privacy_requests", count(&out.PrivacyAnonymized, func(ctx context.Context) (int64, error) {
			return s.q.AnonymizePrivacyRequests(ctx, now)
		})},
		{"us_checkout_applications", count(&out.USCheckoutApplications, func(ctx context.Context) (int64, error) { return s.q.ClearExpiredUSCheckoutApplications(ctx, now) })},
		{"translation_items", count(&out.TranslationItems, s.cleanupTranslationItems)},
		{"notifications", count(&out.Notifications, s.q.DeleteOldNotifications)},
		{"mail_sends", count(&out.MailSends, s.q.DeleteOldMailSends)},
		{"coach_email_login_codes", count(&out.CoachEmailCodes, s.q.DeleteStaleCoachEmailCodes)},
		{"video_scan_states", count(&out.VideoScanStates, s.q.DeleteStaleVideoScanStates)},
		{"competitions", count(&out.Competitions, func(ctx context.Context) (int64, error) {
			return s.q.DeletePastCompetitionSeasons(ctx, int32(season))
		})},
		{"domestic_majors", deleteEnded(&out.DomesticMajors, "domestic_majors")},
		{"major_hosts", deleteEnded(&out.MajorHosts, "major_hosts")},
		{"guardian_records", count(&out.GuardianRecord, func(ctx context.Context) (int64, error) {
			return s.q.DeleteExpiredGuardianRecords(ctx, db.DeleteExpiredGuardianRecordsParams{
				KeepUntilAge: minorRecordRetentionAge, Now: now, Cutoff: legacyCutoff,
			})
		})},
		{"guardian_emails", count(&out.GuardianEmails, func(ctx context.Context) (int64, error) { return s.q.ClearExpiredGuardianEmails(ctx, now) })},
		{"minor_declarations", count(&out.MinorDeclaration, func(ctx context.Context) (int64, error) {
			return s.q.DeleteExpiredMinorPurchaseDeclarations(ctx, db.DeleteExpiredMinorPurchaseDeclarationsParams{
				KeepUntilAge: minorRecordRetentionAge, Now: now, Cutoff: legacyCutoff,
			})
		})},
		{"document_consents", count(&out.DocumentConsents, func(ctx context.Context) (int64, error) {
			return s.q.DeleteExpiredDocumentConsents(ctx, now.AddDate(-documentConsentRetentionYears, 0, 0))
		})},
		// 同意ログと年齢判定の記録は、文書同意の記録（上の段）が消えた退会者の分だけ、5年を過ぎたら消す（穴調査 6-3）。
		{"consent_logs", count(&out.ConsentLogs, func(ctx context.Context) (int64, error) {
			return s.q.DeleteExpiredConsentLogs(ctx, now.AddDate(-documentConsentRetentionYears, 0, 0))
		})},
		{"age_assessments", count(&out.AgeAssessments, func(ctx context.Context) (int64, error) {
			return s.q.DeleteExpiredAgeAssessments(ctx, now.AddDate(-documentConsentRetentionYears, 0, 0))
		})},
		// 提供記録は最後の提供から3年（未提供の同意行は同意から3年）を過ぎたら消す。ちょうど3年は残す。
		{"foreign_provision", count(&out.ForeignProvision, func(ctx context.Context) (int64, error) {
			return s.q.DeleteExpiredForeignProvisionRecords(ctx, now.AddDate(-3, 0, 0))
		})},
	}
	// 取引条件の明示と精算記録は、契約が消えたものだけを、作成年の税務期限と契約終了＋7年の遅い方を過ぎてから消す。
	// 外部ストレージに依存しないので、Cloudinary の設定に関係なく動かす。
	for _, target := range []struct {
		name  string
		count *int64
		run   func(context.Context, time.Time) (int64, error)
	}{
		{"support_contract_statements", &out.SupportContractStatements, s.q.DeleteExpiredSupportContractStatements},
		{"support_coach_settlements", &out.SupportCoachSettlements, s.q.DeleteExpiredSupportCoachSettlements},
		{"support_coach_advances", &out.SupportCoachAdvances, s.q.DeleteExpiredSupportCoachAdvances},
		{"support_fault_determinations", &out.SupportFaultDeterminations, s.q.DeleteExpiredSupportFaultDeterminations},
		// 退会したコーチの名前・登録国は、精算記録と同じ税務期限を過ぎたら消す（金額と元のコーチの ID は残す。差分監査 D-1）。
		{"withdrawn_coach_earning_snapshots", &out.WithdrawnCoachEarningSnapshots, s.q.ClearExpiredWithdrawnCoachEarningSnapshots},
		{"withdrawn_coach_payout_snapshots", &out.WithdrawnCoachPayoutSnapshots, s.q.ClearExpiredWithdrawnCoachPayoutSnapshots},
	} {
		dbStages = append(dbStages, jobStage{target.name, count(target.count, func(ctx context.Context) (int64, error) {
			return target.run(ctx, now)
		})})
	}
	unusedTimedOut := false
	cloudStages := []jobStage{
		{"videos", func(ctx context.Context) (err error) {
			out.Videos, err = s.purgeExpiredVideos(ctx)
			return err
		}},
		{"consultations", func(ctx context.Context) (err error) {
			out.Consultations, err = s.purgeConsultations(ctx)
			return err
		}},
		{"messages", func(ctx context.Context) (err error) {
			out.Messages, err = s.purgeCoachingMessages(ctx)
			return err
		}},
	}
	auditStages := []jobStage{
		{"video_retention_consents", execAt(`DELETE FROM video_retention_consents WHERE consented_at < $1::timestamptz - interval '7 years'`)},
		{"video_deletion_evidence", execAt(`DELETE FROM video_deletion_evidence WHERE created_at < $1::timestamptz - interval '7 years'`)},
		{"video_download_audit", execAt(`DELETE FROM video_download_audit WHERE started_at < $1::timestamptz - interval '1 year'`)},
	}
	lateCloudStages := []jobStage{
		// 回答に添付されなかった注釈写真（本体 #2052）を削除待ちに積む。実体は次の段（queued_media）で消す。
		{"annotation_photos", count(&out.AnnotationPhotos, func(ctx context.Context) (int64, error) {
			return s.purgeUnattachedAnnotationPhotos(ctx, now)
		})},
		// 退会で積んだ削除待ちを先に消す。応答後の削除が失敗・打ち切りになった分はここで回収する。
		{"queued_media", func(ctx context.Context) (err error) {
			out.QueuedMedia, err = s.drainMediaPurgeQueue(ctx, nil, queuedMediaPurgeLimit)
			return err
		}},
		{"unused_assets", func(ctx context.Context) (err error) {
			unusedCtx, cancel := context.WithDeadline(ctx, unusedDeadline)
			defer cancel()
			out.Assets, err = s.purgeUnusedStoredAssets(unusedCtx, now.Add(-48*time.Hour))
			if err != nil && unusedCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
				// 時間上限は失敗にしない。残りは翌日に回し、180秒の枠を超えないよう後続の縮小もしない。
				slog.Warn("unused asset cleanup time limit reached; remaining assets deferred", "deleted", out.Assets)
				unusedTimedOut = true
				return nil
			}
			return err
		}},
	}
	stages := dbStages
	skip := func(list []jobStage) {
		for _, st := range list {
			out.SkippedStages = append(out.SkippedStages, st.name)
		}
	}
	// 外部ストレージを消せない設定では文章も消さない。DB だけの段（保持監査を含む）は実行する。
	configured := s.cloud.Configured()
	if configured {
		stages = append(stages, cloudStages...)
	} else {
		skip(cloudStages)
	}
	stages = append(stages, auditStages...)
	if configured {
		stages = append(stages, lateCloudStages...)
	} else {
		skip(lateCloudStages)
	}
	out.FailedStages = runJobStages(ctx, "storage cleanup stage failed", stages)
	if !configured {
		slog.Error("storage cleanup stage failed", "stage", "cloudinary_configured", "err", cloudinary.ErrNotConfigured)
		out.FailedStages = append(out.FailedStages, "cloudinary_configured")
		out.SkippedStages = append(out.SkippedStages, "originals")
		return out
	}
	if unusedTimedOut {
		out.SkippedStages = append(out.SkippedStages, "originals")
		return out
	}
	out.Originals = s.shrinkPendingOriginals(ctx)
	return out
}

// 生きている投稿は非表示・保存年数にかかわらず保護する。ケガ・レビュー・指導も残す。
const storedMediaInUse = `SELECT
 EXISTS(SELECT 1 FROM posts WHERE cloudinary_public_id=$1 AND (deleted_at IS NULL OR kind='injury'))
 OR EXISTS(SELECT 1 FROM recruitment_photos rp JOIN posts p ON p.id=rp.post_id WHERE rp.cloudinary_public_id=$1 AND p.deleted_at IS NULL)
 OR EXISTS(SELECT 1 FROM coach_profiles WHERE photo_public_id=$1)
 OR EXISTS(SELECT 1 FROM coach_profiles WHERE proof_image_public_id=$1 OR $1=ANY(profile_photo_public_ids))
	OR EXISTS(SELECT 1 FROM coach_invite_codes WHERE photo_public_id=$1 AND used_at IS NULL)
 OR EXISTS(SELECT 1 FROM review_requests WHERE video_public_id=$1)
 OR EXISTS(SELECT 1 FROM review_request_videos WHERE video_public_id=$1)
 OR EXISTS(SELECT 1 FROM review_responses WHERE demo_video_public_id=$1)
 OR EXISTS(SELECT 1 FROM review_annotation_photos WHERE public_id=$1)
 OR EXISTS(SELECT 1 FROM coaching_messages WHERE video_public_id=$1)
 OR EXISTS(SELECT 1 FROM coaching_consultations WHERE video_public_id=$1 OR answer_video_public_id=$1)
 OR EXISTS(SELECT 1 FROM coach_offer_application_videos v JOIN coach_offer_applications a ON a.id=v.application_id
           WHERE v.video_public_id=$1 AND (a.status IN ('pending','approved') OR EXISTS(SELECT 1 FROM coach_offers o WHERE o.application_id=a.id)))
 OR EXISTS(SELECT 1 FROM products WHERE strpos(replace(image_url,'%2F','/'),$1)>0)
 OR EXISTS(SELECT 1 FROM major_hosts WHERE strpos(replace(image_url,'%2F','/'),$1)>0)`

// 列名は固定。退役時と同じ使用中判定を発行記録にも使う。
var unusedUploadSQL = `SELECT issued.public_id FROM cloudinary_uploads issued WHERE NOT (` +
	strings.ReplaceAll(storedMediaInUse, "$1", "issued.public_id") + `)`

const unusedAssetLimit = 100

func (s *Server) retireUnusedAsset(ctx context.Context, id string) (bool, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	// 投稿の書き込みトリガーと同じロック。ロック後の新しいスナップショットで使用を確認する。
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('media-retire:' || $1,0))`, id); err != nil {
		return false, err
	}
	var used bool
	if err = tx.QueryRow(ctx, storedMediaInUse, id).Scan(&used); err != nil {
		return false, err
	}
	if !used && cloudinary.ValidCoachingPublicID(id) {
		used, err = s.q.WithTx(tx).USDCheckoutUsesVideo(ctx, id)
		if err != nil {
			return false, err
		}
	}
	if used {
		return false, nil
	}
	if _, err = tx.Exec(ctx, `INSERT INTO cloudinary_retirements(public_id) VALUES($1) ON CONFLICT DO NOTHING`, id); err != nil {
		return false, err
	}
	// 回収が確定した資産は二度と紐づけられないので、署名の発行記録も同じトランザクションで消す。
	if _, err = tx.Exec(ctx, `DELETE FROM cloudinary_uploads WHERE public_id=$1`, id); err != nil {
		return false, err
	}
	// 削除に失敗しても再利用は禁止したままにし、翌日の一覧から削除を再試行する。
	return true, tx.Commit(ctx)
}

func (s *Server) purgeUnusedStoredAssets(ctx context.Context, cutoff time.Time) (int, error) {
	deleted := 0
	// 回収済み（cloudinary_retirements に記録済み）なのに残っている発行記録を消す。
	// まだ実在し未紐づけのアップロードは retirements に無いので消えない（所有確認と申込時の確認が使う）。
	if _, err := s.pool.Exec(ctx, `DELETE FROM cloudinary_uploads u USING cloudinary_retirements r WHERE u.public_id=r.public_id`); err != nil {
		return deleted, err
	}
	// 署名後のキャンセルや即時削除で実体のない発行記録も、全一覧の取得に成功した回だけ回収する。
	rows, err := s.pool.Query(ctx, unusedUploadSQL+` AND issued.created_at < $1 ORDER BY issued.created_at LIMIT $2`, cutoff, unusedAssetLimit)
	if err != nil {
		return deleted, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return deleted, err
	}
	missing := make(map[string]bool, len(ids))
	for _, id := range ids {
		missing[id] = true
	}
	attempts := 0
	for _, kind := range []struct{ resource, delivery string }{{"image", "upload"}, {"video", "upload"}, {"video", cloudinary.CoachingVideoType}, {"image", cloudinary.CoachingVideoType}} {
		cursor := ""
		seen := map[string]bool{}
		for {
			assets, next, err := s.cloud.ListStoredAssets(ctx, kind.resource, kind.delivery, cursor)
			if err != nil {
				return deleted, err
			}
			for _, asset := range assets {
				delete(missing, asset.PublicID)
				valid := cloudinary.ValidPublicID(asset.PublicID)
				if kind.delivery == cloudinary.CoachingVideoType {
					valid = cloudinary.ValidCoachingPublicID(asset.PublicID)
					if kind.resource == "image" {
						valid = cloudinary.ValidAnnotationPublicID(asset.PublicID)
					}
				}
				if !valid || asset.CreatedAt.IsZero() || !asset.CreatedAt.Before(cutoff) {
					continue
				}
				retired, err := s.retireUnusedAsset(ctx, asset.PublicID)
				if err != nil {
					return deleted, err
				}
				if !retired {
					continue
				}
				attempts++
				if err = s.cloud.DeleteStoredAsset(ctx, kind.resource, kind.delivery, asset.PublicID); err != nil {
					if ctx.Err() != nil {
						return deleted, ctx.Err()
					}
					slog.Warn("unused asset deletion failed; retry on next cleanup", "resource", kind.resource, "error", err)
				} else {
					deleted++
				}
				// 障害中でも削除API呼び出しは上限内に収める。
				if attempts >= unusedAssetLimit {
					slog.Info("unused asset limit reached; remaining assets deferred", "attempts", attempts, "deleted", deleted)
					return deleted, nil
				}
			}
			if next == "" {
				break
			}
			if seen[next] {
				return deleted, fmt.Errorf("cloudinary returned a repeated page cursor")
			}
			seen[next] = true
			cursor = next
		}
	}
	for id := range missing {
		if _, err := s.retireUnusedAsset(ctx, id); err != nil {
			return deleted, err
		}
	}
	return deleted, nil
}

// 生成と退会が競合して残った行も、翌日以降に回収する。
func (s *Server) cleanupTranslationItems(ctx context.Context) (int64, error) {
	var deleted, unknown int64
	err := s.pool.QueryRow(ctx, `
WITH stale AS (
 SELECT ref_type,ref_id,item_key FROM coaching_translation_items t
 WHERE updated_at < now()-interval '24 hours' AND (
 (ref_type='review' AND NOT EXISTS (SELECT FROM review_requests WHERE id=t.ref_id)) OR
 (ref_type='message' AND NOT EXISTS (SELECT FROM coaching_messages WHERE id=t.ref_id)) OR
 (ref_type='consultation' AND NOT EXISTS (SELECT FROM coaching_consultations WHERE id=t.ref_id)))
 ORDER BY updated_at,ref_type,ref_id,item_key LIMIT 1000 FOR UPDATE SKIP LOCKED
), removed AS (
 DELETE FROM coaching_translation_items USING stale
 WHERE (coaching_translation_items.ref_type,coaching_translation_items.ref_id,coaching_translation_items.item_key)
 = (stale.ref_type,stale.ref_id,stale.item_key) RETURNING 1
)
SELECT (SELECT count(*) FROM removed), count(*) FROM coaching_translation_items
WHERE ref_type NOT IN ('review','message','consultation')`).Scan(&deleted, &unknown)
	if unknown > 0 {
		slog.Warn("unknown translation reference types", "items", unknown)
	}
	if deleted == 1000 {
		slog.Info("translation cleanup limit reached; remaining items deferred", "deleted", deleted)
	}
	return deleted, err
}
